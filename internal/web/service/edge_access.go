package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/google/uuid"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	edgeAccessManagedBy            = "phoenix-edge-access"
	edgeAccessSubscriptionFallback = "subscriptionFallback"
	edgeAccessProfileID            = "edgeAccessId"
	edgeAccessDefaultClientPort    = 443
	edgeAccessDefaultProfileRemark = "Cloudflare edge"
	edgeAccessDirectFallbackRemark = "Direct fallback"
)

// EdgeAccessProfileView is a panel-managed public Edge endpoint. It contains
// only the hostname and subscription metadata, never a Cloudflare token,
// origin certificate, or client credential.
type EdgeAccessProfileView struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	SNI      string `json:"sni"`
	Port     int    `json:"port"`
	Remark   string `json:"remark"`
}

// EdgeAccessInboundView describes whether a local inbound can safely emit a
// Cloudflare-edge subscription entry. It deliberately exposes no inbound
// settings or client records.
type EdgeAccessInboundView struct {
	InboundID                   int                     `json:"inboundId"`
	InboundTag                  string                  `json:"inboundTag"`
	Remark                      string                  `json:"remark"`
	Protocol                    string                  `json:"protocol"`
	Port                        int                     `json:"port"`
	Network                     string                  `json:"network"`
	Security                    string                  `json:"security"`
	Enabled                     bool                    `json:"enabled"`
	Local                       bool                    `json:"local"`
	Eligible                    bool                    `json:"eligible"`
	Reason                      string                  `json:"reason,omitempty"`
	OriginCertificateConfigured bool                    `json:"originCertificateConfigured"`
	DirectFallback              bool                    `json:"directFallback"`
	Profiles                    []EdgeAccessProfileView `json:"profiles"`
	ManualExternalProxyCount    int                     `json:"manualExternalProxyCount"`
}

type EdgeAccessStatus struct {
	EligibleInbounds int                     `json:"eligibleInbounds"`
	StagedProfiles   int                     `json:"stagedProfiles"`
	Inbounds         []EdgeAccessInboundView `json:"inbounds"`
}

// EdgeAccessStageInput stages one Cloudflare-proxied hostname for an existing
// compatible inbound. The user creates and proxies the DNS record in their own
// Cloudflare zone; PHOENIX neither receives a Cloudflare credential nor edits
// DNS from this endpoint.
type EdgeAccessStageInput struct {
	InboundID int    `json:"inboundId"`
	Hostname  string `json:"hostname"`
	Remark    string `json:"remark,omitempty"`
}

// EdgeAccessService manages only panel-only subscription metadata. Xray strips
// this metadata before generating the running configuration, so staging an
// Edge endpoint does not restart Xray or alter current connections.
type EdgeAccessService struct{}

func (s *EdgeAccessService) Status() (*EdgeAccessStatus, error) {
	inbounds, err := (&InboundService{}).GetAllInbounds()
	if err != nil {
		return nil, err
	}
	status := &EdgeAccessStatus{Inbounds: make([]EdgeAccessInboundView, 0, len(inbounds))}
	for i := range inbounds {
		view, err := edgeAccessInboundView(*inbounds[i])
		if err != nil {
			return nil, err
		}
		if view.Eligible {
			status.EligibleInbounds++
		}
		status.StagedProfiles += len(view.Profiles)
		status.Inbounds = append(status.Inbounds, view)
	}
	return status, nil
}

func (s *EdgeAccessService) Stage(input EdgeAccessStageInput) (*EdgeAccessInboundView, error) {
	if input.InboundID <= 0 {
		return nil, common.NewError("invalid inbound id")
	}
	hostname, err := normalizeEdgeAccessHostname(input.Hostname)
	if err != nil {
		return nil, err
	}
	remark, err := normalizeEdgeAccessRemark(input.Remark)
	if err != nil {
		return nil, err
	}

	var result EdgeAccessInboundView
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var inbound model.Inbound
		// Serialize two Stage/Delete requests for the same inbound on databases
		// that support row locks. SQLite serializes writers at the transaction
		// level, so the same code path remains safe for the default installation.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, input.InboundID).Error; err != nil {
			return err
		}
		view, err := edgeAccessInboundView(inbound)
		if err != nil {
			return err
		}
		if !view.Eligible {
			return common.NewError(view.Reason)
		}
		for _, profile := range view.Profiles {
			if profile.Hostname == hostname {
				return common.NewError("this Cloudflare hostname is already staged for the inbound")
			}
		}

		stream, err := edgeAccessStream(inbound.StreamSettings)
		if err != nil {
			return err
		}
		profileID := newEdgeAccessProfileID()
		external, _ := stream["externalProxy"].([]any)
		external = append(external, newEdgeAccessEntry(profileID, hostname, remark))
		stream["externalProxy"] = external
		// Direct profiles are intentionally retained. The subscription emitters
		// read this marker to put a clearly-labelled direct fallback beside Edge.
		stream[edgeAccessSubscriptionFallback] = true
		encoded, err := json.Marshal(stream)
		if err != nil {
			return err
		}
		persisted, err := persistEdgeAccessStream(tx, inbound.Id, string(encoded))
		if err != nil {
			return err
		}
		view, err = edgeAccessInboundView(persisted)
		if err != nil {
			return err
		}
		if !edgeAccessViewContainsProfile(view, profileID) || !view.DirectFallback {
			return common.NewError("Cloudflare edge profile was not persisted")
		}
		result = view
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// Delete removes only one panel-managed Edge profile. A manual externalProxy
// entry is never changed. When the final Edge profile is removed, the fallback
// marker is cleared too so generated subscriptions return to their original
// shape.
func (s *EdgeAccessService) Delete(inboundID int, profileID string) (*EdgeAccessInboundView, error) {
	if inboundID <= 0 || strings.TrimSpace(profileID) == "" {
		return nil, common.NewError("invalid edge access profile")
	}
	var result EdgeAccessInboundView
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var inbound model.Inbound
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, inboundID).Error; err != nil {
			return err
		}
		stream, err := edgeAccessStream(inbound.StreamSettings)
		if err != nil {
			return err
		}
		external, _ := stream["externalProxy"].([]any)
		filtered := make([]any, 0, len(external))
		found := false
		managedRemaining := false
		for _, raw := range external {
			entry, ok := raw.(map[string]any)
			if !ok {
				filtered = append(filtered, raw)
				continue
			}
			profile, managed := edgeAccessProfileFromEntry(entry)
			if managed && profile.ID == profileID {
				found = true
				continue
			}
			if managed {
				managedRemaining = true
			}
			filtered = append(filtered, raw)
		}
		if !found {
			return common.NewError("managed Cloudflare edge profile not found")
		}
		if len(filtered) == 0 {
			delete(stream, "externalProxy")
		} else {
			stream["externalProxy"] = filtered
		}
		if !managedRemaining {
			delete(stream, edgeAccessSubscriptionFallback)
		}
		encoded, err := json.Marshal(stream)
		if err != nil {
			return err
		}
		persisted, err := persistEdgeAccessStream(tx, inbound.Id, string(encoded))
		if err != nil {
			return err
		}
		view, err := edgeAccessInboundView(persisted)
		if err != nil {
			return err
		}
		if edgeAccessViewContainsProfile(view, profileID) {
			return common.NewError("Cloudflare edge profile removal was not persisted")
		}
		result = view
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// persistEdgeAccessStream writes exactly the subscription-only metadata column
// and reads it back before the transaction commits. A successful Stage/Delete
// response is therefore evidence of a durable row update, not merely a
// successfully marshalled in-memory stream map.
func persistEdgeAccessStream(tx *gorm.DB, inboundID int, streamSettings string) (model.Inbound, error) {
	if tx == nil || inboundID <= 0 {
		return model.Inbound{}, common.NewError("invalid inbound persistence request")
	}
	update := tx.Model(&model.Inbound{}).Where("id = ?", inboundID).
		Update("stream_settings", streamSettings)
	if update.Error != nil {
		return model.Inbound{}, update.Error
	}
	if update.RowsAffected != 1 {
		return model.Inbound{}, common.NewError("Cloudflare edge profile was not persisted")
	}
	var persisted model.Inbound
	if err := tx.First(&persisted, inboundID).Error; err != nil {
		return model.Inbound{}, err
	}
	return persisted, nil
}

func edgeAccessViewContainsProfile(view EdgeAccessInboundView, profileID string) bool {
	for _, profile := range view.Profiles {
		if profile.ID == profileID {
			return true
		}
	}
	return false
}

func edgeAccessInboundView(inbound model.Inbound) (EdgeAccessInboundView, error) {
	stream, err := edgeAccessStream(inbound.StreamSettings)
	if err != nil {
		return EdgeAccessInboundView{}, fmt.Errorf("inbound %d stream settings: %w", inbound.Id, err)
	}
	view := EdgeAccessInboundView{
		InboundID:  inbound.Id,
		InboundTag: inbound.Tag,
		Remark:     inbound.Remark,
		Protocol:   string(inbound.Protocol),
		Port:       inbound.Port,
		Enabled:    inbound.Enable,
		Local:      inbound.NodeID == nil,
		Profiles:   []EdgeAccessProfileView{},
	}
	view.Network, _ = stream["network"].(string)
	view.Security, _ = stream["security"].(string)
	view.OriginCertificateConfigured = edgeAccessHasOriginCertificate(stream)
	view.DirectFallback, _ = stream[edgeAccessSubscriptionFallback].(bool)
	view.Eligible, view.Reason = edgeAccessEligibility(inbound, view.Network, view.Security)
	if view.Eligible && !view.OriginCertificateConfigured {
		view.Eligible = false
		view.Reason = "Configure a TLS certificate for the Cloudflare-to-origin connection before staging an edge endpoint"
	}

	external, _ := stream["externalProxy"].([]any)
	for _, raw := range external {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if profile, ok := edgeAccessProfileFromEntry(entry); ok {
			view.Profiles = append(view.Profiles, profile)
		} else {
			view.ManualExternalProxyCount++
		}
	}
	return view, nil
}

func edgeAccessEligibility(inbound model.Inbound, network, security string) (bool, string) {
	if !inbound.Enable {
		return false, "Inbound is disabled"
	}
	if inbound.NodeID != nil {
		return false, "Inbound is hosted on a remote node; configure its edge endpoint on that node"
	}
	switch inbound.Protocol {
	case model.VLESS, model.VMESS, model.Trojan:
	default:
		return false, "Only VLESS, VMess, and Trojan are supported by this Cloudflare edge workflow"
	}
	if network != "ws" && network != "grpc" {
		return false, "Cloudflare edge access requires a WebSocket or gRPC transport; direct TCP and Reality remain direct"
	}
	if security != "tls" {
		return false, "Cloudflare edge access requires TLS on the inbound"
	}
	if inbound.Port != edgeAccessDefaultClientPort {
		return false, "Use an inbound listening on port 443 for this Cloudflare edge workflow"
	}
	return true, ""
}

func edgeAccessStream(raw string) (map[string]any, error) {
	stream := make(map[string]any)
	if strings.TrimSpace(raw) == "" {
		return stream, nil
	}
	if err := json.Unmarshal([]byte(raw), &stream); err != nil || stream == nil {
		return nil, common.NewError("stream settings must be a JSON object")
	}
	return stream, nil
}

func edgeAccessHasOriginCertificate(stream map[string]any) bool {
	tls, _ := stream["tlsSettings"].(map[string]any)
	certificates, _ := tls["certificates"].([]any)
	return len(certificates) > 0
}

func edgeAccessProfileFromEntry(entry map[string]any) (EdgeAccessProfileView, bool) {
	managedBy, _ := entry["managedBy"].(string)
	profileID, _ := entry[edgeAccessProfileID].(string)
	hostname, _ := entry["dest"].(string)
	if managedBy != edgeAccessManagedBy || profileID == "" || hostname == "" {
		return EdgeAccessProfileView{}, false
	}
	sni, _ := entry["sni"].(string)
	remark, _ := entry["remark"].(string)
	return EdgeAccessProfileView{
		ID:       profileID,
		Hostname: hostname,
		SNI:      sni,
		Port:     edgeAccessEntryPort(entry),
		Remark:   remark,
	}, true
}

func edgeAccessEntryPort(entry map[string]any) int {
	switch value := entry["port"].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		port, _ := value.Int64()
		return int(port)
	default:
		return 0
	}
}

func normalizeEdgeAccessHostname(raw string) (string, error) {
	hostname := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if !validPublicHostname(hostname) {
		return "", common.NewError("enter a valid public hostname, not an IP address")
	}
	return hostname, nil
}

func normalizeEdgeAccessRemark(raw string) (string, error) {
	remark := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw))
	if remark == "" {
		return edgeAccessDefaultProfileRemark, nil
	}
	if len(remark) > 96 {
		return "", common.NewError("edge profile remark must be 96 characters or fewer")
	}
	return remark, nil
}

func newEdgeAccessEntry(profileID, hostname, remark string) map[string]any {
	return map[string]any{
		"forceTls":          "tls",
		"dest":              hostname,
		"port":              edgeAccessDefaultClientPort,
		"sni":               hostname,
		"remark":            remark,
		"managedBy":         edgeAccessManagedBy,
		edgeAccessProfileID: profileID,
	}
}

func newEdgeAccessProfileID() string { return uuid.NewString() }
