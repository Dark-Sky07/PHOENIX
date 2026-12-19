package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/cloudflared"
	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const cloudflareTunnelSecretPurpose = "cloudflare-named-tunnel-credentials-v1"

// CloudflareTunnelConnectorInput accepts the credentials only on create or
// explicit replacement. It is intentionally a string, not an object copied to
// a response model: the credentials contain the tunnel secret and are never
// returned after request handling.
type CloudflareTunnelConnectorInput struct {
	Name        string  `json:"name"`
	TunnelID    string  `json:"tunnelId"`
	Credentials *string `json:"credentials,omitempty"`
	Enabled     bool    `json:"enabled"`
}

type CloudflareTunnelRouteInput struct {
	ConnectorID int    `json:"connectorId"`
	InboundID   int    `json:"inboundId"`
	Hostname    string `json:"hostname"`
	Remark      string `json:"remark,omitempty"`
}

type CloudflareTunnelConnectorView struct {
	ID             int                         `json:"id"`
	Name           string                      `json:"name"`
	TunnelID       string                      `json:"tunnelId"`
	HasCredentials bool                        `json:"hasCredentials"`
	Enabled        bool                        `json:"enabled"`
	Status         string                      `json:"status"`
	PID            int                         `json:"pid"`
	LastError      string                      `json:"lastError,omitempty"`
	LastObservedAt int64                       `json:"lastObservedAt,omitempty"`
	Routes         []CloudflareTunnelRouteView `json:"routes"`
	CreatedAt      int64                       `json:"createdAt"`
	UpdatedAt      int64                       `json:"updatedAt"`
}

type CloudflareTunnelRouteView struct {
	ID               int    `json:"id"`
	ConnectorID      int    `json:"connectorId"`
	InboundID        int    `json:"inboundId"`
	Hostname         string `json:"hostname"`
	Remark           string `json:"remark"`
	Enabled          bool   `json:"enabled"`
	OriginPort       int    `json:"originPort"`
	LoopbackBound    bool   `json:"loopbackBound"`
	Ready            bool   `json:"ready"`
	ReadinessReason  string `json:"readinessReason,omitempty"`
	DNSCNAMEExpected string `json:"dnsCnameExpected"`
	CreatedAt        int64  `json:"createdAt"`
	UpdatedAt        int64  `json:"updatedAt"`
}

type CloudflareTunnelInboundView struct {
	InboundID                   int    `json:"inboundId"`
	InboundTag                  string `json:"inboundTag"`
	Remark                      string `json:"remark"`
	Protocol                    string `json:"protocol"`
	Port                        int    `json:"port"`
	Network                     string `json:"network"`
	Security                    string `json:"security"`
	Enabled                     bool   `json:"enabled"`
	Local                       bool   `json:"local"`
	Eligible                    bool   `json:"eligible"`
	Reason                      string `json:"reason,omitempty"`
	OriginCertificateConfigured bool   `json:"originCertificateConfigured"`
	Listen                      string `json:"listen"`
	LoopbackBound               bool   `json:"loopbackBound"`
	StrictTunnelRouteCount      int    `json:"strictTunnelRouteCount"`
}

type CloudflareTunnelInstallView struct {
	Supported      bool   `json:"supported"`
	Installed      bool   `json:"installed"`
	ManagedPath    string `json:"managedPath,omitempty"`
	ReleaseVersion string `json:"releaseVersion,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type CloudflareTunnelStatusView struct {
	Install          CloudflareTunnelInstallView     `json:"install"`
	Connectors       []CloudflareTunnelConnectorView `json:"connectors"`
	Inbounds         []CloudflareTunnelInboundView   `json:"inbounds"`
	EligibleInbounds int                             `json:"eligibleInbounds"`
	StrictRoutes     int                             `json:"strictRoutes"`
}

type CloudflareTunnelService struct{}

var panelCloudflareRuntime struct {
	sync.Mutex
	manager *cloudflared.Manager
	err     error
}

func panelCloudflaredBinaryPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("XUI_CLOUDFLARED_PATH")); custom != "" {
		if !filepath.IsAbs(custom) {
			return "", common.NewError("XUI_CLOUDFLARED_PATH must be an absolute executable path")
		}
		return custom, nil
	}
	return cloudflared.DefaultBinaryPath(config.GetBinFolderPath())
}

func panelCloudflareManager() (*cloudflared.Manager, error) {
	panelCloudflareRuntime.Lock()
	defer panelCloudflareRuntime.Unlock()
	if panelCloudflareRuntime.manager != nil || panelCloudflareRuntime.err != nil {
		return panelCloudflareRuntime.manager, panelCloudflareRuntime.err
	}
	binaryPath, err := panelCloudflaredBinaryPath()
	if err != nil {
		panelCloudflareRuntime.err = err
		return nil, err
	}
	manager, err := cloudflared.New(filepath.Join(config.GetDBFolderPath(), "cloudflare-tunnels"), binaryPath)
	if err != nil {
		panelCloudflareRuntime.err = err
		return nil, err
	}
	panelCloudflareRuntime.manager = manager
	return manager, nil
}

// ResetPanelCloudflareTunnelRuntimeStatus must run once after database
// initialization and before public subscriptions are served. A row saying
// "healthy" from an earlier panel process is not evidence that a connector is
// still running after restart, so strict subscriptions fail closed until this
// process observes a fresh Cloudflare registration.
func ResetPanelCloudflareTunnelRuntimeStatus() error {
	return database.GetDB().Model(&model.CloudflareTunnelConnector{}).Where("enabled = ?", true).Updates(map[string]any{
		"status": "stopped", "pid": 0, "last_error": "waiting for this panel process to supervise cloudflared", "last_observed_at": time.Now().UnixMilli(),
	}).Error
}

func StopPanelManagedCloudflareTunnels() {
	panelCloudflareRuntime.Lock()
	manager := panelCloudflareRuntime.manager
	// Tests and panel-only restarts can construct another Server in the same
	// process. Discard the closed supervisor so the next start creates fresh
	// owner-only state under the then-current panel data directory.
	panelCloudflareRuntime.manager = nil
	panelCloudflareRuntime.err = nil
	panelCloudflareRuntime.Unlock()
	if manager != nil {
		manager.Close()
	}
}

// ReconcilePanelManagedCloudflareTunnels is safe to invoke from the server's
// periodic task and after every configuration mutation. It decrypts secrets
// only into the local supervisor's desired state, never into API views.
func ReconcilePanelManagedCloudflareTunnels() error {
	manager, err := panelCloudflareManager()
	if err != nil {
		return err
	}
	var connectors []model.CloudflareTunnelConnector
	if err := database.GetDB().Order("id asc").Find(&connectors).Error; err != nil {
		return err
	}
	var routes []model.CloudflareTunnelRoute
	if err := database.GetDB().Where("enabled = ?", true).Order("connector_id asc, hostname asc").Find(&routes).Error; err != nil {
		return err
	}
	var inbounds []model.Inbound
	if err := database.GetDB().Find(&inbounds).Error; err != nil {
		return err
	}
	inboundByID := make(map[int]*model.Inbound, len(inbounds))
	for i := range inbounds {
		inboundByID[inbounds[i].Id] = &inbounds[i]
	}
	routesByConnector := make(map[int][]cloudflared.Route)
	problems := make(map[int]string)
	// A cloudflared edge registration alone cannot make a strict route usable
	// after a failed Xray restart. In that state the connector may still have a
	// healthy control-plane session even though its only local origin vanished.
	// Withhold the route and stop its child until the managed core is running
	// again; the next reconciliation restores it without publishing a fallback.
	xrayRunning := (&XrayService{}).IsXrayRunning()
	for _, route := range routes {
		if !xrayRunning {
			problems[route.ConnectorID] = "the local Xray core is not running; strict subscriptions are withheld"
			continue
		}
		inbound := inboundByID[route.InboundID]
		if inbound == nil {
			problems[route.ConnectorID] = "a strict tunnel route references a deleted inbound"
			continue
		}
		if !inboundLoopbackBound(inbound.Listen) {
			problems[route.ConnectorID] = "a strict tunnel origin is no longer bound to loopback; subscriptions are withheld"
			continue
		}
		if ok, reason := cloudflareTunnelInboundEligibility(*inbound); !ok {
			problems[route.ConnectorID] = reason
			continue
		}
		routesByConnector[route.ConnectorID] = append(routesByConnector[route.ConnectorID], cloudflared.Route{
			Hostname: route.Hostname, OriginHost: "127.0.0.1", OriginPort: inbound.Port,
		})
	}
	desired := make([]cloudflared.Desired, 0, len(connectors))
	for i := range connectors {
		connector := &connectors[i]
		if !connector.Enabled {
			continue
		}
		connectorRoutes := routesByConnector[connector.ID]
		if len(connectorRoutes) == 0 {
			if _, hasProblem := problems[connector.ID]; !hasProblem {
				problems[connector.ID] = "no enabled strict hostname route is assigned"
			}
			continue
		}
		credentials, decryptErr := decryptPanelSecret(cloudflareTunnelSecretPurpose, connector.CredentialsEncrypted)
		if decryptErr != nil {
			problems[connector.ID] = "unable to decrypt Cloudflare tunnel credentials; replace the credentials"
			continue
		}
		desired = append(desired, cloudflared.Desired{ID: connector.ID, TunnelID: connector.TunnelID, Credentials: credentials, Routes: connectorRoutes})
	}
	if err := manager.Reconcile(desired); err != nil {
		return err
	}
	statuses := make(map[int]cloudflared.Status)
	for _, status := range manager.Statuses() {
		statuses[status.ID] = status
	}
	now := time.Now().UnixMilli()
	for _, connector := range connectors {
		if !connector.Enabled {
			_ = database.GetDB().Model(&model.CloudflareTunnelConnector{}).Where("id = ?", connector.ID).Updates(map[string]any{
				"status": "stopped", "pid": 0, "last_error": "connector disabled", "last_observed_at": now,
			}).Error
			continue
		}
		if problem := problems[connector.ID]; problem != "" {
			_ = database.GetDB().Model(&model.CloudflareTunnelConnector{}).Where("id = ?", connector.ID).Updates(map[string]any{
				"status": "degraded", "pid": 0, "last_error": truncateCloudflareTunnelError(problem), "last_observed_at": now,
			}).Error
			continue
		}
		status, ok := statuses[connector.ID]
		if !ok {
			_ = database.GetDB().Model(&model.CloudflareTunnelConnector{}).Where("id = ?", connector.ID).Updates(map[string]any{
				"status": "starting", "pid": 0, "last_error": "starting cloudflared", "last_observed_at": now,
			}).Error
			continue
		}
		_ = database.GetDB().Model(&model.CloudflareTunnelConnector{}).Where("id = ?", connector.ID).Updates(map[string]any{
			"status": status.State, "pid": status.PID, "last_error": truncateCloudflareTunnelError(status.LastError), "last_observed_at": status.LastObservedAt,
		}).Error
	}
	return nil
}

func (CloudflareTunnelService) Status() (*CloudflareTunnelStatusView, error) {
	// Best effort reconciliation makes the first post-upgrade view useful, but
	// the persisted diagnostics are still returned if a filesystem/binary setup
	// failure prevents the supervisor from being created.
	reconcileErr := ReconcilePanelManagedCloudflareTunnels()
	install := cloudflareTunnelInstallStatus()
	var connectors []model.CloudflareTunnelConnector
	if err := database.GetDB().Order("name asc, id asc").Find(&connectors).Error; err != nil {
		return nil, err
	}
	var routes []model.CloudflareTunnelRoute
	if err := database.GetDB().Order("hostname asc, id asc").Find(&routes).Error; err != nil {
		return nil, err
	}
	inbounds, err := (&InboundService{}).GetAllInbounds()
	if err != nil {
		return nil, err
	}
	inboundByID := make(map[int]*model.Inbound, len(inbounds))
	view := &CloudflareTunnelStatusView{Install: install, Connectors: make([]CloudflareTunnelConnectorView, 0, len(connectors)), Inbounds: make([]CloudflareTunnelInboundView, 0, len(inbounds))}
	for _, inbound := range inbounds {
		inboundByID[inbound.Id] = inbound
	}
	routesByConnector := make(map[int][]model.CloudflareTunnelRoute)
	routeCountByInbound := make(map[int]int)
	for _, route := range routes {
		routesByConnector[route.ConnectorID] = append(routesByConnector[route.ConnectorID], route)
		// Pending routes are counted too: they intentionally keep subscription
		// output fail-closed until Xray restart and connector reconciliation
		// complete, so hiding them would mislead the operator.
		routeCountByInbound[route.InboundID]++
		view.StrictRoutes++
	}
	for _, inbound := range inbounds {
		row, err := cloudflareTunnelInboundView(*inbound, routeCountByInbound[inbound.Id])
		if err != nil {
			return nil, err
		}
		if row.Eligible {
			view.EligibleInbounds++
		}
		view.Inbounds = append(view.Inbounds, row)
	}
	for _, connector := range connectors {
		row := cloudflareTunnelConnectorView(connector)
		for _, route := range routesByConnector[connector.ID] {
			row.Routes = append(row.Routes, cloudflareTunnelRouteView(route, connector, inboundByID[route.InboundID]))
		}
		view.Connectors = append(view.Connectors, row)
	}
	if reconcileErr != nil && len(view.Connectors) > 0 {
		// Do not turn an operational status page into a 500 because a connector
		// executable is absent. Attach that actionable reason to each enabled
		// connector that has not already reported a more specific failure.
		for i := range view.Connectors {
			if view.Connectors[i].Enabled && view.Connectors[i].LastError == "" {
				view.Connectors[i].Status = "error"
				view.Connectors[i].LastError = truncateCloudflareTunnelError(reconcileErr.Error())
			}
		}
	}
	return view, nil
}

func (CloudflareTunnelService) CreateConnector(in CloudflareTunnelConnectorInput) (*CloudflareTunnelConnectorView, error) {
	row, err := normalizeCloudflareConnector(in, nil)
	if err != nil {
		return nil, err
	}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, err
	}
	_ = ReconcilePanelManagedCloudflareTunnels()
	view := cloudflareTunnelConnectorView(*row)
	return &view, nil
}

func (CloudflareTunnelService) UpdateConnector(id int, in CloudflareTunnelConnectorInput) (*CloudflareTunnelConnectorView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid Cloudflare tunnel connector id")
	}
	var current model.CloudflareTunnelConnector
	if err := database.GetDB().First(&current, id).Error; err != nil {
		return nil, err
	}
	row, err := normalizeCloudflareConnector(in, &current)
	if err != nil {
		return nil, err
	}
	row.ID, row.CreatedAt = current.ID, current.CreatedAt
	if row.Enabled {
		// Fail closed while a changed credential/tunnel identity is delivered to
		// a replacement cloudflared child; a stale healthy observation must not
		// publish the old connector's routes during that hand-off.
		row.Status, row.PID, row.LastError, row.LastObservedAt = "starting", 0, "applying Cloudflare connector changes", time.Now().UnixMilli()
	} else {
		row.Status, row.PID, row.LastError, row.LastObservedAt = "stopped", 0, "connector disabled", time.Now().UnixMilli()
	}
	if err := database.GetDB().Save(row).Error; err != nil {
		return nil, err
	}
	_ = ReconcilePanelManagedCloudflareTunnels()
	view := cloudflareTunnelConnectorView(*row)
	return &view, nil
}

func (CloudflareTunnelService) DeleteConnector(id int) error {
	if id <= 0 {
		return common.NewError("invalid Cloudflare tunnel connector id")
	}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var connector model.CloudflareTunnelConnector
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&connector, id).Error; err != nil {
			return err
		}
		var routeCount int64
		if err := tx.Model(&model.CloudflareTunnelRoute{}).Where("connector_id = ?", id).Count(&routeCount).Error; err != nil {
			return err
		}
		if routeCount > 0 {
			return common.NewError("remove this connector's strict hostname routes before deleting it")
		}
		return tx.Delete(&connector).Error
	}); err != nil {
		return err
	}
	return ReconcilePanelManagedCloudflareTunnels()
}

func (CloudflareTunnelService) CreateRoute(in CloudflareTunnelRouteInput) (*CloudflareTunnelRouteView, error) {
	if in.ConnectorID <= 0 || in.InboundID <= 0 {
		return nil, common.NewError("select a connector and local inbound")
	}
	hostname, err := normalizeEdgeAccessHostname(in.Hostname)
	if err != nil {
		return nil, err
	}
	remark, err := normalizeCloudflareTunnelRemark(in.Remark)
	if err != nil {
		return nil, err
	}
	var created model.CloudflareTunnelRoute
	var connector model.CloudflareTunnelConnector
	var inbound model.Inbound
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&connector, in.ConnectorID).Error; err != nil {
			return err
		}
		if !connector.Enabled {
			return common.NewError("enable the Cloudflare connector before assigning a strict hostname route")
		}
		if connector.CredentialsEncrypted == "" {
			return common.NewError("supply named-tunnel credentials before assigning a hostname route")
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, in.InboundID).Error; err != nil {
			return err
		}
		if eligible, reason := cloudflareTunnelInboundEligibility(inbound); !eligible {
			return common.NewError(reason)
		}
		var sameHost int64
		if err := tx.Model(&model.CloudflareTunnelRoute{}).Where("hostname = ?", hostname).Count(&sameHost).Error; err != nil {
			return err
		}
		if sameHost > 0 {
			return common.NewError("this Cloudflare hostname is already assigned to a strict tunnel route")
		}
		previousListen := inbound.Listen
		var previousRoute model.CloudflareTunnelRoute
		err := tx.Where("inbound_id = ?", inbound.Id).Order("id asc").First(&previousRoute).Error
		if err == nil {
			previousListen = previousRoute.PreviousListen
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// Do not publish the route yet. The controller first restarts Xray with
		// the new loopback listener, then activates this row and reconciles the
		// connector. Pending rows still make subscriptions fail closed, so a
		// restart failure cannot leak a direct fallback.
		created = model.CloudflareTunnelRoute{ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: hostname, Remark: remark, PreviousListen: previousListen, Enabled: false}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		// A strict route deliberately has no public listener. Binding Xray to
		// loopback makes Cloudflare Tunnel the only path to this inbound, rather
		// than merely hiding its address in one subscription format.
		if inbound.Listen != "127.0.0.1" {
			if err := tx.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("listen", "127.0.0.1").Error; err != nil {
				return err
			}
			inbound.Listen = "127.0.0.1"
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	returnValue := cloudflareTunnelRouteView(created, connector, &inbound)
	return &returnValue, nil
}

// RollbackCreateRoute reverses an unactivated route when Xray could not
// restart with its loopback binding. It only accepts a pending row: an active
// route might already have a live Cloudflare ingress and must never be removed
// behind the operator's back.
func (CloudflareTunnelService) RollbackCreateRoute(id int) error {
	if id <= 0 {
		return common.NewError("invalid strict tunnel route id")
	}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var route model.CloudflareTunnelRoute
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&route, id).Error; err != nil {
			return err
		}
		if route.Enabled {
			return common.NewError("cannot roll back an active strict tunnel route")
		}
		var remaining int64
		if err := tx.Model(&model.CloudflareTunnelRoute{}).Where("inbound_id = ? AND id <> ?", route.InboundID, route.ID).Count(&remaining).Error; err != nil {
			return err
		}
		if remaining == 0 {
			if err := tx.Model(&model.Inbound{}).Where("id = ?", route.InboundID).Update("listen", route.PreviousListen).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&route).Error
	}); err != nil {
		return err
	}
	return ReconcilePanelManagedCloudflareTunnels()
}

// ActivateRoute is called only after the controller successfully restarts
// Xray with the strict loopback binding. Marking the connector as starting
// first keeps subscriptions fail-closed while cloudflared receives the new
// ingress configuration.
func (CloudflareTunnelService) ActivateRoute(id int) (*CloudflareTunnelRouteView, error) {
	if id <= 0 {
		return nil, common.NewError("invalid strict tunnel route id")
	}
	var route model.CloudflareTunnelRoute
	var connector model.CloudflareTunnelConnector
	var inbound model.Inbound
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&route, id).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&connector, route.ConnectorID).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, route.InboundID).Error; err != nil {
			return err
		}
		if !inboundLoopbackBound(inbound.Listen) {
			return common.NewError("strict route origin is not bound to loopback")
		}
		if eligible, reason := cloudflareTunnelInboundEligibility(inbound); !eligible {
			return common.NewError(reason)
		}
		if err := tx.Model(&model.CloudflareTunnelRoute{}).Where("id = ?", route.ID).Update("enabled", true).Error; err != nil {
			return err
		}
		route.Enabled = true
		if err := tx.Model(&model.CloudflareTunnelConnector{}).Where("id = ?", connector.ID).Updates(map[string]any{
			"status": "starting", "pid": 0, "last_error": "applying strict Cloudflare Tunnel ingress", "last_observed_at": time.Now().UnixMilli(),
		}).Error; err != nil {
			return err
		}
		connector.Status, connector.PID, connector.LastError = "starting", 0, "applying strict Cloudflare Tunnel ingress"
		return nil
	}); err != nil {
		return nil, err
	}
	if err := ReconcilePanelManagedCloudflareTunnels(); err != nil {
		return nil, err
	}
	view := cloudflareTunnelRouteView(route, connector, &inbound)
	return &view, nil
}

func (CloudflareTunnelService) PrepareDeleteRoute(id int) (*model.Inbound, error) {
	if id <= 0 {
		return nil, common.NewError("invalid strict tunnel route id")
	}
	var restoredInbound *model.Inbound
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var route model.CloudflareTunnelRoute
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&route, id).Error; err != nil {
			return err
		}
		var inbound model.Inbound
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, route.InboundID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var remaining []model.CloudflareTunnelRoute
		if err := tx.Where("inbound_id = ? AND id <> ?", route.InboundID, route.ID).Order("id asc").Find(&remaining).Error; err != nil {
			return err
		}
		if len(remaining) == 0 && inbound.Id != 0 {
			if err := tx.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("listen", route.PreviousListen).Error; err != nil {
				return err
			}
			inbound.Listen = route.PreviousListen
			copy := inbound
			restoredInbound = &copy
		}
		// The route becomes a pending removal. Subscription emitters observe all
		// route rows, so it remains fail-closed until the Xray listener change is
		// confirmed and this row is removed by CompleteDeleteRoute.
		return tx.Model(&model.CloudflareTunnelRoute{}).Where("id = ?", route.ID).Update("enabled", false).Error
	})
	return restoredInbound, err
}

func (CloudflareTunnelService) CompleteDeleteRoute(id int) error {
	if id <= 0 {
		return common.NewError("invalid strict tunnel route id")
	}
	if err := database.GetDB().Delete(&model.CloudflareTunnelRoute{}, id).Error; err != nil {
		return err
	}
	return ReconcilePanelManagedCloudflareTunnels()
}

func (CloudflareTunnelService) RollbackDeleteRoute(id int) error {
	if id <= 0 {
		return common.NewError("invalid strict tunnel route id")
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var route model.CloudflareTunnelRoute
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&route, id).Error; err != nil {
			return err
		}
		var inbound model.Inbound
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&inbound, route.InboundID).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("listen", "127.0.0.1").Error; err != nil {
			return err
		}
		if err := tx.Model(&model.CloudflareTunnelRoute{}).Where("id = ?", route.ID).Update("enabled", true).Error; err != nil {
			return err
		}
		return tx.Model(&model.CloudflareTunnelConnector{}).Where("id = ?", route.ConnectorID).Updates(map[string]any{
			"status": "starting", "pid": 0, "last_error": "restoring strict Cloudflare Tunnel route after failed Xray restart", "last_observed_at": time.Now().UnixMilli(),
		}).Error
	})
}

func (CloudflareTunnelService) Install(ctx context.Context) (*CloudflareTunnelInstallView, error) {
	if strings.TrimSpace(os.Getenv("XUI_CLOUDFLARED_PATH")) != "" {
		return nil, common.NewError("XUI_CLOUDFLARED_PATH is set; manage that explicit cloudflared executable outside the panel")
	}
	installContext, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	result, err := cloudflared.Install(installContext, config.GetBinFolderPath())
	if err != nil {
		return nil, err
	}
	manager, err := panelCloudflareManager()
	if err != nil {
		return nil, err
	}
	manager.SetBinaryPath(result.Path)
	// os.Rename replaced the executable atomically, but an already-running
	// child still executes its old inode. Restart only the locally supervised
	// connectors so the next reconciliation proves the reviewed pinned binary.
	manager.RestartAll()
	if err := ReconcilePanelManagedCloudflareTunnels(); err != nil {
		return nil, err
	}
	view := cloudflareTunnelInstallStatus()
	return &view, nil
}

func cloudflareTunnelInstallStatus() CloudflareTunnelInstallView {
	path, err := panelCloudflaredBinaryPath()
	if err != nil {
		return CloudflareTunnelInstallView{Reason: err.Error()}
	}
	custom := strings.TrimSpace(os.Getenv("XUI_CLOUDFLARED_PATH")) != ""
	view := CloudflareTunnelInstallView{Supported: true, ManagedPath: path}
	if !custom {
		view.ReleaseVersion = cloudflared.PinnedRelease
	}
	info, statErr := os.Stat(path)
	if statErr == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		view.Installed = true
		if custom {
			view.Reason = "using externally managed cloudflared from XUI_CLOUDFLARED_PATH"
		}
		return view
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		view.Reason = statErr.Error()
	} else if custom {
		view.Reason = "XUI_CLOUDFLARED_PATH does not point to an executable cloudflared file"
	} else {
		view.Reason = "cloudflared is not installed"
	}
	return view
}

func normalizeCloudflareConnector(in CloudflareTunnelConnectorInput, current *model.CloudflareTunnelConnector) (*model.CloudflareTunnelConnector, error) {
	name := strings.TrimSpace(in.Name)
	if len(name) < 1 || len(name) > 64 {
		return nil, common.NewError("Cloudflare connector name must be 1-64 characters")
	}
	for _, r := range name {
		if !(r == '-' || r == '_' || r == ' ' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return nil, common.NewError("Cloudflare connector name contains unsupported characters")
		}
	}
	tunnelID := strings.ToLower(strings.TrimSpace(in.TunnelID))
	row := &model.CloudflareTunnelConnector{Name: name, TunnelID: tunnelID, Enabled: in.Enabled, Status: "stopped"}
	if current != nil {
		row.CredentialsEncrypted = current.CredentialsEncrypted
	}
	if in.Credentials != nil {
		credentials, err := canonicalCloudflareCredentials(*in.Credentials)
		if err != nil {
			return nil, err
		}
		if err := cloudflared.ValidateNamedTunnelCredentials(tunnelID, credentials); err != nil {
			return nil, common.NewError(err.Error())
		}
		ciphertext, err := encryptPanelSecret(cloudflareTunnelSecretPurpose, credentials)
		if err != nil {
			return nil, err
		}
		row.CredentialsEncrypted = ciphertext
	}
	if row.CredentialsEncrypted == "" {
		return nil, common.NewError("Cloudflare named-tunnel credentials are required")
	}
	if current != nil && !strings.EqualFold(current.TunnelID, tunnelID) && in.Credentials == nil {
		return nil, common.NewError("replace named-tunnel credentials when changing the Cloudflare tunnel ID")
	}
	return row, nil
}

func canonicalCloudflareCredentials(raw string) (string, error) {
	if len(raw) == 0 || len(raw) > 16*1024 || !json.Valid([]byte(raw)) {
		return "", common.NewError("Cloudflare named-tunnel credentials must be valid JSON up to 16384 bytes")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &object); err != nil || object == nil {
		return "", common.NewError("Cloudflare named-tunnel credentials must be a JSON object")
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	return string(canonical), nil
}

func cloudflareTunnelInboundView(inbound model.Inbound, routeCount int) (CloudflareTunnelInboundView, error) {
	stream, err := edgeAccessStream(inbound.StreamSettings)
	if err != nil {
		return CloudflareTunnelInboundView{}, fmt.Errorf("inbound %d stream settings: %w", inbound.Id, err)
	}
	network, _ := stream["network"].(string)
	security, _ := stream["security"].(string)
	eligible, reason := cloudflareTunnelInboundEligibility(inbound)
	return CloudflareTunnelInboundView{
		InboundID: inbound.Id, InboundTag: inbound.Tag, Remark: inbound.Remark, Protocol: string(inbound.Protocol), Port: inbound.Port,
		Network: network, Security: security, Enabled: inbound.Enable, Local: inbound.NodeID == nil, Eligible: eligible, Reason: reason,
		OriginCertificateConfigured: edgeAccessHasOriginCertificate(stream), Listen: inbound.Listen, LoopbackBound: inboundLoopbackBound(inbound.Listen), StrictTunnelRouteCount: routeCount,
	}, nil
}

func cloudflareTunnelInboundEligibility(inbound model.Inbound) (bool, string) {
	if !inbound.Enable {
		return false, "Inbound is disabled"
	}
	if inbound.NodeID != nil {
		return false, "Inbound is hosted on a remote node; a panel-managed connector can only reach a local inbound"
	}
	stream, err := edgeAccessStream(inbound.StreamSettings)
	if err != nil {
		return false, "Inbound stream settings are invalid"
	}
	network, _ := stream["network"].(string)
	security, _ := stream["security"].(string)
	switch inbound.Protocol {
	case model.VLESS, model.VMESS, model.Trojan:
	default:
		return false, "Only VLESS, VMess, and Trojan WebSocket or gRPC inbounds are supported by Cloudflare Tunnel"
	}
	if network != "ws" && network != "grpc" {
		return false, "Cloudflare Tunnel supports this workflow only for WebSocket or gRPC; raw TCP, UDP, Reality, and other transports are not converted"
	}
	if security != "tls" {
		return false, "Cloudflare Tunnel requires a TLS-enabled Xray origin"
	}
	if inbound.Port < 1 || inbound.Port > 65535 {
		return false, "Inbound must have a valid local TCP port"
	}
	if !edgeAccessHasOriginCertificate(stream) {
		return false, "Configure an origin TLS certificate on this inbound before assigning a Cloudflare Tunnel hostname"
	}
	return true, ""
}

func inboundLoopbackBound(listen string) bool {
	// cloudflared ingress is deliberately generated with
	// https://127.0.0.1:<port>. Do not accept another loopback family here:
	// accepting ::1 would make the status appear safe while the managed
	// connector could not reach an IPv4-only Xray listener.
	return strings.TrimSpace(listen) == "127.0.0.1"
}

// ensureStrictTunnelInboundInvariant prevents an ordinary inbound edit from
// reopening a public origin with configured or pending strict routes. It also
// rejects a transport/security conversion that would silently strand a route;
// operators must remove the strict route explicitly before making that change.
func ensureStrictTunnelInboundInvariant(inbound *model.Inbound) error {
	if inbound == nil || inbound.Id <= 0 {
		return nil
	}
	var count int64
	if err := database.GetDB().Model(&model.CloudflareTunnelRoute{}).Where("inbound_id = ?", inbound.Id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if !inboundLoopbackBound(inbound.Listen) {
		return common.NewError("this inbound has an active strict Cloudflare Tunnel route and must remain bound to loopback; remove the route first")
	}
	if eligible, reason := cloudflareTunnelInboundEligibility(*inbound); !eligible {
		return common.NewError("this inbound has an active strict Cloudflare Tunnel route: " + reason + "; remove the route first")
	}
	return nil
}

func normalizeCloudflareTunnelRemark(raw string) (string, error) {
	remark := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw))
	if remark == "" {
		return "Cloudflare Tunnel", nil
	}
	if len(remark) > 96 {
		return "", common.NewError("strict tunnel route remark must be 96 characters or fewer")
	}
	return remark, nil
}

func cloudflareTunnelConnectorView(row model.CloudflareTunnelConnector) CloudflareTunnelConnectorView {
	return CloudflareTunnelConnectorView{
		ID: row.ID, Name: row.Name, TunnelID: row.TunnelID, HasCredentials: row.CredentialsEncrypted != "", Enabled: row.Enabled,
		Status: row.Status, PID: row.PID, LastError: row.LastError, LastObservedAt: row.LastObservedAt, Routes: []CloudflareTunnelRouteView{}, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func cloudflareTunnelRouteView(route model.CloudflareTunnelRoute, connector model.CloudflareTunnelConnector, inbound *model.Inbound) CloudflareTunnelRouteView {
	view := CloudflareTunnelRouteView{
		ID: route.ID, ConnectorID: route.ConnectorID, InboundID: route.InboundID, Hostname: route.Hostname, Remark: route.Remark, Enabled: route.Enabled,
		DNSCNAMEExpected: connector.TunnelID + ".cfargotunnel.com", CreatedAt: route.CreatedAt, UpdatedAt: route.UpdatedAt,
	}
	if inbound == nil {
		view.ReadinessReason = "The linked local inbound no longer exists"
		return view
	}
	view.OriginPort = inbound.Port
	view.LoopbackBound = inboundLoopbackBound(inbound.Listen)
	if !route.Enabled {
		view.ReadinessReason = "Route is pending Xray loopback restart and connector activation"
		return view
	}
	if !connector.Enabled {
		view.ReadinessReason = "Connector is disabled"
		return view
	}
	if !view.LoopbackBound {
		view.ReadinessReason = "Origin is not bound to loopback; strict subscriptions are withheld"
		return view
	}
	if eligible, reason := cloudflareTunnelInboundEligibility(*inbound); !eligible {
		view.ReadinessReason = reason
		return view
	}
	if connector.Status != "healthy" {
		view.ReadinessReason = connector.LastError
		if view.ReadinessReason == "" {
			view.ReadinessReason = "cloudflared has not yet registered a healthy Cloudflare edge connection"
		}
		return view
	}
	view.Ready = true
	return view
}

func truncateCloudflareTunnelError(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 512 {
		return value
	}
	return value[:512]
}
