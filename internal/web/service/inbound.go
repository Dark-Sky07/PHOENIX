// Package service provides business logic services for the PHOENIX web panel,
// including inbound/outbound management, user administration, settings, and Xray integration.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/amneziawg"
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/mtproto"
	"github.com/Dark-Sky07/phoenix/internal/pppvpn"
	"github.com/Dark-Sky07/phoenix/internal/tuic"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/netsafe"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var l2tpInboundMu sync.Mutex

type InboundService struct {
	xrayApi         xray.XrayAPI
	clientService   ClientService
	fallbackService FallbackService
}

func normalizeInboundShareAddrStrategy(strategy string) string {
	strategy = strings.TrimSpace(strategy)
	switch strategy {
	case "listen", "custom":
		return strategy
	default:
		return "node"
	}
}

func normalizeInboundShareAddress(inbound *model.Inbound) {
	if inbound == nil {
		return
	}
	inbound.ShareAddrStrategy = normalizeInboundShareAddrStrategy(inbound.ShareAddrStrategy)
	if addr, err := normalizeInboundShareHost(inbound.ShareAddr); err == nil {
		inbound.ShareAddr = addr
	} else {
		inbound.ShareAddr = strings.TrimSpace(inbound.ShareAddr)
	}
}

func normalizeInboundShareAddressStrict(inbound *model.Inbound) error {
	if inbound == nil {
		return nil
	}
	inbound.ShareAddrStrategy = normalizeInboundShareAddrStrategy(inbound.ShareAddrStrategy)
	addr, err := normalizeInboundShareHost(inbound.ShareAddr)
	if err != nil {
		return common.NewError("shareAddr must be a host or IP without scheme or port")
	}
	inbound.ShareAddr = addr
	return nil
}

func normalizeInboundShareHost(raw string) (string, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return "", nil
	}
	if strings.Contains(addr, "://") || strings.HasPrefix(addr, "//") || strings.ContainsAny(addr, "/?#@") {
		return "", fmt.Errorf("invalid share address %q", raw)
	}
	if strings.HasPrefix(addr, "[") {
		if !strings.HasSuffix(addr, "]") {
			return "", fmt.Errorf("invalid IPv6 host %q", raw)
		}
		ip := net.ParseIP(addr[1 : len(addr)-1])
		if ip == nil || ip.To4() != nil {
			return "", fmt.Errorf("invalid IPv6 host %q", raw)
		}
		return "[" + ip.String() + "]", nil
	}
	if strings.Contains(addr, ":") {
		if _, _, err := net.SplitHostPort(addr); err == nil {
			return "", fmt.Errorf("share address must not include port")
		}
		ip := net.ParseIP(addr)
		if ip == nil || ip.To4() != nil {
			return "", fmt.Errorf("invalid IPv6 host %q", raw)
		}
		return "[" + ip.String() + "]", nil
	}
	host, err := netsafe.NormalizeHost(addr)
	if err != nil {
		return "", err
	}
	return host, nil
}

func normalizeInboundShareAddressColumns(tx *gorm.DB) error {
	if tx == nil || !tx.Migrator().HasColumn(&model.Inbound{}, "share_addr_strategy") {
		return nil
	}

	strategyExpr := `CASE TRIM(COALESCE(share_addr_strategy, '')) WHEN 'listen' THEN 'listen' WHEN 'custom' THEN 'custom' ELSE 'node' END`
	if err := tx.Exec(`UPDATE inbounds SET share_addr_strategy = ` + strategyExpr + ` WHERE share_addr_strategy IS NULL OR share_addr_strategy <> ` + strategyExpr).Error; err != nil {
		return err
	}
	hasShareAddr := tx.Migrator().HasColumn(&model.Inbound{}, "share_addr")
	if hasShareAddr {
		if err := tx.Exec(`UPDATE inbounds SET share_addr = TRIM(share_addr) WHERE share_addr IS NOT NULL AND share_addr <> TRIM(share_addr)`).Error; err != nil {
			return err
		}
	}
	if !hasShareAddr {
		return nil
	}
	var rows []struct {
		Id                int
		ShareAddrStrategy string
		ShareAddr         string
	}
	if err := tx.Model(&model.Inbound{}).Select("id", "share_addr_strategy", "share_addr").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		strategy := normalizeInboundShareAddrStrategy(row.ShareAddrStrategy)
		addr, addrErr := normalizeInboundShareHost(row.ShareAddr)
		if addrErr != nil {
			strategy = "node"
			addr = ""
		}
		updates := map[string]any{}
		if strategy != row.ShareAddrStrategy {
			updates["share_addr_strategy"] = strategy
		}
		if addr != row.ShareAddr {
			updates["share_addr"] = addr
		}
		if len(updates) > 0 {
			if err := tx.Model(&model.Inbound{}).Where("id = ?", row.Id).Updates(updates).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// GetInbounds retrieves all inbounds for a specific user with client stats.
func (s *InboundService) GetInbounds(userId int) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Preload("ClientStats").Where("user_id = ?", userId).Order("id ASC").Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	s.enrichClientStats(db, inbounds)
	s.annotateFallbackParents(db, inbounds)
	s.annotateLocalOriginGuid(inbounds)
	return inbounds, nil
}

// annotateLocalOriginGuid fills OriginNodeGuid for this panel's OWN inbounds
// (NodeID == nil) with the panel's stable GUID; inbounds synced from a node
// already carry the originating node's GUID. Read-time only (not persisted) so
// the per-inbound online view can scope by GUID uniformly across a chain of
// nodes (#4983).
func (s *InboundService) annotateLocalOriginGuid(inbounds []*model.Inbound) {
	if len(inbounds) == 0 {
		return
	}
	guid := s.panelGuid()
	if guid == "" {
		return
	}
	for _, ib := range inbounds {
		if ib.OriginNodeGuid == "" && ib.NodeID == nil {
			ib.OriginNodeGuid = guid
		}
	}
}

// GetInboundsSlim returns the same list of inbounds as GetInbounds but
// strips every per-client field other than email / enable / comment from
// settings.clients and skips UUID/SubId enrichment on ClientStats. The
// inbounds page only needs those three to roll up client counts and
// render badges, so this trims tens of bytes per client (UUID, password,
// flow, security, totalGB, expiryTime, limitIp, tgId, ...) which adds
// up fast on installs with thousands of clients.
//
// Full client data is still available through GET /panel/api/inbounds/get/:id
// for the edit/info/qr/export/clone flows that need it.
func (s *InboundService) GetInboundsSlim(userId int) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Preload("ClientStats").Where("user_id = ?", userId).Order("id ASC").Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	s.annotateFallbackParents(db, inbounds)
	s.annotateLocalOriginGuid(inbounds)
	// Top up stats rows owned by sibling inbounds (multi-attached clients)
	// so the list's depleted/expiring badges see every client; the UUID/SubId
	// enrichment stays skipped. Must run before slimming strips the settings.
	s.backfillClientStats(db, inbounds)
	// Slim feeds the panel UI only (masters poll the full list), so the badge
	// math may see the cross-panel totals a master pushed.
	s.overlayInboundsClientStats(db, inbounds)
	for _, ib := range inbounds {
		ib.Settings = slimSettingsClients(ib.Settings)
	}
	return inbounds, nil
}

// slimSettingsClients rewrites the inbound settings JSON so settings.clients[]
// keeps only the fields the list view actually reads. Returns the input
// unchanged when the JSON can't be parsed or has no clients array.
func slimSettingsClients(settings string) string {
	if settings == "" {
		return settings
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(settings), &raw); err != nil {
		return settings
	}
	clients, ok := raw["clients"].([]any)
	if !ok || len(clients) == 0 {
		return settings
	}
	slim := make([]any, 0, len(clients))
	for _, entry := range clients {
		c, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		row := make(map[string]any, 3)
		if v, ok := c["email"]; ok {
			row["email"] = v
		}
		if v, ok := c["enable"]; ok {
			row["enable"] = v
		}
		if v, ok := c["comment"]; ok && v != "" {
			row["comment"] = v
		}
		slim = append(slim, row)
	}
	raw["clients"] = slim
	out, err := json.Marshal(raw)
	if err != nil {
		return settings
	}
	return string(out)
}

// annotateFallbackParents fills FallbackParent on each inbound that is
// the child side of a fallback rule. One DB round-trip serves the full
// list — the frontend needs this to rewrite the child's client-share
// link so it points at the master's reachable endpoint.
func (s *InboundService) annotateFallbackParents(db *gorm.DB, inbounds []*model.Inbound) {
	if len(inbounds) == 0 {
		return
	}
	childIds := make([]int, 0, len(inbounds))
	for _, ib := range inbounds {
		childIds = append(childIds, ib.Id)
	}
	var rows []model.InboundFallback
	if err := db.Where("child_id IN ?", childIds).
		Order("sort_order ASC, id ASC").
		Find(&rows).Error; err != nil {
		return
	}
	first := make(map[int]model.InboundFallback, len(rows))
	for _, r := range rows {
		if _, ok := first[r.ChildId]; !ok {
			first[r.ChildId] = r
		}
	}
	for _, ib := range inbounds {
		if r, ok := first[ib.Id]; ok {
			ib.FallbackParent = &model.FallbackParentInfo{
				MasterId: r.MasterId,
				Path:     r.Path,
			}
		}
	}
}

// L2TPInboundOption is the non-client portion of the native connection
// parameters needed by the admin Client Information dialog. Client username
// and password stay in the selected client record and are never broadcast as
// part of the inbound picker response.
type L2TPInboundOption struct {
	ServerAddress   string `json:"serverAddress,omitempty"`
	FixedPorts      []int  `json:"fixedPorts"`
	PSK             string `json:"psk"`
	PoolCIDR        string `json:"poolCIDR"`
	LocalIP         string `json:"localIP"`
	PoolStart       string `json:"poolStart"`
	PoolEnd         string `json:"poolEnd"`
	DNS1            string `json:"dns1"`
	DNS2            string `json:"dns2"`
	RedirectGateway bool   `json:"redirectGateway"`
}

func l2tpInboundOption(settings string) *L2TPInboundOption {
	inbound := &model.Inbound{Protocol: model.L2TP, Settings: settings}
	instance, ok := l2tp.InstanceFromInbound(inbound, nil)
	if !ok {
		return nil
	}
	return &L2TPInboundOption{
		// The picker endpoint has no request host context. The admin UI falls
		// back to the current panel hostname (and node address when applicable).
		ServerAddress:   "",
		FixedPorts:      append([]int(nil), l2tp.FixedPorts[:]...),
		PSK:             instance.PSK,
		PoolCIDR:        firstNonEmpty(instance.PoolCIDR, l2tp.DefaultPoolCIDR),
		LocalIP:         firstNonEmpty(instance.LocalIP, l2tp.DefaultLocalIP),
		PoolStart:       firstNonEmpty(instance.PoolStart, l2tp.DefaultPoolStart),
		PoolEnd:         firstNonEmpty(instance.PoolEnd, l2tp.DefaultPoolEnd),
		DNS1:            firstNonEmpty(instance.DNS1, l2tp.DefaultDNS1),
		DNS2:            firstNonEmpty(instance.DNS2, l2tp.DefaultDNS2),
		RedirectGateway: instance.RedirectGateway,
	}
}

func firstNonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}

func parseInboundSniffing(raw string) (bool, []string) {
	var sniffing struct {
		Enabled      bool     `json:"enabled"`
		DestOverride []string `json:"destOverride"`
	}
	if err := json.Unmarshal([]byte(raw), &sniffing); err != nil {
		return false, nil
	}
	return sniffing.Enabled, sniffing.DestOverride
}

type InboundOption struct {
	Id                   int                       `json:"id" example:"1"`
	Remark               string                    `json:"remark" example:"VLESS-443"`
	Tag                  string                    `json:"tag" example:"in-443-tcp"`
	Protocol             string                    `json:"protocol" example:"vless"`
	Port                 int                       `json:"port" example:"443"`
	TlsFlowCapable       bool                      `json:"tlsFlowCapable" example:"true"`
	SsMethod             string                    `json:"ssMethod"`
	SniffingEnabled      bool                      `json:"sniffingEnabled"`
	SniffingDestOverride []string                  `json:"sniffingDestOverride,omitempty"`
	L2TP                 *L2TPInboundOption        `json:"l2tp,omitempty"`
	AwgServer            *amneziawg.ServerSettings `json:"awgServer,omitempty"`
	TuicServer           *tuic.TuicServerSettings  `json:"tuicServer,omitempty"`
	NodeAddress          string                    `json:"nodeAddress,omitempty"`
	Listen               string                    `json:"listen,omitempty"`
	ShareAddr            string                    `json:"shareAddr,omitempty"`
	ShareAddrStrategy    string                    `json:"shareAddrStrategy,omitempty"`
	// Hosting node; nil for this panel's own inbounds. Lets the clients
	// page map a node filter onto inbound IDs (#4997).
	NodeId *int `json:"nodeId,omitempty"`
}

func (s *InboundService) GetInboundOptions(userId int) ([]InboundOption, error) {
	db := database.GetDB()
	var rows []struct {
		Id                int    `gorm:"column:id"`
		Remark            string `gorm:"column:remark"`
		Tag               string `gorm:"column:tag"`
		Protocol          string `gorm:"column:protocol"`
		Port              int    `gorm:"column:port"`
		StreamSettings    string `gorm:"column:stream_settings"`
		Settings          string `gorm:"column:settings"`
		Sniffing          string `gorm:"column:sniffing"`
		NodeId            *int   `gorm:"column:node_id"`
		NodeAddress       string `gorm:"column:node_address"`
		Listen            string `gorm:"column:listen"`
		ShareAddr         string `gorm:"column:share_addr"`
		ShareAddrStrategy string `gorm:"column:share_addr_strategy"`
	}
	err := db.Table("inbounds").
		Select("inbounds.id, inbounds.remark, inbounds.tag, inbounds.protocol, inbounds.port, inbounds.stream_settings, inbounds.settings, inbounds.sniffing, inbounds.node_id, COALESCE(nodes.address, '') AS node_address, inbounds.listen, inbounds.share_addr, inbounds.share_addr_strategy").
		Joins("LEFT JOIN nodes ON nodes.id = inbounds.node_id").
		Where("inbounds.user_id = ?", userId).
		Order("id ASC").
		Scan(&rows).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	out := make([]InboundOption, 0, len(rows))
	for _, r := range rows {
		sniffingEnabled, sniffingDestOverride := parseInboundSniffing(r.Sniffing)
		option := InboundOption{
			Id:                   r.Id,
			Remark:               r.Remark,
			Tag:                  r.Tag,
			Protocol:             r.Protocol,
			Port:                 r.Port,
			TlsFlowCapable:       inboundCanEnableTlsFlow(r.Protocol, r.StreamSettings, r.Settings),
			SsMethod:             inboundShadowsocksMethod(r.Protocol, r.Settings),
			SniffingEnabled:      sniffingEnabled,
			SniffingDestOverride: sniffingDestOverride,
			AwgServer:            inboundAmneziaWGServer(r.Protocol, r.Settings),
			TuicServer:           inboundTuicServer(r.Protocol, r.Settings),
			NodeId:               r.NodeId,
			NodeAddress:          r.NodeAddress,
			Listen:               r.Listen,
			ShareAddr:            r.ShareAddr,
			ShareAddrStrategy:    r.ShareAddrStrategy,
		}
		if r.Protocol == string(model.L2TP) {
			option.L2TP = l2tpInboundOption(r.Settings)
		}
		out = append(out, option)
	}
	return out, nil
}

// inboundAmneziaWGServer returns the public AmneziaWG server block for the
// clients page. The private key never leaves the backend through this list
// endpoint; it is only needed to configure the local interface.
func inboundAmneziaWGServer(protocol string, settings string) *amneziawg.ServerSettings {
	if protocol != string(model.AmneziaWG) || strings.TrimSpace(settings) == "" {
		return nil
	}
	var parsed amneziawg.InboundSettings
	if err := json.Unmarshal([]byte(settings), &parsed); err != nil || parsed.Server == nil {
		return nil
	}
	redacted := *parsed.Server
	redacted.PrivateKey = ""
	return &redacted
}

func inboundTuicServer(protocol string, settings string) *tuic.TuicServerSettings {
	if protocol != string(model.TUIC) || strings.TrimSpace(settings) == "" {
		return nil
	}
	inst, ok := tuic.InstanceFromInbound(&model.Inbound{Protocol: model.TUIC, Settings: settings})
	if !ok {
		return nil
	}
	return &tuic.TuicServerSettings{
		Certificate:           inst.Certificate,
		CongestionControl:     inst.CongestionControl,
		ALPN:                  inst.ALPN,
		UDPRelayMode:          inst.UDPRelayMode,
		ZeroRTTHandshake:      inst.ZeroRTTHandshake,
		LogLevel:              inst.LogLevel,
		MaxIdleTime:           inst.MaxIdleTime,
		AuthenticationTimeout: inst.AuthenticationTimeout,
		MaxUdpRelayPacketSize: inst.MaxUdpRelayPacketSize,
		SNI:                   inst.SNI,
	}
}

// GetEnabledLocalInboundsForProtocols retrieves the narrow desired-state
// projection used by local daemon reconcilers. Unlike GetAllInbounds it does
// not preload or enrich ClientStats: those jobs load canonical clients only
// for their matching daemon inbounds, and materializing every panel client on
// each maintenance tick wastes memory and CPU on large installations.
//
// Only enabled, local inbounds are returned. A disabled, remote-owned, or
// protocol-converted inbound must be absent from the desired set so the
// caller's manager can remove its stale local runtime during Reconcile.
func (s *InboundService) GetEnabledLocalInboundsForProtocols(protocols ...model.Protocol) ([]*model.Inbound, error) {
	if len(protocols) == 0 {
		return []*model.Inbound{}, nil
	}

	var inbounds []*model.Inbound
	err := database.GetDB().Model(model.Inbound{}).
		Where("enable = ? AND node_id IS NULL AND protocol IN ?", true, protocols).
		Order("id ASC").
		Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	return inbounds, nil
}

// GetAllInbounds retrieves all inbounds with client stats.
func (s *InboundService) GetAllInbounds() ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Preload("ClientStats").Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	s.enrichClientStats(db, inbounds)
	return inbounds, nil
}

// persistInboundSettingsOnly updates the one column that callers have
// intentionally changed. Traffic and migration paths often hold an inbound
// snapshot while an administrator stages a subscription-only Edge endpoint;
// a full Save of that stale snapshot would erase stream_settings and make a
// successful Stage action disappear. Keep unrelated stream metadata intact.
func persistInboundSettingsOnly(tx *gorm.DB, inbounds []*model.Inbound) error {
	if tx == nil {
		return errors.New("database transaction is required")
	}
	for _, inbound := range inbounds {
		if inbound == nil || inbound.Id <= 0 {
			return errors.New("invalid inbound settings persistence request")
		}
		result := tx.Model(&model.Inbound{}).Where("id = ?", inbound.Id).
			Update("settings", inbound.Settings)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("inbound %d no longer exists", inbound.Id)
		}
	}
	return nil
}

func (s *InboundService) GetInboundsByTrafficReset(period string) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Where("traffic_reset = ?", period).Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	return inbounds, nil
}

func (s *InboundService) GetClients(inbound *model.Inbound) ([]model.Client, error) {
	settings := map[string][]model.Client{}
	json.Unmarshal([]byte(inbound.Settings), &settings)
	if settings == nil {
		return nil, fmt.Errorf("setting is null")
	}

	clients := settings["clients"]
	if clients == nil {
		return nil, nil
	}
	return clients, nil
}

// GetLinkedClients returns canonical client records attached to an inbound.
// Native sidecar settings intentionally omit generic client fields; callers
// that need subscription, quota, or ownership metadata must use this relation
// instead of treating settings.clients as the source of truth.
func (s *InboundService) GetLinkedClients(inboundID int) ([]model.Client, error) {
	return s.clientService.ListForInbound(nil, inboundID)
}

func (s *InboundService) GetAllEmails() ([]string, error) {
	db := database.GetDB()
	var emails []string
	query := fmt.Sprintf(
		"SELECT DISTINCT %s %s",
		database.JSONFieldText("client.value", "email"),
		database.JSONClientsFromInbound(),
	)
	if err := db.Raw(query).Scan(&emails).Error; err != nil {
		return nil, err
	}
	return emails, nil
}

// getAllEmailSubIDs returns email→subId. An email seen with two different
// non-empty subIds is locked (mapped to "") so neither identity can claim it.
func (s *InboundService) getAllEmailSubIDs() (map[string]string, error) {
	db := database.GetDB()
	var rows []struct {
		Email string
		SubID string
	}
	query := fmt.Sprintf(
		"SELECT %s AS email, %s AS sub_id %s",
		database.JSONFieldText("client.value", "email"),
		database.JSONFieldText("client.value", "subId"),
		database.JSONClientsFromInbound(),
	)
	if err := db.Raw(query).Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[string]string, len(rows))
	for _, r := range rows {
		email := transferEmailKey(r.Email)
		if email == "" {
			continue
		}
		subID := r.SubID
		if existing, ok := result[email]; ok {
			if existing != subID {
				result[email] = ""
			}
			continue
		}
		result[email] = subID
	}
	return result, nil
}

// normalizeStreamSettings clears StreamSettings for protocols that don't use it.
// Only vmess, vless, trojan, shadowsocks, hysteria, and wireguard protocols use
// streamSettings (wireguard for finalmask UDP masks and sockopt on its listener).
func (s *InboundService) normalizeStreamSettings(inbound *model.Inbound) {
	protocolsWithStream := map[model.Protocol]bool{
		model.VMESS:       true,
		model.VLESS:       true,
		model.Trojan:      true,
		model.Shadowsocks: true,
		model.Hysteria:    true,
		model.WireGuard:   true,
		model.MASQUE:      true,
	}

	if !protocolsWithStream[inbound.Protocol] {
		inbound.StreamSettings = ""
	}
}

// normalizeMtprotoSecret rebuilds an mtproto inbound's FakeTLS secret so it is
// always valid and matches the configured domain before the row is persisted.
func (s *InboundService) normalizeMtprotoSecret(inbound *model.Inbound) {
	if inbound.Protocol != model.MTProto {
		return
	}
	if healed, ok := model.HealMtprotoSecret(inbound.Settings); ok {
		inbound.Settings = healed
	}
}

// normalizeL2TPSettings fills the daemon-owned defaults once at save time. The
// PSK is persisted so a panel restart or a reconcile round never rotates the
// connection secret unexpectedly. Client credentials remain in settings.clients
// through the normal client attach/detach paths and are read from Client.Password
// by the L2TP reconcile job.
func (s *InboundService) normalizeL2TPSettings(inbound *model.Inbound) error {
	if inbound == nil || inbound.Protocol != model.L2TP {
		return nil
	}
	if inbound.NodeID != nil {
		return common.NewError("l2tp/ipsec is supported only on the local Linux host")
	}
	if inbound.Port == 0 {
		inbound.Port = l2tp.DefaultPort
	}
	if inbound.Port != l2tp.DefaultPort {
		return common.NewError("l2tp inbound must use UDP port 1701; UDP 500 and 4500 are reserved for IPsec")
	}
	var settings map[string]any
	if strings.TrimSpace(inbound.Settings) == "" {
		settings = map[string]any{}
	} else if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil || settings == nil {
		return common.NewError("l2tp settings must be a JSON object")
	}
	if psk, _ := settings["psk"].(string); strings.TrimSpace(psk) == "" {
		settings["psk"] = model.GenerateL2TPPSK()
	}
	defaults := map[string]any{
		"poolCIDR":        l2tp.DefaultPoolCIDR,
		"localIP":         l2tp.DefaultLocalIP,
		"poolStart":       l2tp.DefaultPoolStart,
		"poolEnd":         l2tp.DefaultPoolEnd,
		"dns1":            l2tp.DefaultDNS1,
		"dns2":            l2tp.DefaultDNS2,
		"redirectGateway": true,
		"clients":         []any{},
	}
	for key, value := range defaults {
		if _, exists := settings[key]; !exists {
			settings[key] = value
		}
	}
	var parsed struct {
		PSK               string `json:"psk"`
		PoolCIDR          string `json:"poolCIDR"`
		LocalIP           string `json:"localIP"`
		PoolStart         string `json:"poolStart"`
		PoolEnd           string `json:"poolEnd"`
		DNS1              string `json:"dns1"`
		DNS2              string `json:"dns2"`
		OutboundInterface string `json:"outboundInterface"`
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(encoded, &parsed); err != nil {
		return common.NewError("invalid l2tp settings:", err)
	}
	if err := l2tp.ValidateSettings(l2tp.Instance{
		Port:              inbound.Port,
		PSK:               parsed.PSK,
		PoolCIDR:          parsed.PoolCIDR,
		LocalIP:           parsed.LocalIP,
		PoolStart:         parsed.PoolStart,
		PoolEnd:           parsed.PoolEnd,
		DNS1:              parsed.DNS1,
		DNS2:              parsed.DNS2,
		OutboundInterface: parsed.OutboundInterface,
	}); err != nil {
		return common.NewError(err.Error())
	}
	out, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	inbound.Settings = string(out)
	// L2TP/IPsec is an external daemon and has no Xray stream/sniffing config.
	inbound.StreamSettings = ""
	inbound.Sniffing = ""
	return nil
}

func (s *InboundService) normalizePPPVPNSettings(inbound *model.Inbound) error {
	if inbound == nil || (inbound.Protocol != model.SSTP && inbound.Protocol != model.PPTP) {
		return nil
	}
	if inbound.NodeID != nil {
		return common.NewErrorf("%s is supported only on the local Linux host", inbound.Protocol)
	}
	protocol := pppvpn.Protocol(inbound.Protocol)
	if inbound.Port == 0 {
		inbound.Port = pppvpn.DefaultPort(protocol)
	}
	var settings map[string]any
	if strings.TrimSpace(inbound.Settings) == "" {
		settings = map[string]any{}
	} else if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil || settings == nil {
		return common.NewErrorf("%s settings must be a JSON object", inbound.Protocol)
	}
	defaultIP, defaultPool := "10.254.0.1", "10.254.0.0/24"
	if inbound.Protocol == model.PPTP {
		defaultIP, defaultPool = "10.253.0.1", "10.253.0.0/24"
	}
	defaults := map[string]any{"localIP": defaultIP, "poolCIDR": defaultPool, "dns1": "1.1.1.1", "dns2": "8.8.8.8", "routeThroughXray": false}
	for key, value := range defaults {
		if _, exists := settings[key]; !exists {
			settings[key] = value
		}
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	inbound.Settings = string(encoded)
	candidate := *inbound
	if candidate.Id == 0 {
		candidate.Id = 1
	}
	instance, ok := pppvpn.InstanceFromInbound(&candidate, nil)
	if !ok {
		return common.NewErrorf("invalid %s settings; check the IPv4 pool, DNS, and SSTP certificate/key pair", inbound.Protocol)
	}
	if err := pppvpn.Validate(instance); err != nil {
		return common.NewError(err.Error())
	}
	pretty, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	inbound.Settings = string(pretty)
	inbound.StreamSettings = ""
	inbound.Sniffing = ""
	return nil
}

func validateL2TPClientCredentials(clients []model.Client) error {
	for _, client := range clients {
		if strings.TrimSpace(client.Email) == "" || client.Password == "" ||
			strings.ContainsAny(client.Email, "\r\n*\t") || strings.ContainsAny(client.Password, "\r\n") {
			return common.NewError("l2tp clients require a valid email and password")
		}
	}
	return nil
}

func (s *InboundService) checkL2TPSingleton(ignoreID int) error {
	db := database.GetDB()
	query := db.Model(model.Inbound{}).Where("protocol = ?", model.L2TP)
	if ignoreID > 0 {
		query = query.Where("id != ?", ignoreID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return common.NewError("only one global l2tp/ipsec inbound is allowed")
	}
	return nil
}

// mtprotoRoutesThroughXray reports whether an mtproto inbound is configured to
// egress through the core's router (the loopback SOCKS bridge in §xray.go).
func mtprotoRoutesThroughXray(inbound *model.Inbound) bool {
	if inbound == nil || inbound.Protocol != model.MTProto {
		return false
	}
	var parsed struct {
		RouteThroughXray bool `json:"routeThroughXray"`
	}
	if err := json.Unmarshal([]byte(inbound.Settings), &parsed); err != nil {
		return false
	}
	return parsed.RouteThroughXray
}

// daemonRelayRoutesThroughXray reports whether a local OpenVPN or L2TP/IPsec
// inbound wants its clients' traffic diverted through the core's router (the
// loopback TPROXY relay injected in §xray.go, see injectDaemonRelays). This
// is opt-in: only an explicit "routeThroughXray": true in the settings turns
// the relay on. The data path depends on host details the panel cannot fully
// verify (netfilter modules, policy routing, other tunnels on the box), so an
// operator switches it on per inbound and checks the result, instead of an
// update silently changing how live tunnels are routed.
func daemonRelayRoutesThroughXray(inbound *model.Inbound) bool {
	if inbound == nil || inbound.NodeID != nil {
		return false
	}
	if inbound.Protocol != model.OpenVPN && inbound.Protocol != model.L2TP && inbound.Protocol != model.SSTP && inbound.Protocol != model.PPTP {
		return false
	}
	var parsed struct {
		RouteThroughXray *bool  `json:"routeThroughXray"`
		OutboundTag      string `json:"outboundTag"`
	}
	if strings.TrimSpace(inbound.Settings) == "" {
		return false
	}
	if err := json.Unmarshal([]byte(inbound.Settings), &parsed); err != nil {
		return false
	}
	if parsed.RouteThroughXray != nil {
		return *parsed.RouteThroughXray
	}
	return strings.TrimSpace(parsed.OutboundTag) != ""
}

// preserveDaemonInboundClients ensures that editing an OpenVPN or L2TP inbound
// from a client or UI payload that omits "clients" inside settings does not
// wipe the inbound's existing attached clients.
func preserveDaemonInboundClients(inbound *model.Inbound, oldSettings string) {
	if inbound == nil || (inbound.Protocol != model.OpenVPN && inbound.Protocol != model.L2TP && inbound.Protocol != model.SSTP && inbound.Protocol != model.PPTP) {
		return
	}
	if strings.TrimSpace(oldSettings) == "" {
		return
	}
	if strings.TrimSpace(inbound.Settings) == "" {
		inbound.Settings = "{}"
	}
	var newMap map[string]any
	if err := json.Unmarshal([]byte(inbound.Settings), &newMap); err != nil || newMap == nil {
		return
	}
	if !parsedRouteThroughXrayBool(newMap) {
		delete(newMap, "outboundTag")
	}
	if _, hasClients := newMap["clients"]; !hasClients {
		var oldMap map[string]any
		if err := json.Unmarshal([]byte(oldSettings), &oldMap); err == nil && oldMap != nil {
			if oldClients, ok := oldMap["clients"]; ok {
				newMap["clients"] = oldClients
			}
		}
	}
	if bs, err := json.MarshalIndent(newMap, "", "  "); err == nil {
		inbound.Settings = string(bs)
	}
}

func parsedRouteThroughXrayBool(m map[string]any) bool {
	v, ok := m["routeThroughXray"].(bool)
	return ok && v
}

func settingsRouteXrayPort(parsed map[string]any) int {
	switch v := parsed["routeXrayPort"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}

func parseRouteXrayPort(settings string) int {
	if settings == "" {
		return 0
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(settings), &parsed); err != nil {
		return 0
	}
	return settingsRouteXrayPort(parsed)
}

// normalizeMtprotoXrayPort guarantees a routed mtproto inbound carries a stable
// loopback egress port in its settings, so the generated Xray SOCKS bridge and
// the mtg sidecar agree on where mtg dials out. The port is backend-owned: it is
// allocated once when routing is first enabled and preserved across edits
// (carried over from oldSettings, which wins over any value the client echoed
// back). When routing is off it — together with the now-inert outbound
// selection — is stripped so a disabled bridge leaves nothing stale behind.
//
// It returns an error when an egress port cannot be allocated or persisted, so
// the caller refuses the save rather than storing a routed-but-portless inbound,
// which would otherwise route no traffic and have its mtg metrics skipped (see
// mtproto_job) — silently losing its accounting.
func (s *InboundService) normalizeMtprotoXrayPort(inbound *model.Inbound, oldSettings string) error {
	if inbound.Protocol != model.MTProto {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(inbound.Settings), &parsed); err != nil || parsed == nil {
		return nil
	}
	routed, _ := parsed["routeThroughXray"].(bool)
	if !routed {
		_, hadPort := parsed["routeXrayPort"]
		_, hadTag := parsed["outboundTag"]
		if !hadPort && !hadTag {
			return nil
		}
		delete(parsed, "routeXrayPort")
		delete(parsed, "outboundTag")
		if bs, err := json.MarshalIndent(parsed, "", "  "); err == nil {
			inbound.Settings = string(bs)
		} else {
			logger.Warning("mtproto: failed to marshal settings after disabling routing:", err)
		}
		return nil
	}

	// Prefer the already-stored port (carried across edits), then any value the
	// client sent, then allocate a fresh one.
	port := parseRouteXrayPort(oldSettings)
	if port <= 0 {
		port = settingsRouteXrayPort(parsed)
	}
	if port <= 0 {
		allocated, err := mtproto.FreeLocalPort()
		if err != nil {
			return common.NewError("mtproto: could not allocate an Xray egress port:", err)
		}
		port = allocated
	}
	if settingsRouteXrayPort(parsed) == port {
		return nil
	}
	parsed["routeXrayPort"] = port
	bs, err := json.MarshalIndent(parsed, "", "  ")
	if err != nil {
		return common.NewError("mtproto: could not persist the Xray egress port:", err)
	}
	inbound.Settings = string(bs)
	return nil
}

// AddInbound creates a new inbound configuration.
// It validates port uniqueness, client email uniqueness, and required fields,
// then saves the inbound to the database and optionally adds it to the running Xray instance.
// Returns the created inbound, whether Xray needs restart, and any error.
func (s *InboundService) AddInbound(inbound *model.Inbound) (*model.Inbound, bool, error) {
	return s.addInbound(inbound, false)
}

// AddInboundPreservingExistingClients imports an inbound without allowing its
// embedded client payload to overwrite canonical destination client records.
// New clients are still created and all imported associations are preserved.
func (s *InboundService) AddInboundPreservingExistingClients(inbound *model.Inbound) (*model.Inbound, bool, error) {
	if inbound == nil {
		return nil, false, common.NewError("inbound is required")
	}
	if err := s.PrepareInboundImport(inbound); err != nil {
		return inbound, false, err
	}
	return s.addInbound(inbound, true)
}

func (s *InboundService) addInbound(inbound *model.Inbound, preserveExistingClients bool) (*model.Inbound, bool, error) {
	var nativeCanonicalClients []model.Client
	if inbound != nil && isNativeProtocol(inbound.Protocol) {
		var captureErr error
		nativeCanonicalClients, captureErr = s.GetClients(inbound)
		if captureErr != nil {
			return inbound, false, captureErr
		}
	}
	if inbound != nil && inbound.Protocol == model.L2TP {
		l2tpInboundMu.Lock()
		defer l2tpInboundMu.Unlock()
	}
	if err := normalizeTuicSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := normalizeNativeInboundSettings(inbound); err != nil {
		return inbound, false, err
	}
	// Normalize streamSettings based on protocol
	s.normalizeStreamSettings(inbound)
	if err := validateXDriveStorage(inbound.StreamSettings); err != nil {
		return inbound, false, err
	}
	s.normalizeMtprotoSecret(inbound)
	if err := s.normalizeL2TPSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := s.normalizePPPVPNSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := s.normalizeAmneziaWGSettings(inbound); err != nil {
		return inbound, false, err
	}
	if inbound.NodeID != nil && !isNodeEligibleProtocol(inbound.Protocol) {
		return inbound, false, common.NewErrorf("%s inbounds cannot be assigned to a node", inbound.Protocol)
	}
	if inbound.Protocol == model.L2TP {
		if inbound.NodeID != nil {
			return inbound, false, common.NewError("l2tp/ipsec is supported only on the local Linux host")
		}
		if err := s.checkL2TPSingleton(0); err != nil {
			return inbound, false, err
		}
	}
	if inbound.Protocol == model.OpenVPN && inbound.NodeID != nil {
		return inbound, false, common.NewError("openvpn is supported only on the local Linux host")
	}
	if err := s.normalizeMtprotoXrayPort(inbound, ""); err != nil {
		return inbound, false, err
	}
	inbound.SubSortIndex = normalizeSubSortIndex(inbound.SubSortIndex)
	if err := normalizeInboundShareAddressStrict(inbound); err != nil {
		return inbound, false, err
	}

	conflict, err := s.checkPortConflict(inbound, 0)
	if err != nil {
		return inbound, false, err
	}
	if conflict != nil {
		return inbound, false, common.NewError(conflict.String())
	}

	inbound.Tag, err = s.resolveInboundTag(inbound, 0)
	if err != nil {
		return inbound, false, err
	}

	clients, err := s.GetClients(inbound)
	if err != nil {
		return inbound, false, err
	}
	if inbound.Protocol == model.L2TP {
		if err := validateL2TPClientCredentials(clients); err != nil {
			return inbound, false, err
		}
	}
	if inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP {
		if err := validatePPPVPNClientCredentials(inbound.Protocol, clients); err != nil {
			return inbound, false, err
		}
	}
	if !preserveExistingClients {
		existEmail, err := s.clientService.checkEmailsExistForClients(s, clients, nil)
		if err != nil {
			return inbound, false, err
		}
		if existEmail != "" {
			return inbound, false, common.NewError("Duplicate email:", existEmail)
		}
	}

	// Ensure created_at and updated_at on clients in settings. Import-preserving
	// flows keep the canonical destination timestamps in the payload; updating
	// them here would make a harmless association import look like a client edit.
	if !preserveExistingClients && len(clients) > 0 && !isNativeProtocol(inbound.Protocol) {
		var settings map[string]any
		if err2 := json.Unmarshal([]byte(inbound.Settings), &settings); err2 == nil && settings != nil {
			now := time.Now().Unix() * 1000
			updatedClients := make([]model.Client, 0, len(clients))
			for _, c := range clients {
				if c.CreatedAt == 0 {
					c.CreatedAt = now
				}
				c.UpdatedAt = now
				updatedClients = append(updatedClients, c)
			}
			settings["clients"] = updatedClients
			if bs, err3 := json.MarshalIndent(settings, "", "  "); err3 == nil {
				inbound.Settings = string(bs)
			} else {
				logger.Debug("Unable to marshal inbound settings with timestamps:", err3)
			}
		} else if err2 != nil {
			logger.Debug("Unable to parse inbound settings for timestamps:", err2)
		}
	}

	// Secure client ID
	for _, client := range clients {
		switch inbound.Protocol {
		case "trojan", "masque":
			if client.Password == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		case "shadowsocks":
			if client.Email == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		case "hysteria":
			if client.Auth == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		case model.WireGuard, model.AmneziaWG:
			if client.PublicKey == "" {
				return inbound, false, common.NewError("wireguard client requires a key")
			}
		case model.L2TP, model.SSTP, model.PPTP:
			if client.Email == "" || client.Password == "" {
				return inbound, false, common.NewErrorf("%s clients require email and password", inbound.Protocol)
			}
		case model.TUIC:
			if client.ID == "" {
				return inbound, false, common.NewError("empty client ID")
			}
			if client.Password == "" {
				return inbound, false, common.NewError("tuic client requires a password")
			}
			if client.Email == "" {
				return inbound, false, common.NewError("empty client email")
			}
		case model.AnyTLS, model.Naive, model.ShadowTLS:
			if client.Email == "" || client.Password == "" {
				return inbound, false, common.NewErrorf("%s clients require email and password", inbound.Protocol)
			}
		default:
			if client.ID == "" {
				return inbound, false, common.NewError("empty client ID")
			}
		}
	}

	db := database.GetDB()
	tx := db.Begin()
	markDirty := false
	defer func() {
		if err != nil {
			tx.Rollback()
			return
		}
		tx.Commit()
		if markDirty && inbound.NodeID != nil {
			if dErr := (&NodeService{}).MarkNodeDirty(*inbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty failed:", dErr)
			}
		}
	}()

	// Omit the ClientStats has-many association: GORM's cascade would INSERT
	// those rows with an ON CONFLICT target on the primary key only, which
	// collides with the globally-unique client_traffics.email when an imported
	// inbound carries clients that another inbound already created (e.g.
	// importing two inbounds that share the same clients). We insert the stats
	// ourselves below with the same email-conflict guard AddClientStat uses.
	err = tx.Omit("ClientStats").Save(inbound).Error
	if err != nil {
		return inbound, false, err
	}
	if inbound.NodeID == nil && inbound.Protocol == model.TUIC {
		if self := tuicSocksSelfConflict(inbound, inbound.Id); self != "" {
			err = common.NewError(self)
			return inbound, false, err
		}
		conflict, cErr := checkTuicSocksRelayCollision(tx, inbound.Id)
		if cErr != nil {
			err = cErr
			return inbound, false, err
		}
		if conflict != nil {
			err = common.NewError(conflict.String())
			return inbound, false, err
		}
		conflict, cErr = checkTuicSocksReverseConflict(tx, inbound.Id)
		if cErr != nil {
			err = cErr
			return inbound, false, err
		}
		if conflict != nil {
			err = common.NewError(conflict.String())
			return inbound, false, err
		}
	}
	// Imported stats first, so their traffic counters survive; emails that
	// already own a (shared) row are skipped instead of tripping the unique
	// constraint.
	for i := range inbound.ClientStats {
		inbound.ClientStats[i].Email = strings.TrimSpace(inbound.ClientStats[i].Email)
		if inbound.ClientStats[i].Email == "" {
			continue
		}
		var existingTraffic xray.ClientTraffic
		lookup := tx.Where("LOWER(TRIM(email)) = LOWER(?)", inbound.ClientStats[i].Email).First(&existingTraffic)
		if lookup.Error == nil {
			// Traffic rows are shared by email across inbounds. Keep the
			// destination counters and limits when an import uses a different
			// spelling or carries stale duplicate statistics.
			continue
		}
		if !database.IsNotFound(lookup.Error) {
			err = lookup.Error
			return inbound, false, err
		}
		inbound.ClientStats[i].Id = 0
		inbound.ClientStats[i].InboundId = inbound.Id
		if err = tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "email"}},
			DoNothing: true,
		}).Create(&inbound.ClientStats[i]).Error; err != nil {
			return inbound, false, err
		}
	}
	// Then make sure every client has a stats row. AddClientStat is a no-op
	// where one exists (including the rows just inserted), and fills the gap
	// for clients an import payload didn't carry stats for.
	for _, client := range clients {
		if err = s.AddClientStat(tx, inbound.Id, &client); err != nil {
			return inbound, false, err
		}
	}

	clientsForSync := clients
	if isNativeProtocol(inbound.Protocol) {
		// normalizeNativeInboundSettings removes generic bookkeeping from the
		// persisted envelope; retain the pre-normalization input only for
		// creating previously unseen canonical client records.
		clientsForSync = nativeCanonicalClients
	}
	if preserveExistingClients {
		err = s.clientService.SyncInboundPreservingExisting(tx, inbound.Id, clientsForSync)
	} else {
		err = s.clientService.SyncInbound(tx, inbound.Id, clientsForSync)
	}
	if err != nil {
		return inbound, false, err
	}

	// Before the deferred commit, so a node in "selected" sync mode cannot
	// sweep the new central row in the gap before its tag is allowed.
	if inbound.NodeID != nil {
		if aErr := (&NodeService{}).EnsureInboundTagAllowed(*inbound.NodeID, inbound.Tag); aErr != nil {
			logger.Warning("allow inbound tag on node failed:", aErr)
		}
	}

	needRestart := false
	// Native sidecar reconciliation is owned by NativeSidecarJob; never send
	// these protocol names to Xray's runtime API.
	if inbound.Enable && !isNativeProtocol(inbound.Protocol) {
		rt, push, dirty, perr := s.nodePushPlan(inbound)
		if perr != nil {
			err = perr
			return inbound, false, err
		}
		if dirty {
			markDirty = true
		}
		if push {
			payload := inbound
			if inbound.NodeID == nil && (inbound.Protocol == model.MTProto || inbound.Protocol == model.TUIC || inbound.Protocol == model.OpenVPN || inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP) {
				built, bErr := s.buildInboundForLocalRuntime(tx, inbound)
				if bErr != nil {
					err = fmt.Errorf("build filtered daemon settings: %w", bErr)
					return inbound, false, err
				}
				payload = built
			}
			if err1 := rt.AddInbound(context.Background(), payload); err1 == nil {
				logger.Debug("New inbound added on", rt.Name(), ":", inbound.Tag)
			} else {
				logger.Debug("Unable to add inbound on", rt.Name(), ":", err1)
				if inbound.NodeID != nil {
					markDirty = true
				} else {
					needRestart = true
				}
			}
		}
	}

	// A routed mtproto inbound is not an Xray inbound itself, so the runtime
	// push above only (re)starts the mtg sidecar. The egress SOCKS bridge lives
	// in the generated config, so force a regen to wire it in. The same goes
	// for the TPROXY relay of OpenVPN/L2TP inbounds.
	if mtprotoRoutesThroughXray(inbound) || daemonRelayRoutesThroughXray(inbound) {
		needRestart = true
	}

	return inbound, needRestart, err
}

// localDaemonInboundHasAttachments reports whether a local daemon inbound still
// has a credential or canonical link to retire. A detached client retains its
// traffic history, but it must no longer keep an otherwise empty test/migrated
// inbound permanently undeletable. Malformed settings fail closed.
func localDaemonInboundHasAttachments(db *gorm.DB, inbound *model.Inbound) (bool, error) {
	if db == nil || inbound == nil {
		return false, errors.New("database and inbound are required")
	}
	var linked int64
	if err := db.Model(&model.ClientInbound{}).Where("inbound_id = ?", inbound.Id).Count(&linked).Error; err != nil {
		return false, err
	}
	if linked > 0 {
		return true, nil
	}

	var settings map[string]json.RawMessage
	if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil || settings == nil {
		if err == nil {
			err = errors.New("settings are null")
		}
		return false, fmt.Errorf("cannot verify local %s inbound %d credentials: %w", inbound.Protocol, inbound.Id, err)
	}
	raw, present := settings["clients"]
	if !present || strings.TrimSpace(string(raw)) == "null" {
		return false, nil
	}
	var clients []json.RawMessage
	if err := json.Unmarshal(raw, &clients); err != nil {
		return false, fmt.Errorf("cannot verify local %s inbound %d credentials: %w", inbound.Protocol, inbound.Id, err)
	}
	return len(clients) > 0, nil
}

func (s *InboundService) DelInbound(id int) (bool, error) {
	db := database.GetDB()

	needRestart := false
	markDirty := false
	var ib model.Inbound
	loadErr := db.Model(model.Inbound{}).Where("id = ?", id).First(&ib).Error
	if loadErr == nil {
		if err := rejectInboundNodeIncidents(db, &ib); err != nil {
			return false, err
		}
		// A daemon stop or missing marker does not prove that all sessions
		// stopped and published their final accounting. Keep an inbound with
		// active credentials/links for manual review, but allow deletion after
		// every client has been explicitly detached. Detach preserves the
		// canonical traffic total, so an empty migrated/test inbound must not
		// remain permanently undeletable.
		if ib.NodeID == nil && (ib.Protocol == model.OpenVPN || ib.Protocol == model.L2TP || ib.Protocol == model.SSTP || ib.Protocol == model.PPTP) {
			hasAttachments, attachmentErr := localDaemonInboundHasAttachments(db, &ib)
			if attachmentErr != nil {
				return false, attachmentErr
			}
			if hasAttachments {
				return false, fmt.Errorf("local %s inbound %d requires verified disconnect and accounting before removal", ib.Protocol, ib.Id)
			}
		}
	} else if !database.IsNotFound(loadErr) {
		return false, loadErr
	}
	if loadErr == nil && ib.Protocol == model.L2TP {
		l2tpInboundMu.Lock()
		defer l2tpInboundMu.Unlock()
	}
	if loadErr == nil && !isNativeProtocol(ib.Protocol) {
		shouldPushToRuntime := ib.NodeID != nil || ib.Enable || ib.Protocol == model.L2TP || ib.Protocol == model.SSTP || ib.Protocol == model.PPTP
		if shouldPushToRuntime {
			rt, push, dirty, perr := s.nodePushPlan(&ib)
			if perr != nil {
				logger.Warning("DelInbound: node lookup failed, deleting central row anyway:", perr)
				markDirty = true
			} else if push {
				if err1 := rt.DelInbound(context.Background(), &ib); err1 == nil {
					logger.Debug("Inbound deleted on", rt.Name(), ":", ib.Tag)
				} else {
					logger.Warning("DelInbound on", rt.Name(), "failed, deleting central row anyway:", err1)
					if ib.NodeID == nil {
						needRestart = true
					} else {
						markDirty = true
					}
				}
			} else if ib.NodeID == nil {
				needRestart = true
			} else if dirty {
				markDirty = true
			}
		} else {
			logger.Debug("DelInbound: skipping runtime push for disabled local inbound id:", id)
		}
	} else {
		logger.Debug("DelInbound: inbound not found, id:", id)
	}

	// The associations are part of the inbound's ownership boundary. Keep their
	// removal atomic with the canonical inbound row so a failed delete cannot
	// silently orphan reseller scope, and a successful delete cannot leave a
	// stale assignment that blocks a later reseller edit.
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := s.clientService.DetachInbound(tx, id); err != nil {
			return err
		}
		if err := tx.Where("inbound_id = ?", id).Delete(&model.ResellerInbound{}).Error; err != nil {
			return err
		}
		return tx.Delete(model.Inbound{}, id).Error
	}); err != nil {
		return needRestart, err
	}
	if markDirty && ib.NodeID != nil {
		if dErr := (&NodeService{}).MarkNodeDirty(*ib.NodeID); dErr != nil {
			logger.Warning("mark node dirty failed:", dErr)
		}
	}
	if !database.IsPostgres() {
		var count int64
		if err := db.Model(&model.Inbound{}).Count(&count).Error; err != nil {
			return needRestart, err
		}
		if count == 0 {
			if err := db.Exec("DELETE FROM sqlite_sequence WHERE name = ?", "inbounds").Error; err != nil {
				return needRestart, err
			}
		}
	}
	// Drop the egress SOCKS bridge a routed mtproto inbound left in the
	// config, or the TPROXY relay of an OpenVPN/L2TP inbound.
	if mtprotoRoutesThroughXray(&ib) || daemonRelayRoutesThroughXray(&ib) {
		needRestart = true
	}
	return needRestart, nil
}

type BulkDelInboundResult struct {
	Deleted int                    `json:"deleted"`
	Skipped []BulkDelInboundReport `json:"skipped,omitempty"`
}

type BulkDelInboundReport struct {
	Id     int    `json:"id"`
	Reason string `json:"reason"`
}

// DelInbounds removes every inbound in the list, reusing the single-delete
// path per id. Failures are recorded in Skipped and processing continues for
// the rest; the aggregated needRestart is returned so the caller restarts
// xray at most once.
func (s *InboundService) DelInbounds(ids []int) (BulkDelInboundResult, bool, error) {
	result := BulkDelInboundResult{}
	needRestart := false
	for _, id := range ids {
		r, err := s.DelInbound(id)
		if err != nil {
			result.Skipped = append(result.Skipped, BulkDelInboundReport{Id: id, Reason: err.Error()})
			continue
		}
		result.Deleted++
		if r {
			needRestart = true
		}
	}
	return result, needRestart, nil
}

func (s *InboundService) GetInbound(id int) (*model.Inbound, error) {
	db := database.GetDB()
	inbound := &model.Inbound{}
	err := db.Model(model.Inbound{}).First(inbound, id).Error
	if err != nil {
		return nil, err
	}
	return inbound, nil
}

func (s *InboundService) GetInboundDetail(id int) (*model.Inbound, error) {
	db := database.GetDB()
	inbound := &model.Inbound{}
	err := db.Model(model.Inbound{}).Preload("ClientStats").First(inbound, id).Error
	if err != nil {
		return nil, err
	}
	s.enrichClientStats(db, []*model.Inbound{inbound})
	s.overlayInboundsClientStats(db, []*model.Inbound{inbound})
	return inbound, nil
}

func (s *InboundService) SetInboundEnable(id int, enable bool) (bool, error) {
	inbound, err := s.GetInbound(id)
	if err != nil {
		return false, err
	}
	if inbound.Enable == enable {
		return false, nil
	}
	if inbound.Protocol == model.OpenVPN && inbound.NodeID != nil {
		return false, common.NewError("openvpn is supported only on the local Linux host")
	}
	if isNativeProtocol(inbound.Protocol) {
		// The next NativeSidecarJob tick owns the stop/start boundary. A toggle
		// must not call Xray's inbound API or cause an unrelated Xray restart.
		if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", id).Update("enable", enable).Error; err != nil {
			return false, err
		}
		return false, nil
	}

	// Resolve the plan before persisting the toggle. Otherwise a missing node
	// can leave the DB changed without applying or scheduling runtime recovery,
	// and a retry would incorrectly see the requested state as already done.
	rt, push, dirty, perr := s.nodePushPlan(inbound)
	if perr != nil {
		return false, perr
	}
	db := database.GetDB()
	var daemonPayload *model.Inbound
	if inbound.NodeID == nil && push && enable && (inbound.Protocol == model.OpenVPN || inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP) {
		// Do this before persisting the toggle: failing open to unfiltered
		// settings can re-enable credentials disabled by quota or expiry.
		daemonPayload, err = s.buildRuntimeInboundForAPI(db, inbound)
		if err != nil {
			return false, fmt.Errorf("build filtered daemon settings: %w", err)
		}
		daemonPayload.Enable = true
	}
	if err := db.Model(model.Inbound{}).Where("id = ?", id).
		Update("enable", enable).Error; err != nil {
		return false, err
	}
	inbound.Enable = enable

	needRestart := false

	// Remote nodes interpret DelInbound as a real row delete (it hits
	// panel/api/inbounds/del/:id on the remote), so toggling the enable
	// switch on a remote inbound used to wipe the row entirely (#4402).
	// PATCH the remote row via UpdateInbound instead — preserves the
	// settings/client history and just flips the enable flag.
	if inbound.NodeID != nil {
		if push {
			if err := rt.UpdateInbound(context.Background(), inbound, inbound); err != nil {
				logger.Warning("SetInboundEnable: remote UpdateInbound on", rt.Name(), "failed:", err)
				dirty = true
			}
		}
		if dirty {
			if dErr := (&NodeService{}).MarkNodeDirty(*inbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty failed:", dErr)
			}
		}
		return false, nil
	}

	if !push {
		return true, nil
	}

	// The daemons' relay listener lives in the generated Xray config, so an
	// enable/disable flip must regenerate it too (hot-applied).
	if daemonRelayRoutesThroughXray(inbound) || inbound.Protocol == model.OpenVPN || inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP {
		needRestart = true
	}

	if inbound.Protocol == model.OpenVPN || inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP {
		payload := inbound
		if daemonPayload != nil {
			payload = daemonPayload
		}
		if err := rt.UpdateInbound(context.Background(), inbound, payload); err != nil {
			logger.Debug("SetInboundEnable: UpdateInbound on", rt.Name(), "failed:", err)
			needRestart = true
		}
		return needRestart, nil
	}

	if err := rt.DelInbound(context.Background(), inbound); err != nil &&
		!strings.Contains(err.Error(), "not found") {
		logger.Debug("SetInboundEnable: DelInbound on", rt.Name(), "failed:", err)
		needRestart = true
	}
	if !enable {
		return needRestart, nil
	}

	runtimeInbound, err := s.buildRuntimeInboundForAPI(db, inbound)
	if err != nil {
		logger.Debug("SetInboundEnable: build runtime config failed:", err)
		return true, nil
	}
	if err := rt.AddInbound(context.Background(), runtimeInbound); err != nil {
		logger.Debug("SetInboundEnable: AddInbound on", rt.Name(), "failed:", err)
		needRestart = true
	}
	return needRestart, nil
}

func (s *InboundService) UpdateInbound(inbound *model.Inbound) (*model.Inbound, bool, error) {
	if inbound != nil && inbound.Protocol == model.L2TP {
		l2tpInboundMu.Lock()
		defer l2tpInboundMu.Unlock()
	}
	if inbound == nil {
		return nil, false, errors.New("inbound is required")
	}
	var nativeCanonicalClients []model.Client
	if isNativeProtocol(inbound.Protocol) {
		var captureErr error
		nativeCanonicalClients, captureErr = s.GetClients(inbound)
		if captureErr != nil {
			return inbound, false, captureErr
		}
	}
	oldInbound, err := s.GetInbound(inbound.Id)
	if err != nil {
		return inbound, false, err
	}
	// Preserve omitted daemon clients before normalization can synthesize an
	// empty clients array. Only inherit from the same protocol.
	if oldInbound.Protocol == inbound.Protocol {
		preserveDaemonInboundClients(inbound, oldInbound.Settings)
	}
	if err := normalizeTuicSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := normalizeNativeInboundSettings(inbound); err != nil {
		return inbound, false, err
	}
	// Normalize streamSettings based on protocol
	s.normalizeStreamSettings(inbound)
	// Strict Cloudflare Tunnel routes move the origin to loopback. Do this
	// check after stream normalization so an edit cannot reopen the server IP
	// or convert its transport behind the tunnel without explicit route removal.
	if err := ensureStrictTunnelInboundInvariant(inbound); err != nil {
		return inbound, false, err
	}
	if err := validateXDriveStorage(inbound.StreamSettings); err != nil {
		return inbound, false, err
	}
	s.normalizeMtprotoSecret(inbound)
	if err := s.normalizeL2TPSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := s.normalizePPPVPNSettings(inbound); err != nil {
		return inbound, false, err
	}
	if err := s.normalizeAmneziaWGSettings(inbound); err != nil {
		return inbound, false, err
	}
	if inbound.Protocol == model.L2TP {
		if err := s.checkL2TPSingleton(inbound.Id); err != nil {
			return inbound, false, err
		}
	}
	inbound.SubSortIndex = normalizeSubSortIndex(inbound.SubSortIndex)

	conflict, err := s.checkPortConflict(inbound, inbound.Id)
	if err != nil {
		return inbound, false, err
	}
	if conflict != nil {
		return inbound, false, common.NewError(conflict.String())
	}

	oldRuntime := *oldInbound
	// Protocol conversion otherwise bypasses the local daemon inbound deletion
	// guard, discarding the runtime identity while final session traffic
	// is still unproven. Disabling the inbound remains a separate operation.
	if oldInbound.NodeID == nil && oldInbound.Protocol != inbound.Protocol &&
		(oldInbound.Protocol == model.OpenVPN || oldInbound.Protocol == model.L2TP || oldInbound.Protocol == model.SSTP || oldInbound.Protocol == model.PPTP) {
		return inbound, false, fmt.Errorf("local %s inbound %d requires verified disconnect and accounting before protocol conversion", oldInbound.Protocol, oldInbound.Id)
	}
	inbound.NodeID = oldInbound.NodeID
	if inbound.NodeID != nil && !isNodeEligibleProtocol(inbound.Protocol) {
		return inbound, false, common.NewErrorf("%s inbounds cannot be assigned to a node", inbound.Protocol)
	}
	if inbound.Protocol == model.L2TP && inbound.NodeID != nil {
		return inbound, false, common.NewError("l2tp/ipsec is supported only on the local Linux host")
	}
	if inbound.Protocol == model.OpenVPN && inbound.NodeID != nil {
		return inbound, false, common.NewError("openvpn is supported only on the local Linux host")
	}
	if inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP {
		if inbound.NodeID != nil {
			return inbound, false, common.NewErrorf("%s is supported only on the local Linux host", inbound.Protocol)
		}
		clients, clientErr := s.GetClients(inbound)
		if clientErr != nil {
			return inbound, false, clientErr
		}
		if clientErr = validatePPPVPNClientCredentials(inbound.Protocol, clients); clientErr != nil {
			return inbound, false, clientErr
		}
	}
	if inbound.Protocol == model.L2TP {
		clients, clientErr := s.GetClients(inbound)
		if clientErr != nil {
			return inbound, false, clientErr
		}
		if clientErr = validateL2TPClientCredentials(clients); clientErr != nil {
			return inbound, false, clientErr
		}
	}
	if inbound.Protocol == model.TUIC {
		clients, clientErr := s.GetClients(inbound)
		if clientErr != nil {
			return inbound, false, clientErr
		}
		for _, client := range clients {
			if client.ID == "" {
				return inbound, false, common.NewError("empty client ID")
			}
			if client.Password == "" {
				return inbound, false, common.NewError("tuic client requires a password")
			}
			if client.Email == "" {
				return inbound, false, common.NewError("empty client email")
			}
		}
	}
	// Capture the pre-edit routing state before oldInbound.Settings is replaced
	// with the new settings further down, then ensure a routed inbound keeps a
	// stable egress port (reusing the one already stored).
	oldRoutedMtproto := mtprotoRoutesThroughXray(oldInbound)
	oldRoutedDaemon := daemonRelayRoutesThroughXray(oldInbound)
	if err := s.normalizeMtprotoXrayPort(inbound, oldInbound.Settings); err != nil {
		return inbound, false, err
	}

	tag := oldInbound.Tag
	oldBits := inboundTransports(oldInbound.Protocol, oldInbound.StreamSettings, oldInbound.Settings)
	oldTagWasAuto := isAutoGeneratedTag(tag, oldInbound.Port, oldInbound.NodeID, oldBits)

	db := database.GetDB()
	tx := db.Begin()

	markDirty := false
	defer func() {
		if err != nil {
			tx.Rollback()
			return
		}
		tx.Commit()
		if markDirty && oldInbound.NodeID != nil {
			if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty failed:", dErr)
			}
		}
	}()

	err = s.updateClientTraffics(tx, oldInbound, inbound)
	if err != nil {
		return inbound, false, err
	}

	// Ensure created_at and updated_at exist in inbound.Settings clients
	{
		var oldSettings map[string]any
		_ = json.Unmarshal([]byte(oldInbound.Settings), &oldSettings)
		emailToCreated := map[string]int64{}
		emailToUpdated := map[string]int64{}
		if oldSettings != nil {
			if oc, ok := oldSettings["clients"].([]any); ok {
				for _, it := range oc {
					if m, ok2 := it.(map[string]any); ok2 {
						if email, ok3 := m["email"].(string); ok3 {
							switch v := m["created_at"].(type) {
							case float64:
								emailToCreated[transferEmailKey(email)] = int64(v)
							case int64:
								emailToCreated[transferEmailKey(email)] = v
							}
							switch v := m["updated_at"].(type) {
							case float64:
								emailToUpdated[transferEmailKey(email)] = int64(v)
							case int64:
								emailToUpdated[transferEmailKey(email)] = v
							}
						}
					}
				}
			}
		}
		var newSettings map[string]any
		if err2 := json.Unmarshal([]byte(inbound.Settings), &newSettings); err2 == nil && newSettings != nil {
			now := time.Now().Unix() * 1000
			if nSlice, ok := newSettings["clients"].([]any); ok {
				for i := range nSlice {
					if m, ok2 := nSlice[i].(map[string]any); ok2 {
						email, _ := m["email"].(string)
						if _, ok3 := m["created_at"]; !ok3 {
							if v, ok4 := emailToCreated[transferEmailKey(email)]; ok4 && v > 0 {
								m["created_at"] = v
							} else {
								m["created_at"] = now
							}
						}
						// Preserve client's updated_at if present; do not bump on parent inbound update
						if _, hasUpdated := m["updated_at"]; !hasUpdated {
							if v, ok4 := emailToUpdated[transferEmailKey(email)]; ok4 && v > 0 {
								m["updated_at"] = v
							}
						}
						nSlice[i] = m
					}
				}
				newSettings["clients"] = nSlice
				if bs, err3 := json.MarshalIndent(newSettings, "", "  "); err3 == nil {
					inbound.Settings = string(bs)
				}
			}
		}
	}
	// Parent inbound edits add generic client timestamps above. Collapse them
	// again before persistence so the sidecar sees only its closed client form.
	if err := normalizeNativeInboundSettings(inbound); err != nil {
		return inbound, false, err
	}

	oldInbound.Total = inbound.Total
	oldInbound.Remark = inbound.Remark
	oldInbound.SubSortIndex = inbound.SubSortIndex
	oldInbound.Enable = inbound.Enable
	preserveDaemonInboundClients(inbound, oldInbound.Settings)
	oldInbound.ExpiryTime = inbound.ExpiryTime
	oldInbound.TrafficReset = inbound.TrafficReset
	oldInbound.Listen = inbound.Listen
	oldInbound.Port = inbound.Port
	oldInbound.Protocol = inbound.Protocol
	oldInbound.Settings = inbound.Settings
	oldInbound.StreamSettings = inbound.StreamSettings
	oldInbound.Sniffing = inbound.Sniffing
	if strings.TrimSpace(inbound.ShareAddrStrategy) == "" {
		normalizeInboundShareAddress(oldInbound)
		inbound.ShareAddrStrategy = oldInbound.ShareAddrStrategy
		inbound.ShareAddr = oldInbound.ShareAddr
	} else {
		if err := normalizeInboundShareAddressStrict(inbound); err != nil {
			return inbound, false, err
		}
		oldInbound.ShareAddrStrategy = inbound.ShareAddrStrategy
		oldInbound.ShareAddr = inbound.ShareAddr
	}
	if oldTagWasAuto && inbound.Tag == tag {
		inbound.Tag = ""
	}
	oldInbound.Tag, err = s.resolveInboundTag(inbound, inbound.Id)
	if err != nil {
		return inbound, false, err
	}
	inbound.Tag = oldInbound.Tag

	needRestart := false
	// Native inbounds are never Xray runtime objects. Their persisted desired
	// state is reconciled solely by NativeSidecarJob after this transaction.
	if !isNativeProtocol(oldRuntime.Protocol) && !isNativeProtocol(oldInbound.Protocol) {
		rt, push, dirty, perr := s.nodePushPlan(oldInbound)
		if perr != nil {
			err = perr
			return inbound, false, err
		}
		if dirty {
			markDirty = true
		}
		if oldInbound.NodeID == nil {
			if !push {
				needRestart = true
			} else if oldRuntime.Protocol == model.TUIC || oldInbound.Protocol == model.TUIC ||
				oldRuntime.Protocol == model.OpenVPN || oldInbound.Protocol == model.OpenVPN ||
				oldRuntime.Protocol == model.L2TP || oldInbound.Protocol == model.L2TP ||
				oldRuntime.Protocol == model.SSTP || oldInbound.Protocol == model.SSTP ||
				oldRuntime.Protocol == model.PPTP || oldInbound.Protocol == model.PPTP {
				oldSnapshot := oldRuntime
				oldSnapshot.Tag = tag
				payload := oldInbound
				if oldInbound.Enable && (oldInbound.Protocol == model.TUIC || oldInbound.Protocol == model.OpenVPN || oldInbound.Protocol == model.L2TP || oldInbound.Protocol == model.SSTP || oldInbound.Protocol == model.PPTP) {
					built, bErr := s.buildInboundForLocalRuntime(tx, oldInbound)
					if bErr != nil {
						err = fmt.Errorf("build filtered daemon settings: %w", bErr)
						return inbound, false, err
					}
					payload = built
				}
				if err2 := rt.UpdateInbound(context.Background(), &oldSnapshot, payload); err2 != nil {
					logger.Debug("Unable to update daemon/TUIC inbound on", rt.Name(), ":", err2)
					needRestart = true
				}
			} else {
				oldSnapshot := oldRuntime
				oldSnapshot.Tag = tag
				if err2 := rt.DelInbound(context.Background(), &oldSnapshot); err2 == nil {
					logger.Debug("Old inbound deleted on", rt.Name(), ":", tag)
				}
				if inbound.Enable {
					runtimeInbound, err2 := s.buildRuntimeInboundForAPI(tx, oldInbound)
					if err2 != nil {
						logger.Debug("Unable to prepare runtime inbound config:", err2)
						needRestart = true
					} else if err2 := rt.AddInbound(context.Background(), runtimeInbound); err2 == nil {
						logger.Debug("Updated inbound added on", rt.Name(), ":", oldInbound.Tag)
					} else {
						logger.Debug("Unable to update inbound on", rt.Name(), ":", err2)
						needRestart = true
					}
				}
			}
		} else if push {
			oldSnapshot := oldRuntime
			oldSnapshot.Tag = tag
			if !inbound.Enable {
				if err2 := rt.DelInbound(context.Background(), &oldSnapshot); err2 != nil {
					logger.Warning("Unable to disable inbound on", rt.Name(), ":", err2)
					markDirty = true
				}
			} else if err2 := rt.UpdateInbound(context.Background(), &oldSnapshot, oldInbound); err2 != nil {
				logger.Warning("Unable to update inbound on", rt.Name(), ":", err2)
				markDirty = true
			}
		}
	}

	// A rename must allow the new tag before the deferred commit, or a node in
	// "selected" sync mode would sweep the renamed central row on the next pull.
	if oldInbound.NodeID != nil {
		if aErr := (&NodeService{}).EnsureInboundTagAllowed(*oldInbound.NodeID, oldInbound.Tag); aErr != nil {
			logger.Warning("allow inbound tag on node failed:", aErr)
		}
	}

	if err = tx.Save(oldInbound).Error; err != nil {
		return inbound, false, err
	}
	newClients, gcErr := s.GetClients(oldInbound)
	if gcErr != nil {
		err = gcErr
		return inbound, false, err
	}
	clientsForSync := newClients
	if isNativeProtocol(oldInbound.Protocol) {
		// Use the original request's generic data only to seed new canonical
		// records; the native boundary preserves existing canonical metadata.
		clientsForSync = nativeCanonicalClients
	}
	if err = s.clientService.SyncInbound(tx, oldInbound.Id, clientsForSync); err != nil {
		return inbound, false, err
	}
	// (Re)generate the Xray config whenever routing was or is now enabled, so the
	// egress SOCKS bridge (mtproto) or the TPROXY relay (OpenVPN/L2TP) is
	// added, moved, or dropped to match the new settings.
	if mtprotoRoutesThroughXray(inbound) || oldRoutedMtproto ||
		daemonRelayRoutesThroughXray(inbound) || oldRoutedDaemon {
		needRestart = true
	}
	return inbound, needRestart, nil
}

func (s *InboundService) buildInboundForLocalRuntime(tx *gorm.DB, inbound *model.Inbound) (*model.Inbound, error) {
	return s.buildRuntimeInboundForAPI(tx, inbound)
}

func (s *InboundService) buildRuntimeInboundForAPI(tx *gorm.DB, inbound *model.Inbound) (*model.Inbound, error) {
	if inbound == nil {
		return nil, fmt.Errorf("inbound is nil")
	}
	runtimeInbound := *inbound
	settings := map[string]any{}
	decoder := json.NewDecoder(strings.NewReader(inbound.Settings))
	decoder.UseNumber() // Do not round byte quotas or other integer settings.
	if err := decoder.Decode(&settings); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing inbound settings")
		}
		return nil, err
	}
	strict := inbound.Protocol == model.TUIC || inbound.Protocol == model.OpenVPN || inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP
	clients, ok := settings["clients"].([]any)
	if !ok {
		if _, exists := settings["clients"]; strict && exists {
			return nil, fmt.Errorf("invalid daemon client list")
		}
		return &runtimeInbound, nil
	}
	if strict {
		// Decode just the accounting fields from the original JSON into integers,
		// not float64. A malformed credential is omitted, not treated as unlimited.
		var raw struct {
			Clients []json.RawMessage `json:"clients"`
		}
		if err := json.Unmarshal([]byte(inbound.Settings), &raw); err != nil {
			return nil, err
		}
		if len(raw.Clients) != len(clients) {
			return nil, fmt.Errorf("daemon client list mismatch")
		}
		candidates := make([]model.Client, len(clients))
		for i, item := range raw.Clients {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(item, &fields); err != nil || fields == nil {
				continue
			}
			invalid := false
			for _, name := range []string{"enable", "totalGB", "expiryTime", "activateBefore"} {
				if value, exists := fields[name]; exists && string(value) == "null" {
					invalid = true
					break
				}
			}
			if invalid {
				continue
			}
			var c struct {
				Email          string `json:"email"`
				Enable         *bool  `json:"enable"`
				TotalGB        int64  `json:"totalGB"`
				ExpiryTime     int64  `json:"expiryTime"`
				ActivateBefore int64  `json:"activateBefore"`
			}
			if err := json.Unmarshal(item, &c); err != nil {
				continue
			}
			candidates[i] = model.Client{Email: c.Email, Enable: c.Enable == nil || *c.Enable, TotalGB: c.TotalGB, ExpiryTime: c.ExpiryTime, ActivateBefore: c.ActivateBefore}
		}
		allowed, ids, err := daemonAccountingEligibility(tx, candidates)
		if err != nil {
			return nil, err
		}
		finalClients := make([]any, 0, len(clients))
		for i, client := range clients {
			c, ok := client.(map[string]any)
			if !ok || !allowed[i] {
				continue
			}
			if inbound.Protocol == model.TUIC {
				delete(c, "traffic_id")
				c["traffic_id"] = ids[i]
			}
			finalClients = append(finalClients, c)
		}
		settings["clients"] = finalClients
	} else {
		emails := make([]string, 0, len(clients))
		for _, client := range clients {
			if c, ok := client.(map[string]any); ok {
				if email, _ := c["email"].(string); email != "" {
					emails = append(emails, transferEmailKey(email))
				}
			}
		}
		var stats []xray.ClientTraffic
		q := tx.Model(xray.ClientTraffic{}).Select("id", "email", "enable")
		if len(emails) > 0 {
			q = q.Where("inbound_id = ? OR LOWER(TRIM(email)) IN ?", inbound.Id, emails)
		} else {
			q = q.Where("inbound_id = ?", inbound.Id)
		}
		if err := q.Find(&stats).Error; err != nil {
			return nil, err
		}
		enabled := make(map[string]bool, len(stats))
		for _, row := range stats {
			enabled[transferEmailKey(row.Email)] = row.Enable
		}
		finalClients := make([]any, 0, len(clients))
		for _, client := range clients {
			c, ok := client.(map[string]any)
			if !ok {
				continue
			}
			email, _ := c["email"].(string)
			if enable, exists := enabled[transferEmailKey(email)]; exists && !enable {
				continue
			}
			if enable, ok := c["enable"].(bool); ok && !enable {
				continue
			}
			finalClients = append(finalClients, c)
		}
		settings["clients"] = finalClients
	}
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	runtimeInbound.Settings = string(modifiedSettings)
	return &runtimeInbound, nil
}

// updateClientTraffics syncs the ClientTraffic rows with the inbound's clients
// list: removes rows for emails that disappeared, inserts rows for newly-added
// emails. Uses sets for O(N) lookup — the previous nested-loop implementation
// was O(N²) and degraded into multi-second pauses on inbounds with thousands
// of clients (toggling, saving, or deleting any such inbound felt frozen).
func (s *InboundService) updateClientTraffics(tx *gorm.DB, oldInbound *model.Inbound, newInbound *model.Inbound) error {
	oldClients, err := s.GetClients(oldInbound)
	if err != nil {
		return err
	}
	newClients, err := s.GetClients(newInbound)
	if err != nil {
		return err
	}

	// Email is the unique key for ClientTraffic rows. Clients without an
	// email have no stats row to sync — skip them on both sides instead of
	// risking a unique-constraint hit or accidental delete of an unrelated row.
	oldEmails := make(map[string]struct{}, len(oldClients))
	for i := range oldClients {
		if key := transferEmailKey(oldClients[i].Email); key != "" {
			oldEmails[key] = struct{}{}
		}
	}
	newEmails := make(map[string]struct{}, len(newClients))
	for i := range newClients {
		if key := transferEmailKey(newClients[i].Email); key != "" {
			newEmails[key] = struct{}{}
		}
	}
	if oldInbound.NodeID == nil && (oldInbound.Protocol == model.OpenVPN || oldInbound.Protocol == model.L2TP || oldInbound.Protocol == model.SSTP || oldInbound.Protocol == model.PPTP) {
		// Include canonical links as well as the JSON list: older inbounds may
		// have drifted between these sources. Guard before deleting any stats.
		var linked []string
		if err := tx.Table("clients").Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
			Where("client_inbounds.inbound_id = ?", oldInbound.Id).Pluck("clients.email", &linked).Error; err != nil {
			return err
		}
		for _, client := range oldClients {
			linked = append(linked, client.Email)
		}
		removed := make([]string, 0)
		for _, email := range linked {
			key := transferEmailKey(email)
			if key == "" {
				return errors.New("PPP client identity unavailable during inbound edit")
			}
			if _, kept := newEmails[key]; !kept {
				removed = append(removed, key)
			}
		}
		if err := rejectUnprovenDaemonRemoval(tx, removed, []int{oldInbound.Id}); err != nil {
			return err
		}
	}

	// Drop stats rows for removed emails — but not when a sibling inbound
	// still references the email, since the row is the shared accumulator.
	for i := range oldClients {
		email := oldClients[i].Email
		if email == "" {
			continue
		}
		if _, kept := newEmails[transferEmailKey(email)]; kept {
			continue
		}
		stillUsed, err := s.emailUsedByOtherInbounds(email, oldInbound.Id)
		if err != nil {
			return err
		}
		if stillUsed {
			continue
		}
		if err := s.DelClientStat(tx, email); err != nil {
			return err
		}
		// Keep inbound_client_ips in sync when the inbound edit drops an
		// email, so the IP-limit job doesn't keep a ghost tracking row (#4963).
		if err := s.DelClientIPs(tx, email); err != nil {
			return err
		}
	}
	for i := range newClients {
		email := newClients[i].Email
		if email == "" {
			continue
		}
		if _, existed := oldEmails[transferEmailKey(email)]; existed {
			if err := s.UpdateClientStat(tx, email, &newClients[i]); err != nil {
				return err
			}
			continue
		}
		if err := s.AddClientStat(tx, oldInbound.Id, &newClients[i]); err != nil {
			return err
		}
	}
	return nil
}

func (s *InboundService) GetInboundTags() (string, error) {
	db := database.GetDB()
	var inboundTags []string
	err := db.Model(model.Inbound{}).Select("tag").Find(&inboundTags).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return "", err
	}
	tags, _ := json.Marshal(inboundTags)
	return string(tags), nil
}

func (s *InboundService) GetClientReverseTags() (string, error) {
	db := database.GetDB()
	var inbounds []model.Inbound
	err := db.Model(model.Inbound{}).Select("settings").Where("protocol = ?", "vless").Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return "[]", err
	}

	tagSet := make(map[string]struct{})
	for _, inbound := range inbounds {
		var settings map[string]any
		if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil {
			continue
		}
		clients, ok := settings["clients"].([]any)
		if !ok {
			continue
		}
		for _, client := range clients {
			clientMap, ok := client.(map[string]any)
			if !ok {
				continue
			}
			reverse, ok := clientMap["reverse"].(map[string]any)
			if !ok {
				continue
			}
			tag, _ := reverse["tag"].(string)
			tag = strings.TrimSpace(tag)
			if tag != "" {
				tagSet[tag] = struct{}{}
			}
		}
	}

	rawTags := make([]string, 0, len(tagSet))
	for tag := range tagSet {
		rawTags = append(rawTags, tag)
	}
	sort.Strings(rawTags)

	result, _ := json.Marshal(rawTags)
	return string(result), nil
}

func (s *InboundService) SearchInbounds(query string) ([]*model.Inbound, error) {
	db := database.GetDB()
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).Preload("ClientStats").Where("remark like ?", "%"+query+"%").Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	return inbounds, nil
}

// validateXDriveStorage refuses at save the XDRIVE storage xray-core refuses when an inbound starts
// listening (stopping every inbound) or an outbound dials.
func validateXDriveStorage(streamSettings string) error {
	var stream struct {
		Network        string `json:"network"`
		XDriveSettings struct {
			Service      string          `json:"service"`
			RemoteFolder string          `json:"remoteFolder"`
			Secrets      []string        `json:"secrets"`
			Template     json.RawMessage `json:"template"`
		} `json:"xdriveSettings"`
	}
	if json.Unmarshal([]byte(streamSettings), &stream) != nil || stream.Network != "xdrive" {
		return nil
	}
	xd := stream.XDriveSettings
	hasFolder := strings.TrimSpace(xd.RemoteFolder) != ""
	switch xd.Service {
	case "local":
		if !hasFolder {
			return common.NewError(`XDRIVE needs a "remoteFolder": the local folder both ends share.`)
		}
	case "Google Drive":
		if !hasFolder {
			return common.NewError(`XDRIVE needs a "remoteFolder": the id of the shared Google Drive folder.`)
		}
		if len(xd.Secrets) != 3 || slices.ContainsFunc(xd.Secrets, func(s string) bool { return strings.TrimSpace(s) == "" }) {
			return common.NewError("Google Drive needs 3 secrets, in order: ClientID, ClientSecret, RefreshToken.")
		}
	case "template":
		if len(xd.Template) == 0 || string(xd.Template) == "null" {
			return common.NewError(`XDRIVE service "template" needs a "template" object describing the storage API.`)
		}
		return validateXDriveTemplate(xd.Template)
	default:
		return common.NewError(fmt.Sprintf("unsupported XDRIVE service %q: use local, Google Drive or template.", xd.Service))
	}
	return nil
}

// validateXDriveTemplate applies the checks of xray-core's newTemplateStorage
// (transport/internet/xdrive/template.go), which only run once the listener starts.
func validateXDriveTemplate(raw json.RawMessage) error {
	type op struct {
		URL        string `json:"url"`
		NamesRegex string `json:"namesRegex"`
	}
	var tmpl struct {
		Put    op `json:"put"`
		Get    op `json:"get"`
		Delete op `json:"delete"`
		List   op `json:"list"`
	}
	if err := json.Unmarshal(raw, &tmpl); err != nil {
		return common.NewError("XDRIVE template is not a valid storage template:", err)
	}
	if tmpl.Put.URL == "" || tmpl.Get.URL == "" || tmpl.List.URL == "" || tmpl.Delete.URL == "" {
		return common.NewError("XDRIVE template needs put, get, list and delete operations, each with a url.")
	}
	if tmpl.List.NamesRegex == "" {
		return common.NewError("XDRIVE template list needs a namesRegex.")
	}
	names, err := regexp.Compile(tmpl.List.NamesRegex)
	if err != nil {
		return common.NewError("XDRIVE template namesRegex does not compile:", err)
	}
	if names.NumSubexp() < 1 {
		return common.NewError("XDRIVE template namesRegex needs one capture group for the object name.")
	}
	return nil
}
