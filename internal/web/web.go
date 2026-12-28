// Package web provides the main web server implementation for the PHOENIX panel,
// including HTTP/HTTPS serving, routing, templates, and background job scheduling.
package web

import (
	"context"
	"crypto/tls"
	"embed"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/amneziawgnet"
	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/mtproto"
	"github.com/Dark-Sky07/phoenix/internal/openvpn"
	"github.com/Dark-Sky07/phoenix/internal/pppvpn"
	"github.com/Dark-Sky07/phoenix/internal/smartdns"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/web/controller"
	"github.com/Dark-Sky07/phoenix/internal/web/job"
	"github.com/Dark-Sky07/phoenix/internal/web/locale"
	"github.com/Dark-Sky07/phoenix/internal/web/middleware"
	"github.com/Dark-Sky07/phoenix/internal/web/network"
	"github.com/Dark-Sky07/phoenix/internal/web/runtime"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/service/panel"
	"github.com/Dark-Sky07/phoenix/internal/web/service/tgbot"
	"github.com/Dark-Sky07/phoenix/internal/web/websocket"

	"github.com/gin-contrib/gzip"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
)

//go:embed translation/*
var i18nFS embed.FS

// distFS embeds the Vite-built frontend (internal/web/dist/). Every user-facing
// HTML route is served straight out of this FS — the legacy Go
// templates and `web/assets/` tree are gone post-Phase 8.

//go:embed all:dist
var distFS embed.FS

var startTime = time.Now()

const immutableAssetCacheControl = "public, max-age=31536000, immutable"

// staticAssetCacheControl keeps content-addressed Vite output in the browser
// cache across visits. Each production build gives JS, CSS, fonts, and images a
// new name, while HTML remains no-cache, so upgrades cannot serve stale code.
// Debug assets are intentionally not long-lived: Vite/disk changes must remain
// visible without asking a developer to clear their browser cache.
func staticAssetCacheControl(requestPath, assetsBasePath string, debug bool) string {
	if debug || !strings.HasPrefix(requestPath, assetsBasePath) {
		return ""
	}
	return immutableAssetCacheControl
}

// cronLogger adapts the project logger to the robfig/cron v3 Logger interface
// (structured Info/Error form) so cron.Recover can report recovered job
// panics through the normal panel logs.
type cronLogger struct{}

func (cronLogger) Info(msg string, keysAndValues ...any) {
	logger.Info(append([]any{"cron:", msg}, keysAndValues...)...)
}

func (cronLogger) Error(err error, msg string, keysAndValues ...any) {
	logger.Error(append([]any{"cron:", msg, err}, keysAndValues...)...)
}

// wrapDistFS adapts the embedded `dist/` directory so it can be mounted
// as the panel's `/assets/` static route. Vite emits its bundled JS/CSS
// under `dist/assets/`; serving the FS rooted at `dist/assets` makes
// `/assets/<hash>.js` URLs resolve directly.
type wrapDistFS struct {
	embed.FS
}

func (f *wrapDistFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open("dist/assets/" + name)
	if err != nil {
		return nil, err
	}
	return &wrapAssetsFile{
		File: file,
	}, nil
}

type wrapAssetsFile struct {
	fs.File
}

func (f *wrapAssetsFile) Stat() (fs.FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return &wrapAssetsFileInfo{
		FileInfo: info,
	}, nil
}

type wrapAssetsFileInfo struct {
	fs.FileInfo
}

func (f *wrapAssetsFileInfo) ModTime() time.Time {
	return startTime
}

// EmbeddedDist returns the embedded Vite-built frontend filesystem.
// Controllers serve their HTML out of this FS via the dist-page handler
// installed in NewEngine().
func EmbeddedDist() embed.FS {
	return distFS
}

// Server represents the main web server for the PHOENIX panel with controllers, services, and scheduled jobs.
type Server struct {
	httpServer *http.Server
	listener   net.Listener

	index *controller.IndexController
	panel *controller.XUIController
	api   *controller.APIController
	ws    *controller.WebSocketController

	xrayService    service.XrayService
	settingService service.SettingService
	tgbotService   tgbot.Tgbot

	wsHub *websocket.Hub

	cron                  *cron.Cron
	panelRestartScheduler job.PanelRestartScheduler

	ctx    context.Context
	cancel context.CancelFunc
}

// NewServer creates a new web server instance with a cancellable context.
func NewServer() *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		ctx:    ctx,
		cancel: cancel,
	}
}

func (s *Server) isDirectHTTPSConfigured() bool {
	certFile, certErr := s.settingService.GetCertFile()
	keyFile, keyErr := s.settingService.GetKeyFile()
	if certErr != nil || keyErr != nil || certFile == "" || keyFile == "" {
		return false
	}
	_, err := tls.LoadX509KeyPair(certFile, keyFile)
	return err == nil
}

// initRouter initializes Gin, registers middleware, templates, static
// assets, controllers and returns the configured engine.
func (s *Server) initRouter() (*gin.Engine, error) {
	if config.IsDebug() {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.DefaultWriter = io.Discard
		gin.DefaultErrorWriter = io.Discard
		gin.SetMode(gin.ReleaseMode)
	}

	engine := gin.Default()
	directHTTPS := s.isDirectHTTPSConfigured()
	sendHSTS := directHTTPS && !config.IsSkipHSTS()
	engine.Use(middleware.SecurityHeadersMiddleware(sendHSTS))
	engine.Use(middleware.RequestBodyLimitMiddleware())
	engine.Use(middleware.RateLimitMiddleware(middleware.RateLimitConfig{
		RequestsPerSecond: 60,
		Burst:             120,
	}))

	webDomain, err := s.settingService.GetWebDomain()
	if err != nil {
		return nil, err
	}

	if webDomain != "" {
		engine.Use(middleware.DomainValidatorMiddleware(webDomain))
	}

	secret, err := s.settingService.GetSecret()
	if err != nil {
		return nil, err
	}

	basePath, err := s.settingService.GetBasePath()
	if err != nil {
		return nil, err
	}
	engine.Use(gzip.Gzip(gzip.DefaultCompression))
	assetsBasePath := basePath + "assets/"

	store := cookie.NewStore(secret)
	// Configure default session cookie options, including expiration (MaxAge)
	sessionOptions := sessions.Options{
		Path:     basePath,
		HttpOnly: true,
		Secure:   directHTTPS,
		SameSite: http.SameSiteLaxMode,
	}
	if sessionMaxAge, err := s.settingService.GetSessionMaxAge(); err == nil && sessionMaxAge > 0 {
		sessionOptions.MaxAge = sessionMaxAge * 60 // minutes -> seconds
	}
	store.Options(sessionOptions)
	engine.Use(sessions.Sessions("phoenix", store))
	engine.Use(func(c *gin.Context) {
		c.Set("base_path", basePath)
	})
	engine.Use(func(c *gin.Context) {
		if cacheControl := staticAssetCacheControl(c.Request.URL.Path, assetsBasePath, config.IsDebug()); cacheControl != "" {
			c.Header("Cache-Control", cacheControl)
		}
	})

	// init i18n — still used by backend strings (errors, log messages,
	// SubPage menu entries) even though the Go template engine is gone.
	err = locale.InitLocalizer(i18nFS, &s.settingService)
	if err != nil {
		return nil, err
	}

	engine.Use(locale.LocalizerMiddleware())

	// Seed ISPHealth sampling flag from persisted settings and record real request latency.
	service.DefaultISPMonitor.SetEnabled(s.settingService.GetISPHealthSettings().Enabled)
	engine.Use(func(c *gin.Context) {
		if !service.DefaultISPMonitor.IsEnabled() {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		if strings.HasSuffix(path, "/isp-stats") || strings.HasSuffix(path, "/isp-stats/reset") {
			c.Next()
			return
		}
		start := time.Now()
		c.Next()
		latencyMs := time.Since(start).Milliseconds()
		isErr := c.Writer.Status() >= 500 || len(c.Errors) > 0
		bucket := service.ClassifyISPBucket(
			c.GetHeader("X-ISP"),
			c.GetHeader("CF-IPCountry"),
			path,
		)
		service.DefaultISPMonitor.RecordSample(bucket, latencyMs, isErr)
	})

	// `/assets/` serves the Vite-built bundle. In dev we pull from disk
	// so the Vite watcher's incremental rebuilds show up without
	// restarting the binary; in prod we serve the embedded dist FS
	// rooted at `dist/assets/`.
	if config.IsDebug() {
		engine.StaticFS(basePath+"assets", http.FS(os.DirFS("internal/web/dist/assets")))
	} else {
		engine.StaticFS(basePath+"assets", http.FS(&wrapDistFS{FS: distFS}))
	}

	// Hand the embedded `dist/` filesystem to the controller package
	// before any HTML-serving controller is constructed. Phase 8
	// cutover: every HTML route reads from internal/web/dist/ instead of
	// rendering a legacy template.
	controller.SetDistFS(distFS)

	g := engine.Group(basePath)

	s.index = controller.NewIndexController(g)
	s.panel = controller.NewXUIController(g)
	g.GET("/panel/api/openapi.json", controller.ServeOpenAPISpec)
	g.GET("/manifest.webmanifest", controller.ServePWAManifest)
	g.GET("/sw.js", controller.ServePWAServiceWorker)
	g.POST("/api/payment/webhook", controller.HandlePublicPaymentWebhook)
	g.GET("/api/checkout/info", controller.HandlePublicCheckoutInfo)
	g.GET("/dns-query/:token", controller.HandlePublicDoH)
	g.POST("/dns-query/:token", controller.HandlePublicDoH)
	g.GET("/dns-ddns/:token", controller.HandlePublicDDNS)
	// Phase D customer portal stays outside the operator panel session boundary.
	controller.NewCustomerPortalController(g)
	g.POST("/api/checkout/order", controller.HandlePublicCheckoutOrder)
	g.GET("/api/checkout/status", controller.HandlePublicCheckoutStatus)
	g.GET("/api/reseller-signup/info", controller.HandlePublicResellerSignupInfo)
	g.POST("/api/reseller-signup/register", controller.HandlePublicResellerSignup)
	g.GET("/api/reseller-deposit/info", controller.HandlePublicResellerDepositInfo)
	g.POST("/api/reseller-deposit/order", controller.HandlePublicResellerDepositOrder)
	g.GET("/api/reseller-deposit/status", controller.HandlePublicResellerDepositStatus)
	// Anonymous public pages: SPA shells without the /panel login gate.
	g.GET("/panel/checkout", controller.PublicPanelSPA)
	g.GET("/panel/portal", controller.PublicPanelSPA)
	g.GET("/panel/reseller-signup", controller.PublicPanelSPA)
	g.GET("/panel/reseller-deposit", controller.PublicPanelSPA)
	s.api = controller.NewAPIController(g)
	// Agents authenticate with their own one-time/rotating credentials and are
	// deliberately outside browser session and CSRF middleware. The endpoint is
	// outbound-only from the node; legacy node polling remains untouched.
	controller.NewFleetAgentController(g)

	// Initialize WebSocket hub
	s.wsHub = websocket.NewHub()
	go s.wsHub.Run()

	// Initialize WebSocket controller — service owns per-connection pumps,
	// controller is HTTP-layer only (auth + upgrade).
	s.ws = controller.NewWebSocketController(panel.NewWebSocketService(s.wsHub))
	// Register WebSocket route with basePath (g already has basePath prefix)
	g.GET("/ws", s.ws.HandleWebSocket)

	// Chrome DevTools endpoint for debugging web apps
	engine.GET("/.well-known/appspecific/com.chrome.devtools.json", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{})
	})

	// Add a catch-all route to handle undefined paths and return 404
	engine.NoRoute(func(c *gin.Context) {
		c.AbortWithStatus(http.StatusNotFound)
	})

	return engine, nil
}

func scheduleXrayTrafficJob(c *cron.Cron) error {
	_, err := c.AddJob("@every 5s", job.SharedXrayTrafficJob())
	return err
}

// startTask schedules background jobs (Xray checks, traffic jobs, cron
// jobs) which the panel relies on for periodic maintenance and monitoring.
func (s *Server) startTask(restartXray bool) {
	if settings, err := s.settingService.GetAllSetting(); err != nil {
		logger.Warning("load panel restart schedule failed:", err)
	} else if err := s.SyncPanelRestartSchedule(settings.PanelAutoRestartEnable, settings.PanelAutoRestartCron); err != nil {
		logger.Warning("configure panel restart schedule failed:", err)
	}
	if restartXray {
		err := s.xrayService.RestartXray(true)
		if err != nil {
			logger.Warning("start xray failed:", err)
		}
	}
	// Cloudflare named-tunnel connectors run locally beside Xray. Reconcile
	// after the initial core start, then keep their process/health evidence
	// current without ever exposing a panel listener to the connector.
	if err := service.ReconcilePanelManagedCloudflareTunnels(); err != nil {
		logger.Warning("reconcile Cloudflare Tunnel connectors failed:", err)
	}
	s.cron.AddFunc("@every 10s", func() {
		if err := service.ReconcilePanelManagedCloudflareTunnels(); err != nil {
			logger.Warning("reconcile Cloudflare Tunnel connectors failed:", err)
		}
	})

	// Check whether xray is running every second
	s.cron.AddJob("@every 1s", job.NewCheckXrayRunningJob())

	// Check if xray needs to be restarted every 30 seconds
	s.cron.AddFunc("@every 30s", func() {
		if s.xrayService.IsNeedRestartAndSetFalse() {
			err := s.xrayService.RestartXray(false)
			if err != nil {
				logger.Error("restart xray failed:", err)
			}
		}
	})

	// Register synchronously: @every 5s already delays the first tick, and
	// a detached registration goroutine can attach to a replacement cron
	// after a rapid panel restart.
	if err := scheduleXrayTrafficJob(s.cron); err != nil {
		logger.Warning("schedule Xray traffic collection failed:", err)
	}

	// Reconcile mtproto (mtg) sidecars and scrape their traffic
	mtJob := job.NewMtprotoJob()
	s.cron.AddJob("@every 10s", mtJob)
	go mtJob.Run()

	// Reconcile native AmneziaWG interfaces independently of Xray. Traffic
	// enters the injected local SOCKS inbound, so the existing Xray traffic
	// sampler continues to account it per client.
	awgJob := job.NewAmneziaWGJob()
	s.cron.AddJob("@every 10s", awgJob)
	go awgJob.Run()

	tuicJob := job.NewTuicJob()
	s.cron.AddJob("@every 10s", tuicJob)
	go tuicJob.Run()

	// Reconcile openvpn daemons and scrape their per-client traffic
	ovpnJob := job.NewOpenvpnJob()
	s.cron.AddJob("@every 10s", ovpnJob)
	go ovpnJob.Run()

	// Reconcile the single global strongSwan/xl2tpd L2TP/IPsec daemon group
	l2tpJob := job.NewL2TPJob()
	s.cron.AddJob("@every 10s", l2tpJob)
	go l2tpJob.Run()

	// Reconcile the local SSTP and legacy PPTP PPP daemons.
	pppVPNJob := job.NewPPPVPNJob()
	s.cron.AddJob("@every 5s", pppVPNJob)
	go pppVPNJob.Run()

	// AnyTLS, Naive and ShadowTLS are served by the bundled sing-box sidecar.
	// The job owns both lifecycle reconciliation and its journaled accounting.
	nativeSidecarJob := job.SharedNativeSidecarJob()
	s.cron.AddJob("@every 5s", nativeSidecarJob)
	go nativeSidecarJob.Run()

	// check client ips from log file every 10 sec
	s.cron.AddJob("@every 10s", job.NewCheckClientIpJob())

	s.cron.AddJob("@every 5s", job.NewNodeHeartbeatJob())

	s.cron.AddJob("@every 5s", job.NewNodeTrafficSyncJob())

	// Outbound subscription auto-refresh (respects per-sub updateInterval)
	s.cron.AddJob("@every 5m", job.NewOutboundSubscriptionJob())
	// Rule-set catalogs are cached data, refreshed independently of Xray so a
	// transient remote outage never rewrites a running configuration.
	s.cron.AddFunc("@every 5m", func() {
		if err := (service.RuleSetCatalogService{}).RefreshDue(time.Now()); err != nil {
			logger.Warning("refresh rule-set catalogs failed:", err)
		}
	})
	s.cron.AddJob("@every 30s", job.NewOutboundWatchdogJob())
	// Smart Direct checks existing WireGuard-routed inbounds every 15 minutes.
	// It is read-only by default; only an explicit same-location group may move
	// its running balancer to a country-verified backup. It never changes
	// WireGuard interfaces or user tunnels.
	s.cron.AddJob("@every 5m", job.NewDirectAccessJob())

	// check client ips from log file every day
	s.cron.AddJob("@daily", job.NewClearLogsJob())
	s.cron.AddJob("@daily", job.NewCertRenewJob())
	s.cron.AddJob("@every 15m", job.NewCloudBackupJob())
	s.cron.AddJob("@hourly", job.NewWarpIpJob())

	// Reseller quota/expiry in-panel notifications (once per episode)
	s.cron.AddJob("@every 10m", job.NewResellerNotifyJob())

	// Paid customer orders are claimed durably before provisioning. Ambiguous
	// runtime/database outcomes deliberately remain for operator reconciliation
	// instead of being retried as a duplicate client creation.
	s.cron.AddFunc("@every 30s", func() {
		if err := (service.ShopProductService{}).ProcessDueFulfillments(20); err != nil {
			logger.Warning("process shop fulfillments failed:", err)
		}
	})

	// Customer notification delivery is a durable, bounded outbox. It remains
	// dormant until an administrator configures one of the fixed channel adapters
	// and a customer verifies an endpoint.
	s.cron.AddFunc("@every 30s", func() {
		if err := (service.NotifierService{}).ProcessDue(50); err != nil {
			logger.Warning("process customer notifications failed:", err)
		}
	})

	// Durable, signed webhook deliveries. This worker only handles events an
	// administrator explicitly subscribed to; it does no outbound work on a
	// default/upgrade installation.
	s.cron.AddFunc("@every 30s", func() {
		if err := (service.WebhookService{}).ProcessDue(50); err != nil {
			logger.Warning("process webhook deliveries failed:", err)
		}
	})

	// Inbound traffic reset jobs
	// Run every hour
	s.cron.AddJob("@hourly", job.NewPeriodicTrafficResetJob("hourly"))
	// Run once a day, midnight
	s.cron.AddJob("@daily", job.NewPeriodicTrafficResetJob("daily"))
	// Run once a week, midnight between Sat/Sun
	s.cron.AddJob("@weekly", job.NewPeriodicTrafficResetJob("weekly"))
	// Run once a month, midnight, first of month
	s.cron.AddJob("@monthly", job.NewPeriodicTrafficResetJob("monthly"))
	// Expire delayed-start clients that never activated before their deadline
	s.cron.AddJob("@every 1m", job.NewActivateBeforeJob())

	// LDAP sync scheduling
	if ldapEnabled, _ := s.settingService.GetLdapEnable(); ldapEnabled {
		runtime, err := s.settingService.GetLdapSyncCron()
		if err != nil || runtime == "" {
			runtime = "@every 1m"
		}
		j := job.NewLdapSyncJob()
		// job has zero-value services with method receivers that read settings on demand
		s.cron.AddJob(runtime, j)
	}

	// Make a traffic condition every day, 8:30
	var entry cron.EntryID
	isTgbotenabled, err := s.settingService.GetTgbotEnabled()
	isDiscordEnabled, _ := s.settingService.GetDiscordEnable()
	if (err == nil && isTgbotenabled) || isDiscordEnabled {
		runtime, err := s.settingService.GetTgbotRuntime()
		if err != nil {
			logger.Warningf("Add NewStatsNotifyJob: failed to load runtime: %v; using default @daily", err)
			runtime = "@daily"
		} else if strings.TrimSpace(runtime) == "" {
			logger.Warning("Add NewStatsNotifyJob runtime is empty, using default @daily")
			runtime = "@daily"
		}
		logger.Infof("Tg notify enabled,run at %s", runtime)
		_, err = s.cron.AddJob(runtime, job.NewStatsNotifyJob())
		if err != nil {
			logger.Warningf("Add NewStatsNotifyJob: failed to schedule runtime %q: %v", runtime, err)
			return
		}

		// check for Telegram bot callback query hash storage reset
		s.cron.AddJob("@every 2m", job.NewCheckHashStorageJob())

		// Check CPU load and alarm to TgBot if threshold passes
		cpuThreshold, err := s.settingService.GetTgCpu()
		if (err == nil) && (cpuThreshold > 0) {
			s.cron.AddJob("@every 10s", job.NewCheckCpuJob())
		}
	} else {
		s.cron.Remove(entry)
	}
}

// Start initializes and starts the web server with configured settings, routes, and background jobs.
func (s *Server) Start() (err error) {
	return s.start(true, true)
}

func (s *Server) StartPanelOnly() (err error) {
	return s.start(false, true)
}

func (s *Server) start(restartXray bool, startTgBot bool) (err error) {
	// This is an anonymous function, no function name
	defer func() {
		if err != nil {
			s.Stop()
		}
	}()

	loc, err := s.settingService.GetTimeLocation()
	if err != nil {
		return err
	}
	service.StartTrafficWriter()

	// WithChain(Recover) keeps a panicking background job from taking the
	// whole panel down: cron runs jobs on their own goroutines, so without
	// the recover wrapper any panic in a job is an unrecoverable process
	// crash (and, with jobs scheduled every 1-10s, a crash loop).
	s.cron = cron.New(cron.WithLocation(loc), cron.WithSeconds(), cron.WithChain(cron.Recover(cronLogger{})))
	s.cron.Start()

	// Wire the inbound-runtime manager once so InboundService can route
	// add/update/delete to either the local xray or a remote node panel.
	// The closures bridge into XrayService (which owns the running xray
	// process state) without forcing the runtime package to import service.
	runtime.SetManager(runtime.NewManager(runtime.LocalDeps{
		APIPort:         func() int { return s.xrayService.GetXrayAPIPort() },
		SetNeedRestart:  func() { s.xrayService.SetToNeedRestart() },
		DaemonRelayPort: func(tag string) int { return s.xrayService.DaemonRelayPort(tag) },
	}))

	engine, err := s.initRouter()
	if err != nil {
		return err
	}

	certFile, err := s.settingService.GetCertFile()
	if err != nil {
		return err
	}
	keyFile, err := s.settingService.GetKeyFile()
	if err != nil {
		return err
	}
	listen, err := s.settingService.GetListen()
	if err != nil {
		return err
	}
	port, err := s.settingService.GetPort()
	if err != nil {
		return err
	}
	listenAddr := net.JoinHostPort(listen, strconv.Itoa(port))
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return err
	}
	if certFile != "" || keyFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err == nil {
			c := &tls.Config{
				Certificates: []tls.Certificate{cert},
			}
			listener = network.NewAutoHttpsListener(listener)
			listener = tls.NewListener(listener, c)
			logger.Info("Web server running HTTPS on", listener.Addr())
		} else {
			logger.Error("Error loading certificates:", err)
			logger.Info("Web server running HTTP on", listener.Addr())
		}
	} else {
		logger.Info("Web server running HTTP on", listener.Addr())
	}
	s.listener = listener

	s.httpServer = &http.Server{
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		s.httpServer.Serve(listener)
	}()

	s.startTask(restartXray)
	if err := service.StartSmartDnsFromSettings(); err != nil {
		logger.Warning("smart dns startup failed:", err)
	}

	if startTgBot {
		isTgbotenabled, err := s.settingService.GetTgbotEnabled()
		if (err == nil) && (isTgbotenabled) {
			tgBot := s.tgbotService.NewTgbot()
			tgBot.Start(i18nFS)
		}
	}

	return nil
}

// Stop gracefully shuts down the web server, stops Xray, cron jobs, and Telegram bot.
func (s *Server) Stop() error {
	return s.stop(true, true)
}

func (s *Server) StopPanelOnly() error {
	return s.stop(false, true)
}

func (s *Server) stop(stopXray bool, stopTgBot bool) error {
	s.cancel()
	var err1 error
	var err2 error
	if s.cron != nil {
		<-s.cron.Stop().Done()
	}
	if stopXray {
		// Prevent new Cloudflare-originated sessions while the local core is
		// being stopped. The supervisor owns only outbound cloudflared children;
		// it never changes firewall or DNS state on shutdown.
		service.StopPanelManagedCloudflareTunnels()
		// Capture a final best-effort Xray batch while the core and traffic
		// writer are still alive. Active connections can transfer more bytes
		// until the core actually stops; this is not a lossless barrier.
		if err := job.SharedXrayTrafficJob().FlushBeforeStop(); err != nil {
			logger.Warning("persist final Xray traffic on shutdown failed:", err)
			err2 = common.Combine(err2, err)
		}
		if err := job.NewTuicJob().StopAndFlushTraffic(); err != nil {
			logger.Warning("persist final TUIC traffic on shutdown failed:", err)
			err2 = common.Combine(err2, err)
		}
		if err := job.SharedNativeSidecarJob().FlushBeforeStop(); err != nil {
			logger.Warning("persist final native sidecar traffic on shutdown failed:", err)
			err2 = common.Combine(err2, err)
		}
		if err := s.xrayService.StopXray(); err != nil && !strings.Contains(err.Error(), "xray is not running") {
			err2 = common.Combine(err2, err)
		}
		mtproto.GetManager().StopAll()
		amneziawgnet.GetManager().StopAll()
		openvpn.GetManager().StopAll()
		l2tp.GetManager().StopAll()
		pppvpn.GetManager().StopAll()
		smartdns.DefaultManager.Stop()
	}
	if err := service.PersistSystemMetrics(); err != nil {
		logger.Warning("persist system metrics on shutdown failed:", err)
	}
	if stopXray {
		service.StopTrafficWriter()
	}
	if stopTgBot && s.tgbotService.IsRunning() {
		s.tgbotService.Stop()
	}
	// Gracefully stop WebSocket hub
	if s.wsHub != nil {
		s.wsHub.Stop()
	}
	if s.httpServer != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		err1 = s.httpServer.Shutdown(shutdownCtx)
	}
	if s.listener != nil {
		err1 = common.Combine(err1, s.listener.Close())
	}
	return common.Combine(err1, err2)
}

// GetCtx returns the server's context for cancellation and deadline management.
func (s *Server) GetCtx() context.Context {
	return s.ctx
}

// GetCron returns the server's cron scheduler instance.
func (s *Server) GetCron() *cron.Cron {
	return s.cron
}

// SyncPanelRestartSchedule applies the saved panel auto-restart configuration
// to the running scheduler without requiring a separate panel restart.
func (s *Server) SyncPanelRestartSchedule(enabled bool, expression string) error {
	return s.panelRestartScheduler.Configure(s.cron, enabled, expression)
}

// GetWSHub returns the WebSocket hub instance.
func (s *Server) GetWSHub() any {
	return s.wsHub
}

func (s *Server) RestartXray() error {
	return s.xrayService.RestartXray(true)
}
