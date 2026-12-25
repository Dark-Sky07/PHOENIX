package controller

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/openvpn"
	"github.com/Dark-Sky07/phoenix/internal/pppvpn"
	"github.com/Dark-Sky07/phoenix/internal/web/entity"
	"github.com/Dark-Sky07/phoenix/internal/web/global"
	"github.com/Dark-Sky07/phoenix/internal/web/job"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/service/panel"
	"github.com/Dark-Sky07/phoenix/internal/web/websocket"

	"github.com/gin-gonic/gin"
)

var filenameRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-.]+$`)

// Leave room for multipart headers and boundaries while keeping the uploaded
// database payload itself bounded by service.MaxDatabaseImportBytes.
const databaseImportMultipartOverhead int64 = 1 << 20

// ServerController handles server management and status-related operations.
type ServerController struct {
	BaseController

	serverService      service.ServerService
	settingService     service.SettingService
	panelService       panel.PanelService
	xrayMetricsService service.XrayMetricsService
	checkHostService   service.CheckHostService
	optimizerService   *service.VPSOptimizerService
}

// NewServerController creates a new ServerController, initializes routes, and starts background tasks.
func NewServerController(g *gin.RouterGroup) *ServerController {
	a := &ServerController{optimizerService: service.NewVPSOptimizerService()}
	service.RestoreSystemMetrics()
	a.initRouter(g)
	a.startTask()
	return a
}

// initRouter sets up the routes for server status, Xray management, and utility endpoints.
func (a *ServerController) initRouter(g *gin.RouterGroup) {

	g.GET("/status", a.status)
	g.GET("/optimizer/status", a.optimizerStatus)
	g.GET("/cpuHistory/:bucket", a.getCpuHistoryBucket)
	g.GET("/history/:metric/:bucket", a.getMetricHistoryBucket)
	g.GET("/xrayMetricsState", a.getXrayMetricsState)
	g.GET("/xrayMetricsHistory/:metric/:bucket", a.getXrayMetricsHistoryBucket)
	g.GET("/xrayObservatory", a.getXrayObservatory)
	g.GET("/xrayObservatoryHistory/:tag/:bucket", a.getXrayObservatoryHistoryBucket)
	g.GET("/getXrayVersion", a.getXrayVersion)
	g.GET("/getPanelUpdateInfo", a.getPanelUpdateInfo)
	g.GET("/getConfigJson", a.getConfigJson)
	g.GET("/getDb", a.getDb)
	g.GET("/getMigration", a.getMigration)
	g.GET("/getNewUUID", a.getNewUUID)
	g.GET("/getWebCertFiles", a.getWebCertFiles)
	g.GET("/descendants", a.descendants)
	g.GET("/getNewX25519Cert", a.getNewX25519Cert)
	g.GET("/getNewmldsa65", a.getNewmldsa65)
	g.GET("/getNewmlkem768", a.getNewmlkem768)
	g.GET("/getNewVlessEnc", a.getNewVlessEnc)
	g.GET("/clientIps", a.getClientIps)
	g.GET("/isp-stats", a.getISPStats)
	g.POST("/isp-config", a.saveISPConfig)
	g.POST("/isp-stats/reset", a.resetISPStats)

	g.POST("/stopXrayService", a.stopXrayService)
	g.POST("/restartXrayService", a.restartXrayService)
	g.POST("/stopOpenVPNService", a.stopOpenVPNService)
	g.POST("/startOpenVPNService", a.startOpenVPNService)
	g.POST("/restartOpenVPNService", a.restartOpenVPNService)
	g.POST("/updateOpenVPNService", a.updateOpenVPNService)
	g.POST("/stopL2TPService", a.stopL2TPService)
	g.POST("/startL2TPService", a.startL2TPService)
	g.POST("/restartL2TPService", a.restartL2TPService)
	g.POST("/updateL2TPService", a.updateL2TPService)
	g.POST("/stopPPPVPNService", a.stopPPPVPNService)
	g.POST("/startPPPVPNService", a.startPPPVPNService)
	g.POST("/restartPPPVPNService", a.restartPPPVPNService)
	g.POST("/updatePPPVPNService", a.updatePPPVPNService)
	g.POST("/installXray/:version", a.installXray)
	g.POST("/updatePanel", a.updatePanel)
	g.POST("/updateGeofile", a.updateGeofile)
	g.POST("/updateGeofile/:fileName", a.updateGeofile)
	g.POST("/optimizer/actions", a.optimizerAction)
	g.POST("/logs/:count", a.getLogs)
	g.POST("/xraylogs/:count", a.getXrayLogs)
	g.POST("/amneziawglogs/:count", a.getAmneziaWGLogs)
	g.POST("/importDB", a.importDB)
	g.POST("/getNewEchCert", a.getNewEchCert)
	g.POST("/clientIps", a.setClientIps)
	g.POST("/checkHost", a.checkHost)
}

// startTask registers the @2s ticker that refreshes server status, samples
// xray metrics, and pushes the new snapshot to all websocket subscribers.
// State + sampling live in ServerService; the controller only orchestrates
// the cross-service side effects (xrayMetrics sample + websocket broadcast).
func (a *ServerController) startTask() {
	c := global.GetWebServer().GetCron()
	c.AddFunc("@every 2s", func() {
		status := a.serverService.RefreshStatus()
		if status == nil {
			return
		}
		a.xrayMetricsService.Sample(time.Now())
		websocket.BroadcastStatus(status)
	})
	c.AddFunc("@every 1m", func() {
		if err := service.PersistSystemMetrics(); err != nil {
			logger.Warning("persist system metrics failed:", err)
		}
	})
}

// status returns the current server status information.
func (a *ServerController) status(c *gin.Context) { jsonObj(c, a.serverService.LastStatus(), nil) }

func (a *ServerController) getOptimizerService() *service.VPSOptimizerService {
	if a.optimizerService != nil {
		return a.optimizerService
	}
	// Keep zero-value controllers used by narrow handler tests safe without
	// mutating shared controller state on a request path.
	return service.NewVPSOptimizerService()
}

// optimizerStatus reports Linux swap, memory and fixed-operation capability
// state. It is read-only and remains behind the standard authenticated server
// API group, which already excludes reseller sessions.
func (a *ServerController) optimizerStatus(c *gin.Context) {
	jsonObj(c, a.getOptimizerService().Status(), nil)
}

// optimizerAction intentionally accepts only a small, typed allowlist owned by
// VPSOptimizerService. It never accepts a shell command, package name, URL,
// repository, script, file path, or command argument from the browser.
func (a *ServerController) optimizerAction(c *gin.Context) {
	if !requireRecentInteractiveSuperAdmin(c) {
		return
	}
	var request service.VPSOptimizerActionRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		jsonMsg(c, "invalid VPS Optimizer action", err)
		return
	}
	result, err := a.getOptimizerService().Run(request)
	if err != nil {
		jsonMsg(c, "VPS Optimizer action failed", err)
		return
	}
	jsonObj(c, result, nil)
}

func parseHistoryBucket(c *gin.Context) (int, bool) {
	bucket, err := strconv.Atoi(c.Param("bucket"))
	if err != nil || bucket <= 0 || !service.IsAllowedHistoryBucket(bucket) {
		jsonMsg(c, "invalid bucket", fmt.Errorf("unsupported bucket"))
		return 0, false
	}
	return bucket, true
}

// getCpuHistoryBucket retrieves aggregated CPU usage history based on the specified time bucket.
// Kept for back-compat; new callers should use /history/cpu/:bucket which
// returns {"t","v"} (uniform across all metrics) instead of {"t","cpu"}.
func (a *ServerController) getCpuHistoryBucket(c *gin.Context) {
	bucket, ok := parseHistoryBucket(c)
	if !ok {
		return
	}
	jsonObj(c, a.serverService.AggregateCpuHistory(bucket, 60), nil)
}

// getMetricHistoryBucket returns up to 60 buckets of history for a single
// system metric (cpu, mem, netUp, netDown, online, load1/5/15). The
// SystemHistoryModal calls one endpoint per active tab.
func (a *ServerController) getMetricHistoryBucket(c *gin.Context) {
	metric := c.Param("metric")
	if !slices.Contains(service.SystemMetricKeys, metric) {
		jsonMsg(c, "invalid metric", fmt.Errorf("unknown metric"))
		return
	}
	bucket, ok := parseHistoryBucket(c)
	if !ok {
		return
	}
	jsonObj(c, a.serverService.AggregateSystemMetric(metric, bucket, 60), nil)
}

func (a *ServerController) getXrayMetricsState(c *gin.Context) {
	jsonObj(c, a.xrayMetricsService.State(), nil)
}

func (a *ServerController) getXrayMetricsHistoryBucket(c *gin.Context) {
	metric := c.Param("metric")
	if !slices.Contains(service.XrayMetricKeys, metric) {
		jsonMsg(c, "invalid metric", fmt.Errorf("unknown metric"))
		return
	}
	bucket, ok := parseHistoryBucket(c)
	if !ok {
		return
	}
	jsonObj(c, a.xrayMetricsService.AggregateMetric(metric, bucket, 60), nil)
}

func (a *ServerController) getXrayObservatory(c *gin.Context) {
	jsonObj(c, a.xrayMetricsService.ObservatorySnapshot(), nil)
}

func (a *ServerController) getXrayObservatoryHistoryBucket(c *gin.Context) {
	tag := c.Param("tag")
	if !a.xrayMetricsService.HasObservatoryTag(tag) {
		jsonMsg(c, "invalid tag", fmt.Errorf("unknown observatory tag"))
		return
	}
	bucket, ok := parseHistoryBucket(c)
	if !ok {
		return
	}
	jsonObj(c, a.xrayMetricsService.AggregateObservatory(tag, bucket, 60), nil)
}

func (a *ServerController) getXrayVersion(c *gin.Context) {
	versions, err := a.serverService.GetXrayVersionsCached(c.Query("refresh") == "1")
	if err != nil {
		jsonMsg(c, I18nWeb(c, "getVersion"), err)
		return
	}
	jsonObj(c, versions, nil)
}

// getPanelUpdateInfo retrieves the current and latest panel version.
// `force=true` bypasses the short-lived cache (used by the "Check again"
// button in the update modal).
func (a *ServerController) getPanelUpdateInfo(c *gin.Context) {
	force := c.Query("force") == "true" || c.Query("force") == "1"
	info, err := a.panelService.GetUpdateInfo(force)
	if err != nil {
		logger.Debug("panel update check failed:", err)
		c.JSON(http.StatusOK, entity.Msg{Success: false, Msg: err.Error()})
		return
	}
	jsonObj(c, info, nil)
}

// installXray installs or updates Xray to the specified version.
func (a *ServerController) installXray(c *gin.Context) {
	version := c.Param("version")
	err := a.serverService.UpdateXray(version)
	jsonMsg(c, I18nWeb(c, "pages.index.xraySwitchVersionPopover"), err)
}

// updatePanel starts a panel self-update to the latest release.
func (a *ServerController) updatePanel(c *gin.Context) {
	err := a.panelService.StartUpdate()
	jsonMsg(c, I18nWeb(c, "pages.index.panelUpdateStartedPopover"), err)
}

// updateGeofile updates the specified geo file for Xray.
func (a *ServerController) updateGeofile(c *gin.Context) {
	fileName := c.Param("fileName")

	if fileName != "" && !a.serverService.IsValidGeofileName(fileName) {
		jsonMsg(c, I18nWeb(c, "pages.index.geofileUpdatePopover"),
			fmt.Errorf("invalid filename: contains unsafe characters or path traversal patterns"))
		return
	}

	err := a.serverService.UpdateGeofile(fileName)
	jsonMsg(c, I18nWeb(c, "pages.index.geofileUpdatePopover"), err)
}

// flushBeforeXrayAction refuses a dashboard stop/restart if its final
// best-effort poll cannot be persisted. It does not fence runtime traffic
// arriving after the poll or other service-level restart paths.
func flushBeforeXrayAction(flush, action func() error) error {
	if err := flush(); err != nil {
		return fmt.Errorf("Xray traffic could not be flushed before this action: %w", err)
	}
	return action()
}

// stopXrayService stops the Xray service.
func (a *ServerController) stopXrayService(c *gin.Context) {
	err := flushBeforeXrayAction(job.SharedXrayTrafficJob().FlushBeforeStop, a.serverService.StopXrayService)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.xray.stopError"), err)
		websocket.BroadcastXrayState("error", err.Error())
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.xray.stopSuccess"), err)
	websocket.BroadcastXrayState("stop", "")
	websocket.BroadcastNotification(
		I18nWeb(c, "pages.xray.stopSuccess"),
		"Xray service has been stopped",
		"warning",
	)
}

// restartXrayService restarts the Xray service.
func (a *ServerController) restartXrayService(c *gin.Context) {
	err := flushBeforeXrayAction(job.SharedXrayTrafficJob().FlushBeforeStop, a.serverService.RestartXrayService)
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.xray.restartError"), err)
		websocket.BroadcastXrayState("error", err.Error())
		return
	}
	jsonMsg(c, I18nWeb(c, "pages.xray.restartSuccess"), err)
	websocket.BroadcastXrayState("running", "")
	websocket.BroadcastNotification(
		I18nWeb(c, "pages.xray.restartSuccess"),
		"Xray service has been restarted successfully",
		"success",
	)
}

// stopOpenVPNService and restartOpenVPNService mirror the Xray dashboard
// controls. The reconcile job is explicitly paused on stop; otherwise its
// normal ten-second loop would start OpenVPN again immediately.
func (a *ServerController) stopOpenVPNService(c *gin.Context) {
	if err := openvpn.GetManager().StopManually(); err != nil {
		jsonMsg(c, "OpenVPN service stop failed", err)
		return
	}
	jsonMsg(c, "OpenVPN stop requested", nil)
}

func (a *ServerController) startOpenVPNService(c *gin.Context) {
	openvpn.GetManager().Resume()
	job.NewOpenvpnJob().Run()
	jsonMsg(c, "OpenVPN start requested", nil)
}

func (a *ServerController) restartOpenVPNService(c *gin.Context) {
	if err := openvpn.GetManager().Restart(); err != nil {
		jsonMsg(c, "OpenVPN service restart failed", err)
		return
	}
	job.NewOpenvpnJob().Run()
	jsonMsg(c, "OpenVPN restart requested", nil)
}

func (a *ServerController) updateOpenVPNService(c *gin.Context) {
	openvpn.GetManager().Resume()
	job.NewOpenvpnJob().Run()
	jsonMsg(c, "OpenVPN update requested", nil)
}

func (a *ServerController) stopL2TPService(c *gin.Context) {
	if err := l2tp.GetManager().StopManually(); err != nil {
		jsonMsg(c, "L2TP service stop failed", err)
		return
	}
	jsonMsg(c, "L2TP service stopped", nil)
}

func (a *ServerController) startL2TPService(c *gin.Context) {
	l2tp.GetManager().Resume()
	job.NewL2TPJob().Run()
	jsonMsg(c, "L2TP service started", nil)
}

func (a *ServerController) restartL2TPService(c *gin.Context) {
	if err := l2tp.GetManager().Restart(); err != nil {
		jsonMsg(c, "L2TP service restart failed", err)
		return
	}
	job.NewL2TPJob().Run()
	jsonMsg(c, "L2TP service restarted", nil)
}

func (a *ServerController) updateL2TPService(c *gin.Context) {
	l2tp.GetManager().Resume()
	job.NewL2TPJob().Run()
	jsonMsg(c, "L2TP service updated", nil)
}

// PPPVPN controls mirror OpenVPN/L2TP. The reconcile job is paused after a
// manual stop so it cannot immediately recreate the SSTP/PPTP daemons.
func (a *ServerController) stopPPPVPNService(c *gin.Context) {
	if err := pppvpn.GetManager().StopManually(); err != nil {
		jsonMsg(c, "SSTP/PPTP service stop failed", err)
		return
	}
	jsonMsg(c, "SSTP/PPTP stop requested", nil)
}

func (a *ServerController) startPPPVPNService(c *gin.Context) {
	pppvpn.GetManager().Resume()
	job.NewPPPVPNJob().Run()
	jsonMsg(c, "SSTP/PPTP start requested", nil)
}

func (a *ServerController) restartPPPVPNService(c *gin.Context) {
	if err := pppvpn.GetManager().Restart(); err != nil {
		jsonMsg(c, "SSTP/PPTP service restart failed", err)
		return
	}
	job.NewPPPVPNJob().Run()
	jsonMsg(c, "SSTP/PPTP restart requested", nil)
}

func (a *ServerController) updatePPPVPNService(c *gin.Context) {
	pppvpn.GetManager().Resume()
	job.NewPPPVPNJob().Run()
	jsonMsg(c, "SSTP/PPTP update requested", nil)
}

// getLogs retrieves the application logs based on count, level, and syslog filters.
func (a *ServerController) getLogs(c *gin.Context) {
	logs := a.serverService.GetLogs(c.Param("count"), c.PostForm("level"), c.PostForm("syslog"))
	jsonObj(c, logs, nil)
}

// getXrayLogs retrieves Xray logs with filtering options for direct, blocked, and proxy traffic.
func (a *ServerController) getXrayLogs(c *gin.Context) {
	freedoms, blackholes := a.serverService.GetDefaultLogOutboundTags()
	logs := a.serverService.GetXrayLogs(
		c.Param("count"),
		c.PostForm("filter"),
		c.PostForm("showDirect"),
		c.PostForm("showBlocked"),
		c.PostForm("showProxy"),
		freedoms,
		blackholes,
	)
	jsonObj(c, logs, nil)
}

// getAmneziaWGLogs retrieves the live AmneziaWG peer activity and the panel's
// own AmneziaWG event lines, optionally narrowed by a free-text filter.
func (a *ServerController) getAmneziaWGLogs(c *gin.Context) {
	logs := a.serverService.GetAmneziaWGLogs(c.Param("count"), c.PostForm("filter"))
	jsonObj(c, logs, nil)
}

// getConfigJson retrieves the Xray configuration as JSON.
func (a *ServerController) getConfigJson(c *gin.Context) {
	configJson, err := a.serverService.GetConfigJson()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.index.getConfigError"), err)
		return
	}
	jsonObj(c, configJson, nil)
}

// getDb downloads a complete panel backup, including material not exposed by
// ordinary API resources. Keep it bound to an interactive superadmin session.
func (a *ServerController) getDb(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	db, err := a.serverService.GetDb()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.index.getDatabaseError"), err)
		return
	}

	filename := "x-ui.db"
	if database.IsPostgres() {
		filename = "x-ui.dump"
	}
	if !filenameRegex.MatchString(filename) {
		c.AbortWithError(http.StatusBadRequest, fmt.Errorf("invalid filename"))
		return
	}

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", "attachment; filename="+filename)
	c.Writer.Write(db)
}

// getMigration downloads a cross-engine migration file: a .dump on SQLite or a
// .db SQLite database on PostgreSQL, so the data can seed the other backend.
func (a *ServerController) getMigration(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	data, filename, err := a.serverService.GetMigration()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.index.getDatabaseError"), err)
		return
	}
	if !filenameRegex.MatchString(filename) {
		c.AbortWithError(http.StatusBadRequest, fmt.Errorf("invalid filename"))
		return
	}

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", "attachment; filename="+filename)
	c.Writer.Write(data)
}

// importDB replaces panel data and restarts the Xray service, so it requires
// an interactive superadmin session rather than a reusable API token.
func (a *ServerController) importDB(c *gin.Context) {
	if !requireInteractiveSuperAdmin(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.MaxDatabaseImportBytes+databaseImportMultipartOverhead)
	file, header, err := c.Request.FormFile("db")
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.index.readDatabaseError"), err)
		return
	}
	if header.Size > service.MaxDatabaseImportBytes {
		jsonMsg(c, I18nWeb(c, "pages.index.readDatabaseError"), fmt.Errorf("database import exceeds %d MiB limit", service.MaxDatabaseImportBytes>>20))
		return
	}
	defer file.Close()
	if err := a.serverService.ImportDB(file); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.index.importDatabaseError"), err)
		return
	}
	jsonObj(c, I18nWeb(c, "pages.index.importDatabaseSuccess"), nil)
}

// descendants publishes read-only summaries of the nodes this panel manages so
// a parent panel can surface them as transitive sub-nodes in a chained
// topology. Called by the parent via the node's API token (#4983).
func (a *ServerController) descendants(c *gin.Context) {
	data, err := (&service.NodeService{}).LocalDescendants()
	jsonObj(c, data, err)
}

// getWebCertFiles returns this panel's own web TLS certificate and key file
// paths. The central panel calls it on a node (via the node's API token) so
// "Set Cert from Panel" can fill a node-assigned inbound with paths that exist
// on the node's filesystem instead of the central panel's — see issue #4854.
func (a *ServerController) getWebCertFiles(c *gin.Context) {
	certFile, err := a.settingService.GetCertFile()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	keyFile, err := a.settingService.GetKeyFile()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "somethingWentWrong"), err)
		return
	}
	jsonObj(c, gin.H{"webCertFile": certFile, "webKeyFile": keyFile}, nil)
}

// getNewX25519Cert generates a new X25519 certificate.
func (a *ServerController) getNewX25519Cert(c *gin.Context) {
	cert, err := a.serverService.GetNewX25519Cert()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.getNewX25519CertError"), err)
		return
	}
	jsonObj(c, cert, nil)
}

// getNewmldsa65 generates a new ML-DSA-65 key.
func (a *ServerController) getNewmldsa65(c *gin.Context) {
	cert, err := a.serverService.GetNewmldsa65()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.getNewmldsa65Error"), err)
		return
	}
	jsonObj(c, cert, nil)
}

// getNewEchCert generates a new ECH certificate for the given SNI.
func (a *ServerController) getNewEchCert(c *gin.Context) {
	cert, err := a.serverService.GetNewEchCert(c.PostForm("sni"))
	if err != nil {
		jsonMsg(c, "get ech certificate", err)
		return
	}
	jsonObj(c, cert, nil)
}

// getNewVlessEnc generates a new VLESS encryption key.
func (a *ServerController) getNewVlessEnc(c *gin.Context) {
	out, err := a.serverService.GetNewVlessEnc()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.inbounds.toasts.getNewVlessEncError"), err)
		return
	}
	jsonObj(c, out, nil)
}

// getNewUUID generates a new UUID.
func (a *ServerController) getNewUUID(c *gin.Context) {
	uuidResp, err := a.serverService.GetNewUUID()
	if err != nil {
		jsonMsg(c, "Failed to generate UUID", err)
		return
	}
	jsonObj(c, uuidResp, nil)
}

// getNewmlkem768 generates a new ML-KEM-768 key.
func (a *ServerController) getNewmlkem768(c *gin.Context) {
	out, err := a.serverService.GetNewmlkem768()
	if err != nil {
		jsonMsg(c, "Failed to generate mlkem768 keys", err)
		return
	}
	jsonObj(c, out, nil)
}

func (a *ServerController) getISPStats(c *gin.Context) {
	cfg := a.settingService.GetISPHealthSettings()
	service.DefaultISPMonitor.SetEnabled(cfg.Enabled)
	buckets := service.DefaultISPMonitor.Snapshot()
	alerts := service.DefaultISPMonitor.EvaluateAlerts(service.ISPAlertConfig{
		MinSamples:      cfg.MinSamples,
		MaxErrorRatePct: cfg.MaxErrorRatePct,
		MaxAvgLatencyMs: cfg.MaxAvgLatencyMs,
	})
	if cfg.NotifyEnabled && len(alerts) > 0 {
		service.DefaultISPMonitor.DispatchISPAlerts(&a.settingService, alerts, cfg.AlertCooldownMin)
	}
	jsonObj(c, gin.H{
		"buckets": buckets,
		"alerts":  alerts,
		"config":  cfg,
	}, nil)
}

func (a *ServerController) saveISPConfig(c *gin.Context) {
	var cfg service.ISPHealthSettings
	if err := c.ShouldBindJSON(&cfg); err != nil {
		jsonMsg(c, "invalid ISP health configuration", err)
		return
	}
	if err := a.settingService.SaveISPHealthSettings(cfg); err != nil {
		jsonMsg(c, "failed to save ISP health configuration", err)
		return
	}
	saved := a.settingService.GetISPHealthSettings()
	jsonObj(c, saved, nil)
}

func (a *ServerController) resetISPStats(c *gin.Context) {
	service.DefaultISPMonitor.Reset()
	jsonMsg(c, "ISP health stats reset", nil)
}

func (a *ServerController) getClientIps(c *gin.Context) {
	inboundService := &service.InboundService{}
	if reseller := resellerSession(c); reseller != nil {
		associated, err := newResellerService().OwnedIsolatedAssociatedEmailSet(reseller.Id)
		if err != nil {
			jsonObj(c, nil, err)
			return
		}
		emails := make([]string, 0, len(associated))
		for email := range associated {
			emails = append(emails, email)
		}
		ips, err := inboundService.GetInboundClientIpsForEmails(emails)
		jsonObj(c, ips, err)
		return
	}
	ips, err := inboundService.GetAllInboundClientIps()
	jsonObj(c, ips, err)
}

func (a *ServerController) setClientIps(c *gin.Context) {
	var ips []model.InboundClientIps
	if err := c.ShouldBindJSON(&ips); err != nil {
		jsonMsg(c, "invalid data", err)
		return
	}
	if reseller := resellerSession(c); reseller != nil {
		associated, err := newResellerService().OwnedIsolatedAssociatedEmailSet(reseller.Id)
		if err != nil {
			jsonMsg(c, "invalid data", err)
			return
		}
		filtered := make([]model.InboundClientIps, 0, len(ips))
		for _, row := range ips {
			if _, ok := associated[strings.ToLower(strings.TrimSpace(row.ClientEmail))]; ok {
				filtered = append(filtered, row)
			}
		}
		ips = filtered
	}
	err := (&service.InboundService{}).MergeInboundClientIps(ips)
	jsonMsg(c, "Client IPs merged", err)
}

func (a *ServerController) checkHost(c *gin.Context) {
	var form struct {
		Target string `json:"target" form:"target"`
		Mode   string `json:"mode" form:"mode"`
	}
	if err := c.ShouldBind(&form); err != nil {
		jsonMsg(c, "", err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 22*time.Second)
	defer cancel()
	report, err := a.checkHostService.RunCheck(ctx, form.Target, form.Mode)
	if err != nil {
		jsonMsg(c, "", err)
		return
	}
	jsonObj(c, report, nil)
}
