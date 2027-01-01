package controller

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/service/integration"
	"github.com/Dark-Sky07/phoenix/internal/web/service/outbound"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"github.com/gin-gonic/gin"
)

// cloudflareTunnelLifecycleMu serializes the database -> Xray restart ->
// cloudflared activation transition. Individual database transactions cannot
// cover a process restart, so allowing two route mutations to interleave could
// otherwise restore the wrong listener after their independent rollbacks.
var cloudflareTunnelLifecycleMu sync.Mutex

// XraySettingController handles Xray configuration and settings operations.
type XraySettingController struct {
	XraySettingService          service.XraySettingService
	SettingService              service.SettingService
	InboundService              service.InboundService
	OutboundService             outbound.OutboundService
	XrayService                 service.XrayService
	WarpService                 integration.WarpService
	NordService                 integration.NordService
	OutboundSubscriptionService service.OutboundSubscriptionService
	OutboundWatchdogService     service.OutboundWatchdogService
	CleanEgressService          service.CleanEgressService
	DirectAccessService         service.DirectAccessService
	EdgeAccessService           service.EdgeAccessService
	CloudflareTunnelService     service.CloudflareTunnelService
	RuleSetCatalogService       service.RuleSetCatalogService
}

// NewXraySettingController creates a new XraySettingController and initializes its routes.
func NewXraySettingController(g *gin.RouterGroup) *XraySettingController {
	a := &XraySettingController{}
	a.initRouter(g)
	return a
}

// initRouter sets up the routes for Xray settings management.
func (a *XraySettingController) initRouter(g *gin.RouterGroup) {
	g = g.Group("/xray")
	g.GET("/getDefaultJsonConfig", a.getDefaultXrayConfig)
	g.GET("/getOutboundsTraffic", a.getOutboundsTraffic)
	g.GET("/getXrayResult", a.getXrayResult)

	g.POST("/", a.getXraySetting)
	g.POST("/warp/:action", a.warp)
	g.POST("/nord/:action", a.nord)
	g.POST("/update", a.updateSetting)
	g.POST("/resetOutboundsTraffic", a.resetOutboundsTraffic)
	g.POST("/testOutbound", a.testOutbound)
	g.POST("/testOutbounds", a.testOutbounds)
	g.POST("/balancerStatus", a.balancerStatus)
	g.POST("/balancerOverride", a.balancerOverride)
	g.POST("/routeTest", a.routeTest)

	// Smart Direct discovers existing inbound -> WireGuard mappings and records
	// bounded health evidence. Its optional same-location fallback workflow is
	// separately recent-auth protected and reversible; it never edits WireGuard
	// settings or external tunnels.
	g.GET("/direct-access/status", a.getDirectAccessStatus)
	g.POST("/direct-access/check", a.checkDirectAccess)
	g.GET("/direct-access/failover-suggestions", a.listDirectAccessFailoverSuggestions)
	g.GET("/direct-access/failover-groups", a.listDirectAccessFailoverGroups)
	g.POST("/direct-access/failover-groups", a.createDirectAccessFailoverGroup)
	g.POST("/direct-access/failover-groups/:id/activate", a.activateDirectAccessFailoverGroup)
	g.POST("/direct-access/failover-groups/:id/deactivate", a.deactivateDirectAccessFailoverGroup)
	g.POST("/direct-access/failover-groups/:id/return-primary", a.returnDirectAccessFailoverGroupToPrimary)
	g.POST("/direct-access/failover-groups/:id/notifications", a.updateDirectAccessFailoverNotifications)
	g.POST("/direct-access/failover-groups/:id/dry-run", a.dryRunDirectAccessFailoverGroup)
	g.GET("/direct-access/failover-groups/:id/events", a.listDirectAccessFailoverEvents)
	g.DELETE("/direct-access/failover-groups/:id", a.deleteDirectAccessFailoverGroup)
	g.POST("/direct-access/failover-groups/:id/del", a.deleteDirectAccessFailoverGroup)

	// Legacy Edge Access inspection/removal routes are retained only so an
	// operator can identify and clean up old metadata. New staging is retired:
	// strict access must use the panel-managed named-tunnel routes below.
	g.GET("/edge-access/status", a.getEdgeAccessStatus)
	g.POST("/edge-access/profiles", a.stageEdgeAccessProfile)
	g.DELETE("/edge-access/inbounds/:inboundId/profiles/:profileId", a.deleteEdgeAccessProfile)
	g.POST("/edge-access/inbounds/:inboundId/profiles/:profileId/del", a.deleteEdgeAccessProfile)

	// Panel-managed Cloudflare named tunnels are the strict alternative to the
	// legacy Edge subscription staging flow. They run cloudflared locally,
	// force the selected Xray origin onto loopback, and emit no direct profile.
	g.GET("/tunnel-access/status", a.getCloudflareTunnelStatus)
	g.POST("/tunnel-access/install", a.installCloudflareTunnelConnector)
	g.POST("/tunnel-access/connectors", a.createCloudflareTunnelConnector)
	g.POST("/tunnel-access/connectors/:id", a.updateCloudflareTunnelConnector)
	g.POST("/tunnel-access/connectors/:id/del", a.deleteCloudflareTunnelConnector)
	g.POST("/tunnel-access/routes", a.createCloudflareTunnelRoute)
	g.POST("/tunnel-access/routes/:id/del", a.deleteCloudflareTunnelRoute)

	// Managed remote routing lists. The cache is data-only and can be reviewed
	// before an administrator adds its entries to an Xray routing rule.
	g.GET("/rule-sets", a.listRuleSets)
	g.GET("/rule-sets/:id", a.getRuleSet)
	g.POST("/rule-sets", a.createRuleSet)
	g.POST("/rule-sets/:id", a.updateRuleSet)
	g.POST("/rule-sets/:id/refresh", a.refreshRuleSet)
	g.DELETE("/rule-sets/:id", a.deleteRuleSet)
	g.POST("/rule-sets/:id/del", a.deleteRuleSet)

	// Outbound subscription (remote outbound lists)
	g.GET("/outbound-subs", a.listOutboundSubs)
	g.POST("/outbound-subs", a.createOutboundSub)
	g.POST("/outbound-subs/:id/refresh", a.refreshOutboundSub)
	g.POST("/outbound-subs/:id/move", a.moveOutboundSub)
	g.POST("/outbound-subs/:id", a.updateOutboundSub)
	g.DELETE("/outbound-subs/:id", a.deleteOutboundSub)
	g.POST("/outbound-subs/:id/del", a.deleteOutboundSub) // axios-friendly alias
	g.POST("/outbound-subs/parse", a.parseOutboundSubURL) // preview without saving
	g.GET("/watchdog/status", a.getWatchdogStatus)
	g.POST("/watchdog/check", a.runWatchdogCheck)
	g.GET("/clean-egress", a.getCleanEgressStatus)
	g.POST("/clean-egress", a.saveCleanEgressConfig)
	g.POST("/clean-egress/probe", a.runCleanEgressProbe)
}

// getXraySetting retrieves the Xray configuration template, inbound tags, and outbound test URL.
func (a *XraySettingController) getXraySetting(c *gin.Context) {
	xraySetting, err := a.SettingService.GetXrayConfigTemplate()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	// Older versions of this handler embedded the raw DB value as
	// `xraySetting` in the response without checking if the value
	// already had that wrapper shape. When the frontend saved it
	// back through the textarea verbatim, the wrapper got persisted
	// and every subsequent save nested another layer, which is what
	// eventually produced the blank Xray Settings page in #4059.
	// Strip any such wrapper here, and heal the DB if we found one so
	// the next read is O(1) instead of climbing the same pile again.
	if unwrapped := service.UnwrapXrayTemplateConfig(xraySetting); unwrapped != xraySetting {
		if saveErr := a.XraySettingService.SaveXraySetting(unwrapped); saveErr == nil {
			xraySetting = unwrapped
		} else {
			// Don't fail the read — just serve the unwrapped value
			// and leave the DB healing for a later save.
			xraySetting = unwrapped
		}
	}
	inboundTags, err := a.InboundService.GetInboundTags()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	clientReverseTags, err := a.InboundService.GetClientReverseTags()
	if err != nil {
		clientReverseTags = "[]"
	}
	outboundTestUrl, _ := a.SettingService.GetXrayOutboundTestUrl()
	if outboundTestUrl == "" {
		outboundTestUrl = "https://www.google.com/generate_204"
	}
	xrayResponse := map[string]any{
		"xraySetting":       json.RawMessage(xraySetting),
		"inboundTags":       json.RawMessage(inboundTags),
		"clientReverseTags": json.RawMessage(clientReverseTags),
		"outboundTestUrl":   outboundTestUrl,
	}

	// Surface subscription outbounds (and their tags) so the frontend can:
	// - show them as read-only items in the Outbounds tab
	// - let users pick them in balancers and routing rules
	// These are not part of the editable template; they are injected at runtime.
	if subObs, err := a.OutboundSubscriptionService.AllActiveOutbounds(); err == nil && len(subObs) > 0 {
		xrayResponse["subscriptionOutbounds"] = subObs
	}
	if subTags, err := a.OutboundSubscriptionService.AllActiveOutboundTags(); err == nil && len(subTags) > 0 {
		xrayResponse["subscriptionOutboundTags"] = subTags
	}
	result, err := json.Marshal(xrayResponse)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	jsonObj(c, string(result), nil)
}

// updateSetting updates the Xray configuration settings and applies them to
// the running core right away — through the gRPC API when only inbounds,
// outbounds or routing rules changed, with a process restart otherwise.
func (a *XraySettingController) updateSetting(c *gin.Context) {
	xraySetting := c.PostForm("xraySetting")
	if err := a.XraySettingService.SaveXraySetting(xraySetting); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	outboundTestUrl := c.PostForm("outboundTestUrl")
	if outboundTestUrl == "" {
		outboundTestUrl = "https://www.google.com/generate_204"
	}
	if err := a.SettingService.SetXrayOutboundTestUrl(outboundTestUrl); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	// Only reconcile a running core; a manually stopped xray stays stopped.
	if a.XrayService.IsXrayRunning() {
		if err := a.XrayService.RestartXray(false); err != nil {
			jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
			return
		}
	}
	jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), nil)
}

// getDefaultXrayConfig retrieves the default Xray configuration.
func (a *XraySettingController) getDefaultXrayConfig(c *gin.Context) {
	defaultJsonConfig, err := a.SettingService.GetDefaultXrayConfig()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	jsonObj(c, defaultJsonConfig, nil)
}

// getXrayResult retrieves the current Xray service result.
func (a *XraySettingController) getXrayResult(c *gin.Context) {
	jsonObj(c, a.XrayService.GetXrayResult(), nil)
}

// warp handles Warp-related operations based on the action parameter.
func (a *XraySettingController) warp(c *gin.Context) {
	action := c.Param("action")
	var resp string
	var err error
	switch action {
	case "data":
		resp, err = a.WarpService.GetWarpData()
	case "del":
		err = a.WarpService.DelWarpData()
	case "config":
		resp, err = a.WarpService.GetWarpConfig()
	case "reg":
		skey := c.PostForm("privateKey")
		pkey := c.PostForm("publicKey")
		resp, err = a.WarpService.RegWarp(skey, pkey)
	case "regMasque":
		resp, err = a.WarpService.RegWarpMasque()
	case "changeIp":
		resp, err = a.WarpService.ChangeWarpIP()
		if err == nil {
			a.XrayService.SetToNeedRestart()
			// Restart the auto-update clock so a scheduled rotation
			// doesn't fire right after this manual one.
			_ = a.SettingService.SetWarpLastUpdate(time.Now().Unix())
		}
	case "license":
		license := c.PostForm("license")
		resp, err = a.WarpService.SetWarpLicense(license)
	case "interval":
		interval, convErr := strconv.Atoi(c.PostForm("interval"))
		if convErr != nil || interval < 0 {
			err = common.NewError("invalid warp update interval")
		} else if err = a.SettingService.SetWarpUpdateInterval(interval); err == nil && interval > 0 {
			// Count the interval from now rather than from epoch 0,
			// otherwise the job would rotate on its next tick.
			_ = a.SettingService.SetWarpLastUpdate(time.Now().Unix())
		}
	}

	jsonObj(c, resp, err)
}

// nord handles NordVPN-related operations based on the action parameter.
func (a *XraySettingController) nord(c *gin.Context) {
	action := c.Param("action")
	var resp string
	var err error
	switch action {
	case "countries":
		resp, err = a.NordService.GetCountries()
	case "servers":
		countryId := c.PostForm("countryId")
		resp, err = a.NordService.GetServers(countryId)
	case "reg":
		token := c.PostForm("token")
		resp, err = a.NordService.GetCredentials(token)
	case "setKey":
		key := c.PostForm("key")
		resp, err = a.NordService.SetKey(key)
	case "data":
		resp, err = a.NordService.GetNordData()
	case "del":
		err = a.NordService.DelNordData()
	}

	jsonObj(c, resp, err)
}

// getOutboundsTraffic retrieves the traffic statistics for outbounds.
func (a *XraySettingController) getOutboundsTraffic(c *gin.Context) {
	outboundsTraffic, err := a.OutboundService.GetOutboundsTraffic()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getOutboundTrafficError"), err)
		return
	}
	jsonObj(c, outboundsTraffic, nil)
}

// resetOutboundsTraffic resets the traffic statistics for the specified outbound tag.
func (a *XraySettingController) resetOutboundsTraffic(c *gin.Context) {
	tag := c.PostForm("tag")
	err := a.OutboundService.ResetOutboundTraffic(tag)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.resetOutboundTrafficError"), err)
		return
	}
	jsonObj(c, "", nil)
}

// testOutbound tests an outbound configuration and returns the delay/response time.
// Optional form "allOutbounds": JSON array of all outbounds; used to resolve sockopt.dialerProxy dependencies.
// Optional form "mode": "tcp" for a fast dial-only probe (parallel-safe),
// anything else (default) for a full HTTP probe through a temp xray instance.
func (a *XraySettingController) testOutbound(c *gin.Context) {
	outboundJSON := c.PostForm("outbound")
	allOutboundsJSON := c.PostForm("allOutbounds")
	mode := c.PostForm("mode")

	if outboundJSON == "" {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), common.NewError("outbound parameter is required"))
		return
	}

	// Load the test URL from server settings to prevent SSRF via user-controlled URLs
	testURL, _ := a.SettingService.GetXrayOutboundTestUrl()
	testURL, err := service.SanitizePublicHTTPURL(testURL, false)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}

	result, err := a.OutboundService.TestOutbound(outboundJSON, testURL, allOutboundsJSON, mode)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}

	jsonObj(c, result, nil)
}

// testOutbounds tests a batch of outbound configurations through one shared
// temp xray instance and returns an array of results in input order.
// Form "outbounds": JSON array of outbound configs (required).
// Optional form "allOutbounds": JSON array of all outbounds; used to resolve sockopt.dialerProxy dependencies.
// Optional form "mode": "tcp" for fast dial-only probes, anything else
// (default) for real HTTP requests routed through each outbound.
func (a *XraySettingController) testOutbounds(c *gin.Context) {
	outboundsJSON := c.PostForm("outbounds")
	allOutboundsJSON := c.PostForm("allOutbounds")
	mode := c.PostForm("mode")

	if outboundsJSON == "" {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), common.NewError("outbounds parameter is required"))
		return
	}

	// Load the test URL from server settings to prevent SSRF via user-controlled URLs
	testURL, _ := a.SettingService.GetXrayOutboundTestUrl()
	testURL, err := service.SanitizePublicHTTPURL(testURL, false)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}

	results, err := a.OutboundService.TestOutbounds(outboundsJSON, testURL, allOutboundsJSON, mode)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}

	jsonObj(c, results, nil)
}

// getDirectAccessStatus returns the non-sensitive, read-only map of local
// inbounds whose default route uses WireGuard. It deliberately leaves routing,
// outbounds and all external processes untouched.
func (a *XraySettingController) getDirectAccessStatus(c *gin.Context) {
	status, err := a.DirectAccessService.Status()
	jsonObj(c, status, err)
}

// getEdgeAccessStatus provides a transparent compatibility report. It does
// not probe Cloudflare, mutate DNS, or expose any credential.
func (a *XraySettingController) getEdgeAccessStatus(c *gin.Context) {
	status, err := a.EdgeAccessService.Status()
	jsonObj(c, status, err)
}

// stageEdgeAccessProfile intentionally rejects the retired metadata-only
// flow. It could alter a subscription hostname but could neither supervise
// cloudflared nor force the origin off the server IP, so accepting it would
// misrepresent a direct proxy as a strict tunnel.
func (a *XraySettingController) stageEdgeAccessProfile(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	jsonMsg(c, "legacy Cloudflare Edge staging is retired; create a panel-managed Cloudflare Tunnel connector and strict hostname route instead", common.NewError("metadata-only Cloudflare Edge staging is not a tunnel"))
}

// deleteEdgeAccessProfile removes only the selected PHOENIX-managed
// subscription alternative; it cannot delete a manually-created proxy entry.
func (a *XraySettingController) deleteEdgeAccessProfile(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	inboundID, err := strconv.Atoi(c.Param("inboundId"))
	if err != nil {
		jsonMsg(c, "invalid inbound id", err)
		return
	}
	view, err := a.EdgeAccessService.Delete(inboundID, c.Param("profileId"))
	jsonObj(c, view, err)
}

// getCloudflareTunnelStatus exposes connector process evidence and strict
// origin-binding readiness. Credential material is never serialized here.
func (a *XraySettingController) getCloudflareTunnelStatus(c *gin.Context) {
	status, err := a.CloudflareTunnelService.Status()
	jsonObj(c, status, err)
}

func (a *XraySettingController) installCloudflareTunnelConnector(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	view, err := a.CloudflareTunnelService.Install(c.Request.Context())
	jsonObj(c, view, err)
}

func (a *XraySettingController) createCloudflareTunnelConnector(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	var input service.CloudflareTunnelConnectorInput
	if err := c.ShouldBindJSON(&input); err != nil {
		jsonMsg(c, "invalid Cloudflare tunnel connector", err)
		return
	}
	view, err := a.CloudflareTunnelService.CreateConnector(input)
	jsonObj(c, view, err)
}

func (a *XraySettingController) updateCloudflareTunnelConnector(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid Cloudflare tunnel connector id", err)
		return
	}
	var input service.CloudflareTunnelConnectorInput
	if err := c.ShouldBindJSON(&input); err != nil {
		jsonMsg(c, "invalid Cloudflare tunnel connector", err)
		return
	}
	view, err := a.CloudflareTunnelService.UpdateConnector(id, input)
	jsonObj(c, view, err)
}

func (a *XraySettingController) deleteCloudflareTunnelConnector(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err == nil && id > 0 {
		err = a.CloudflareTunnelService.DeleteConnector(id)
	} else if err == nil {
		err = common.NewError("invalid Cloudflare tunnel connector id")
	}
	jsonMsg(c, "Cloudflare tunnel connector deleted", err)
}

func (a *XraySettingController) createCloudflareTunnelRoute(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	cloudflareTunnelLifecycleMu.Lock()
	defer cloudflareTunnelLifecycleMu.Unlock()
	var input service.CloudflareTunnelRouteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		jsonMsg(c, "invalid Cloudflare tunnel hostname route", err)
		return
	}
	view, err := a.CloudflareTunnelService.CreateRoute(input)
	if err != nil {
		jsonObj(c, view, err)
		return
	}
	// The database binding change alone does not close Xray's prior public
	// listener. Force reconciliation now so a successful route response means
	// the strict origin has actually been moved to loopback in the running core.
	a.XrayService.SetToNeedRestart()
	if err := a.XrayService.RestartXray(true); err != nil {
		// No route has been activated in cloudflared yet. Restore the persisted
		// listener and discard the pending row so a failed lifecycle transition
		// cannot leave database metadata claiming a private origin while the
		// existing core is still serving its prior listener.
		if rollbackErr := a.CloudflareTunnelService.RollbackCreateRoute(view.ID); rollbackErr != nil {
			jsonObj(c, view, fmt.Errorf("strict route creation failed to restart Xray: %w; rollback failed: %v", err, rollbackErr))
			return
		}
		jsonObj(c, nil, fmt.Errorf("strict route was not created because Xray could not restart with its loopback binding: %w", err))
		return
	}
	view, err = a.CloudflareTunnelService.ActivateRoute(view.ID)
	jsonObj(c, view, err)
}

func (a *XraySettingController) deleteCloudflareTunnelRoute(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	cloudflareTunnelLifecycleMu.Lock()
	defer cloudflareTunnelLifecycleMu.Unlock()
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		jsonMsg(c, "invalid Cloudflare tunnel hostname route id", err)
		return
	}
	inbound, err := a.CloudflareTunnelService.PrepareDeleteRoute(id)
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	if inbound != nil {
		a.XrayService.SetToNeedRestart()
		if err := a.XrayService.RestartXray(true); err != nil {
			// Restore the database's strict binding before responding. The running
			// Xray instance never received the public listener, and subscriptions
			// stay fail-closed until its strict route is healthy again.
			if rollbackErr := a.CloudflareTunnelService.RollbackDeleteRoute(id); rollbackErr != nil {
				jsonMsg(c, "strict route deletion failed and its rollback could not restore the strict database state", fmt.Errorf("restart: %w; rollback: %v", err, rollbackErr))
				return
			}
			_ = service.ReconcilePanelManagedCloudflareTunnels()
			jsonMsg(c, "strict route deletion was rolled back because Xray could not restart after restoring its prior listener", err)
			return
		}
	}
	jsonMsg(c, "Cloudflare Tunnel hostname route deleted", a.CloudflareTunnelService.CompleteDeleteRoute(id))
}

// checkDirectAccess immediately refreshes the bounded health cache for the
// already-configured WireGuard egresses. The service uses temporary probe
// processes only; it never restarts or rewrites the running configuration.
func (a *XraySettingController) checkDirectAccess(c *gin.Context) {
	status, err := a.DirectAccessService.CheckNow()
	jsonObj(c, status, err)
}

// listDirectAccessFailoverSuggestions returns a read-only guided-setup view.
// It is based only on fresh cached probe evidence and existing operator labels;
// it neither creates groups nor changes routes or tunnel state.
func (a *XraySettingController) listDirectAccessFailoverSuggestions(c *gin.Context) {
	suggestions, err := a.DirectAccessService.ListFailoverSuggestions()
	jsonObj(c, suggestions, err)
}

// listDirectAccessFailoverGroups returns explicit backup groups without
// exposing WireGuard secrets or template internals.
func (a *XraySettingController) listDirectAccessFailoverGroups(c *gin.Context) {
	groups, err := a.DirectAccessService.ListFailoverGroups()
	jsonObj(c, groups, err)
}

// createDirectAccessFailoverGroup only stages a group. Activation is separate
// because it is the explicit, reversible operation that changes one Xray route.
func (a *XraySettingController) createDirectAccessFailoverGroup(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	var input service.DirectAccessFailoverGroupInput
	if err := c.ShouldBindJSON(&input); err != nil {
		jsonMsg(c, "invalid same-location failover group", err)
		return
	}
	group, err := a.DirectAccessService.CreateFailoverGroup(input)
	jsonObj(c, group, err)
}

func (a *XraySettingController) activateDirectAccessFailoverGroup(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	group, err := a.DirectAccessService.ActivateFailoverGroup(id)
	jsonObj(c, group, err)
}

func (a *XraySettingController) deactivateDirectAccessFailoverGroup(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	group, err := a.DirectAccessService.DeactivateFailoverGroup(id)
	jsonObj(c, group, err)
}

// returnDirectAccessFailoverGroupToPrimary is an explicit, recent-auth
// operation. The service proves the primary's current country/IP evidence
// before moving only the running managed balancer back to it.
func (a *XraySettingController) returnDirectAccessFailoverGroupToPrimary(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	group, err := a.DirectAccessService.ReturnFailoverGroupToPrimary(id)
	jsonObj(c, group, err)
}

// updateDirectAccessFailoverNotifications is a recent-auth preference change
// for this group only. It sends no test notification and does not touch any
// routing or tunnel state.
func (a *XraySettingController) updateDirectAccessFailoverNotifications(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Enabled == nil {
		if err == nil {
			err = fmt.Errorf("enabled is required")
		}
		jsonMsg(c, "invalid failover notification preference", err)
		return
	}
	group, err := a.DirectAccessService.UpdateFailoverGroupNotifications(id, *input.Enabled)
	jsonObj(c, group, err)
}

// dryRunDirectAccessFailoverGroup is diagnostic-only. It refreshes temporary
// probe evidence and returns the currently eligible same-location backup, but
// does not change the running balancer, template, process, or tunnel.
func (a *XraySettingController) dryRunDirectAccessFailoverGroup(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	result, err := a.DirectAccessService.DryRunFailover(id)
	jsonObj(c, result, err)
}

func (a *XraySettingController) listDirectAccessFailoverEvents(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil {
		jsonMsg(c, "invalid failover event limit", err)
		return
	}
	events, err := a.DirectAccessService.ListFailoverEvents(id, limit)
	jsonObj(c, events, err)
}

func (a *XraySettingController) deleteDirectAccessFailoverGroup(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid failover group id", err)
		return
	}
	jsonMsg(c, "", a.DirectAccessService.DeleteFailoverGroup(id))
}

// balancerStatus reports the live state (override + strategy picks) of the
// balancer tags given as a comma-separated "tags" form field.
func (a *XraySettingController) balancerStatus(c *gin.Context) {
	raw := c.PostForm("tags")
	var tags []string
	for _, tag := range strings.Split(raw, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	statuses, err := a.XrayService.GetBalancersStatus(tags)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	byTag := make(map[string]service.BalancerStatus, len(statuses))
	for _, status := range statuses {
		byTag[status.Tag] = status
	}
	jsonObj(c, byTag, nil)
}

// balancerOverride forces a balancer to a specific outbound tag; an empty
// "target" clears the override.
func (a *XraySettingController) balancerOverride(c *gin.Context) {
	tag := c.PostForm("tag")
	if tag == "" {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), common.NewError("tag is required"))
		return
	}
	target := c.PostForm("target")
	if err := a.XrayService.OverrideBalancer(tag, target); err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, "", nil)
}

// routeTest asks the running core which outbound it would route a synthetic
// connection to.
func (a *XraySettingController) routeTest(c *gin.Context) {
	port := 0
	if portStr := c.PostForm("port"); portStr != "" {
		parsed, err := strconv.Atoi(portStr)
		if err != nil || parsed < 0 || parsed > 65535 {
			jsonMsg(c, I18nWeb(c, "somethingWentWrong"), common.NewError("invalid port"))
			return
		}
		port = parsed
	}
	req := xray.RouteTestRequest{
		InboundTag: c.PostForm("inboundTag"),
		Domain:     c.PostForm("domain"),
		IP:         c.PostForm("ip"),
		Port:       port,
		Network:    c.PostForm("network"),
		Protocol:   c.PostForm("protocol"),
		Email:      c.PostForm("email"),
	}
	if req.Domain == "" && req.IP == "" {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), common.NewError("domain or ip is required"))
		return
	}
	result, err := a.XrayService.TestRoute(req)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, result, nil)
}

// --- Outbound Subscription handlers ---

func (a *XraySettingController) listOutboundSubs(c *gin.Context) {
	list, err := a.OutboundSubscriptionService.List()
	if err != nil {
		jsonMsg(c, "Failed to list outbound subscriptions", err)
		return
	}
	jsonObj(c, list, nil)
}

func (a *XraySettingController) createOutboundSub(c *gin.Context) {
	remark := c.PostForm("remark")
	rawURL := c.PostForm("url")
	prefix := c.PostForm("tagPrefix")
	enabled := c.PostForm("enabled") != "false"
	allowPrivate := c.PostForm("allowPrivate") == "true"
	prepend := c.PostForm("prepend") == "true"
	intervalStr := c.PostForm("updateInterval")
	interval := 600
	if intervalStr != "" {
		if v, err := parseIntSafe(intervalStr); err == nil && v > 0 {
			interval = v
		}
	}
	sub, err := a.OutboundSubscriptionService.Create(remark, rawURL, prefix, enabled, interval, allowPrivate, prepend)
	if err != nil {
		jsonMsg(c, "Failed to create outbound subscription", err)
		return
	}
	jsonObj(c, sub, nil)
}

func (a *XraySettingController) updateOutboundSub(c *gin.Context) {
	id := c.Param("id")
	var subID int
	if _, err := fmt.Sscanf(id, "%d", &subID); err != nil {
		jsonMsg(c, "Invalid id", err)
		return
	}
	remark := c.PostForm("remark")
	rawURL := c.PostForm("url")
	prefix := c.PostForm("tagPrefix")
	enabled := c.PostForm("enabled") != "false"
	allowPrivate := c.PostForm("allowPrivate") == "true"
	prepend := c.PostForm("prepend") == "true"
	intervalStr := c.PostForm("updateInterval")
	interval := 600
	if intervalStr != "" {
		if v, err := parseIntSafe(intervalStr); err == nil && v > 0 {
			interval = v
		}
	}
	if err := a.OutboundSubscriptionService.Update(subID, remark, rawURL, prefix, enabled, interval, allowPrivate, prepend); err != nil {
		jsonMsg(c, "Failed to update outbound subscription", err)
		return
	}
	jsonObj(c, "", nil)
}

func (a *XraySettingController) deleteOutboundSub(c *gin.Context) {
	id := c.Param("id")
	var subID int
	if _, err := fmt.Sscanf(id, "%d", &subID); err != nil {
		jsonMsg(c, "Invalid id", err)
		return
	}
	if err := a.OutboundSubscriptionService.Delete(subID); err != nil {
		jsonMsg(c, "Failed to delete outbound subscription", err)
		return
	}
	// Signal that xray should drop this subscription's outbounds on next reload.
	a.XrayService.SetToNeedRestart()
	jsonObj(c, "", nil)
}

func (a *XraySettingController) refreshOutboundSub(c *gin.Context) {
	id := c.Param("id")
	var subID int
	if _, err := fmt.Sscanf(id, "%d", &subID); err != nil {
		jsonMsg(c, "Invalid id", err)
		return
	}
	obs, err := a.OutboundSubscriptionService.Refresh(subID)
	if err != nil {
		jsonMsg(c, "Refresh failed", err)
		return
	}
	// Signal that xray should pick up the new outbounds on next restart/reload
	a.XrayService.SetToNeedRestart()
	jsonObj(c, obs, nil)
}

func (a *XraySettingController) moveOutboundSub(c *gin.Context) {
	id := c.Param("id")
	var subID int
	if _, err := fmt.Sscanf(id, "%d", &subID); err != nil {
		jsonMsg(c, "Invalid id", err)
		return
	}
	up := c.PostForm("dir") == "up"
	if err := a.OutboundSubscriptionService.Move(subID, up); err != nil {
		jsonMsg(c, "Failed to reorder outbound subscription", err)
		return
	}
	// Order affects the merged outbounds, so xray needs a reload.
	a.XrayService.SetToNeedRestart()
	jsonObj(c, "", nil)
}

// parseOutboundSubURL is a preview endpoint: it fetches + parses the provided
// URL but does not persist anything. Useful for the "add subscription" flow
// so the user can see the resulting outbounds (and assigned tags) before saving.
func (a *XraySettingController) parseOutboundSubURL(c *gin.Context) {
	rawURL := c.PostForm("url")
	if rawURL == "" {
		jsonMsg(c, "url is required", common.NewError("missing url"))
		return
	}
	allowPrivate := c.PostForm("allowPrivate") == "true"
	// Use a throw-away service instance; it only needs the settingService for proxy.
	svc := service.OutboundSubscriptionService{}
	// We don't have a direct "fetch once" that returns without storing, so we
	// temporarily create a disabled row, refresh it, then delete. Cleaner would
	// be to expose a pure ParseURL on the service, but this keeps the surface small.
	tmp, err := svc.Create("preview", rawURL, "", false, 600, allowPrivate, false)
	if err != nil {
		jsonMsg(c, "Failed to preview subscription", err)
		return
	}
	obs, err := svc.Refresh(tmp.Id)
	// best-effort cleanup
	_ = svc.Delete(tmp.Id)
	if err != nil {
		jsonMsg(c, "Failed to fetch/parse subscription", err)
		return
	}
	jsonObj(c, obs, nil)
}

// Rule-set catalog mutation follows the same recent-auth requirement as other
// remote integration settings. Fetching arbitrary user-provided sources is
// intentionally never available to a copied bearer token.
func (a *XraySettingController) listRuleSets(c *gin.Context) {
	rows, err := a.RuleSetCatalogService.List(c.Query("entries") == "true")
	jsonObj(c, rows, err)
}

func (a *XraySettingController) getRuleSet(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid rule-set id", err)
		return
	}
	row, err := a.RuleSetCatalogService.Get(id, c.Query("entries") != "false")
	jsonObj(c, row, err)
}

func (a *XraySettingController) createRuleSet(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	var in service.RuleSetCatalogInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, "invalid rule-set catalog", err)
		return
	}
	row, err := a.RuleSetCatalogService.Create(in)
	jsonObj(c, row, err)
}

func (a *XraySettingController) updateRuleSet(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid rule-set id", err)
		return
	}
	var in service.RuleSetCatalogInput
	if err := c.ShouldBindJSON(&in); err != nil {
		jsonMsg(c, "invalid rule-set catalog", err)
		return
	}
	row, err := a.RuleSetCatalogService.Update(id, in)
	jsonObj(c, row, err)
}

func (a *XraySettingController) refreshRuleSet(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		jsonMsg(c, "invalid rule-set id", err)
		return
	}
	row, err := a.RuleSetCatalogService.Refresh(id)
	jsonObj(c, row, err)
}

func (a *XraySettingController) deleteRuleSet(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err == nil {
		err = a.RuleSetCatalogService.Delete(id)
	}
	jsonMsg(c, "rule-set catalog deleted", err)
}

func parseIntSafe(s string) (int, error) {
	var v int
	_, err := fmt.Sscanf(s, "%d", &v)
	return v, err
}

func (a *XraySettingController) getWatchdogStatus(c *gin.Context) {
	jsonObj(c, a.OutboundWatchdogService.Status(), nil)
}

func (a *XraySettingController) runWatchdogCheck(c *gin.Context) {
	st, err := a.OutboundWatchdogService.CheckAndFailover(true)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	jsonObj(c, st, nil)
}

func (a *XraySettingController) getCleanEgressStatus(c *gin.Context) {
	jsonObj(c, a.CleanEgressService.Status(), nil)
}

func (a *XraySettingController) saveCleanEgressConfig(c *gin.Context) {
	var req service.CleanEgressConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	if _, err := a.CleanEgressService.SaveConfig(req); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	jsonObj(c, a.CleanEgressService.Status(), nil)
}

func (a *XraySettingController) runCleanEgressProbe(c *gin.Context) {
	st, err := a.CleanEgressService.ProbeNow(true)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	jsonObj(c, st, nil)
}
