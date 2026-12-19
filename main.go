// Package main is the entry point for the PHOENIX web panel application.
// It initializes the database, web server, and handles command-line operations for managing the panel.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	_ "unsafe"

	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/fleetagent"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/openvpn"
	"github.com/Dark-Sky07/phoenix/internal/sub"
	"github.com/Dark-Sky07/phoenix/internal/util/crypto"
	"github.com/Dark-Sky07/phoenix/internal/util/sys"
	"github.com/Dark-Sky07/phoenix/internal/web"
	"github.com/Dark-Sky07/phoenix/internal/web/global"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/service/panel"
	"github.com/Dark-Sky07/phoenix/internal/web/service/tgbot"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"github.com/joho/godotenv"
	"github.com/op/go-logging"
)

// ensurePhoenixCLI guarantees that `/usr/bin/phoenix` (and `/usr/bin/x-ui`) is
// installed and executable on Linux whenever the panel starts as root. This
// ensures that even an in-panel 1-click update from an older release makes the
// `phoenix` CLI menu command immediately available in SSH.
func ensurePhoenixCLI() {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return
	}
	candidates := []string{"/usr/local/x-ui/x-ui.sh"}
	if exe, err := os.Executable(); err == nil {
		candidates = append([]string{filepath.Join(filepath.Dir(exe), "x-ui.sh")}, candidates...)
	}
	candidates = append(candidates, "/usr/bin/x-ui")
	var scriptBytes []byte
	for _, src := range candidates {
		if b, err := os.ReadFile(src); err == nil && len(b) > 0 {
			scriptBytes = b
			break
		}
	}
	if len(scriptBytes) == 0 {
		return
	}
	for _, dst := range []string{"/usr/bin/phoenix", "/usr/bin/x-ui"} {
		if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, scriptBytes) {
			_ = os.Chmod(dst, 0o755)
			continue
		}
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, scriptBytes, 0o755); err == nil {
			_ = os.Rename(tmp, dst)
		}
	}
}

// runWebServer initializes and starts the web server for the PHOENIX panel.
func runWebServer() {
	log.Printf("Starting %v %v", config.GetName(), config.GetVersion())
	ensurePhoenixCLI()

	switch config.GetLogLevel() {
	case config.Debug:
		logger.InitLogger(logging.DEBUG)
	case config.Info:
		logger.InitLogger(logging.INFO)
	case config.Notice:
		logger.InitLogger(logging.NOTICE)
	case config.Warning:
		logger.InitLogger(logging.WARNING)
	case config.Error:
		logger.InitLogger(logging.ERROR)
	default:
		log.Fatalf("Unknown log level: %v", config.GetLogLevel())
	}

	godotenv.Load()

	err := database.InitDB(config.GetDBPath())
	if err != nil {
		log.Fatalf("Error initializing database: %v", err)
	}
	// A persisted connector observation cannot prove that cloudflared survived
	// this panel restart. Reset it before subscription HTTP routes are exposed;
	// strict Cloudflare profiles remain fail-closed until this process observes
	// a newly registered edge connection.
	if err := service.ResetPanelCloudflareTunnelRuntimeStatus(); err != nil {
		log.Printf("Reset Cloudflare Tunnel runtime status: %v", err)
	}
	// Fail before declaring the panel service ready when a previous/manual
	// installation left an incompatible core in the managed bin directory.
	// Without this check the HTTP panel stays active while Xray exits before
	// binding its local API, which makes reinstall verification opaque.
	if err := xray.ValidateBinary(); err != nil {
		// The installed unit treats 23 as non-restartable. Repeatedly restarting
		// a panel with a known-bad managed core only hides the diagnostic and
		// recreates the same stale-runtime failure.
		log.Printf("Managed Xray runtime is not usable: %v", err)
		os.Exit(23)
	}

	var server *web.Server
	server = web.NewServer()
	global.SetWebServer(server)
	err = server.Start()
	if err != nil {
		log.Fatalf("Error starting web server: %v", err)
		return
	}

	var subServer *sub.Server
	sub.SetDistFS(web.EmbeddedDist())
	service.RegisterSubLinkProvider(sub.NewLinkProvider())
	subServer = sub.NewServer()
	global.SetSubServer(subServer)
	err = subServer.Start()
	if err != nil {
		log.Fatalf("Error starting sub server: %v", err)
		return
	}

	sigCh := make(chan os.Signal, 1)
	// Trap shutdown signals
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGTERM, sys.SIGUSR1, os.Interrupt)
	global.SetRestartHook(func() {
		select {
		case sigCh <- syscall.SIGHUP:
		default:
		}
	})
	for {
		sig := <-sigCh

		switch sig {
		case syscall.SIGHUP:
			logger.Info("Received SIGHUP signal. Restarting servers...")

			err := server.StopPanelOnly()
			if err != nil {
				logger.Debug("Error stopping web server:", err)
			}
			err = subServer.Stop()
			if err != nil {
				logger.Debug("Error stopping sub server:", err)
			}

			server = web.NewServer()
			global.SetWebServer(server)
			err = server.StartPanelOnly()
			if err != nil {
				log.Fatalf("Error restarting web server: %v", err)
				return
			}
			log.Println("Web server restarted successfully.")

			sub.SetDistFS(web.EmbeddedDist())
			subServer = sub.NewServer()
			global.SetSubServer(subServer)
			err = subServer.Start()
			if err != nil {
				log.Fatalf("Error restarting sub server: %v", err)
				return
			}
			log.Println("Sub server restarted successfully.")
		case sys.SIGUSR1:
			logger.Info("Received USR1 signal, restarting xray-core...")
			err := server.RestartXray()
			if err != nil {
				logger.Error("Failed to restart xray-core:", err)
			}

		default:
			// --- FIX FOR TELEGRAM BOT CONFLICT (409) on full shutdown ---
			tgbot.StopBot()
			// ------------------------------------------------------------

			server.Stop()
			subServer.Stop()
			log.Println("Shutting down servers.")
			return
		}
	}
}

// resetSetting resets all panel settings to their default values.
func resetSetting() error {
	err := database.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Failed to initialize database:", err)
		return err
	}

	settingService := service.SettingService{}
	err = settingService.ResetSettings()
	if err != nil {
		fmt.Println("Failed to reset settings:", err)
		return err
	} else {
		fmt.Println("Settings successfully reset.")
	}
	return nil
}

// showSetting displays the current panel settings if show is true.
func showSetting(show bool) {
	if show {
		settingService := service.SettingService{}
		port, err := settingService.GetPort()
		if err != nil {
			fmt.Println("get current port failed, error info:", err)
		}

		webBasePath, err := settingService.GetBasePath()
		if err != nil {
			fmt.Println("get webBasePath failed, error info:", err)
		}

		certFile, err := settingService.GetCertFile()
		if err != nil {
			fmt.Println("get cert file failed, error info:", err)
		}
		keyFile, err := settingService.GetKeyFile()
		if err != nil {
			fmt.Println("get key file failed, error info:", err)
		}

		userService := panel.UserService{}
		userModel, err := userService.GetFirstUser()
		hasUser := err == nil && userModel != nil && userModel.Username != "" && userModel.Password != ""
		if err != nil && !database.IsNotFound(err) {
			fmt.Println("get current user info failed, error info:", err)
		}
		if !hasUser {
			fmt.Println("current panel has no administrator yet")
		}

		fmt.Println("current panel settings as follows:")
		if certFile == "" || keyFile == "" {
			fmt.Println("Warning: Panel is not secure with SSL")
		} else {
			fmt.Println("Panel is secure with SSL")
		}

		hasDefaultCredential := hasUser && userModel.Username == "admin" && crypto.CheckPasswordHash(userModel.Password, "admin")

		fmt.Println("hasUser:", hasUser)
		fmt.Println("hasDefaultCredential:", hasDefaultCredential)
		fmt.Println("port:", port)
		fmt.Println("webBasePath:", webBasePath)
	}
}

// updateTgbotEnableSts enables or disables the Telegram bot notifications based on the status parameter.
func updateTgbotEnableSts(status bool) {
	settingService := service.SettingService{}
	currentTgSts, err := settingService.GetTgbotEnabled()
	if err != nil {
		fmt.Println(err)
		return
	}
	logger.Infof("current enabletgbot status[%v],need update to status[%v]", currentTgSts, status)
	if currentTgSts != status {
		err := settingService.SetTgbotEnabled(status)
		if err != nil {
			fmt.Println(err)
			return
		} else {
			logger.Infof("SetTgbotEnabled[%v] success", status)
		}
	}
}

// updateTgbotSetting updates Telegram bot settings including token, chat ID, and runtime schedule.
func updateTgbotSetting(tgBotToken string, tgBotChatid string, tgBotRuntime string) {
	err := database.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Error initializing database:", err)
		return
	}

	settingService := service.SettingService{}

	if tgBotToken != "" {
		err := settingService.SetTgBotToken(tgBotToken)
		if err != nil {
			fmt.Printf("Error setting Telegram bot token: %v\n", err)
			return
		}
		logger.Info("Successfully updated Telegram bot token.")
	}

	if tgBotRuntime != "" {
		err := settingService.SetTgbotRuntime(tgBotRuntime)
		if err != nil {
			fmt.Printf("Error setting Telegram bot runtime: %v\n", err)
			return
		}
		logger.Infof("Successfully updated Telegram bot runtime to [%s].", tgBotRuntime)
	}

	if tgBotChatid != "" {
		err := settingService.SetTgBotChatId(tgBotChatid)
		if err != nil {
			fmt.Printf("Error setting Telegram bot chat ID: %v\n", err)
			return
		}
		logger.Info("Successfully updated Telegram bot chat ID.")
	}
}

// updateSetting updates various panel settings including port, credentials, base path, listen IP, and two-factor authentication.
func updateSetting(port int, username string, password string, webBasePath string, listenIP string, resetTwoFactor bool) error {
	err := database.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("Database initialization failed:", err)
		return err
	}

	settingService := service.SettingService{}
	userService := panel.UserService{}

	if port > 0 {
		err := settingService.SetPort(port)
		if err != nil {
			fmt.Println("Failed to set port:", err)
		} else {
			fmt.Printf("Port set successfully: %v\n", port)
		}
	}

	if username != "" || password != "" {
		err := userService.UpdateFirstUser(username, password)
		if err != nil {
			fmt.Println("Failed to update username and password:", err)
		} else {
			fmt.Println("Username and password updated successfully")
		}
	}

	if webBasePath != "" {
		err := settingService.SetBasePath(webBasePath)
		if err != nil {
			fmt.Println("Failed to set base URI path:", err)
		} else {
			fmt.Println("Base URI path set successfully")
		}
	}

	if resetTwoFactor {
		err := settingService.SetTwoFactorEnable(false)

		if err != nil {
			fmt.Println("Failed to reset two-factor authentication:", err)
		} else {
			settingService.SetTwoFactorToken("")
			fmt.Println("Two-factor authentication reset successfully")
		}
	}

	if listenIP != "" {
		err := settingService.SetListen(listenIP)
		if err != nil {
			fmt.Println("Failed to set listen IP:", err)
		} else {
			fmt.Printf("listen %v set successfully", listenIP)
		}
	}

	return nil
}

// updateCert updates the SSL certificate files for the panel.
func updateCert(publicKey string, privateKey string) {
	err := database.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println(err)
		return
	}

	if (privateKey != "" && publicKey != "") || (privateKey == "" && publicKey == "") {
		settingService := service.SettingService{}
		err = settingService.SetCertFile(publicKey)
		if err != nil {
			fmt.Println("set certificate public key failed:", err)
		} else {
			fmt.Println("set certificate public key success")
		}

		err = settingService.SetKeyFile(privateKey)
		if err != nil {
			fmt.Println("set certificate private key failed:", err)
		} else {
			fmt.Println("set certificate private key success")
		}

		err = settingService.SetSubCertFile(publicKey)
		if err != nil {
			fmt.Println("set certificate for subscription public key failed:", err)
		} else {
			fmt.Println("set certificate for subscription public key success")
		}

		err = settingService.SetSubKeyFile(privateKey)
		if err != nil {
			fmt.Println("set certificate for subscription private key failed:", err)
		} else {
			fmt.Println("set certificate for subscription private key success")
		}
	} else {
		fmt.Println("both public and private key should be entered.")
	}
}

// GetCertificate displays the current SSL certificate settings if getCert is true.
func GetCertificate(getCert bool) {
	if getCert {
		settingService := service.SettingService{}
		certFile, err := settingService.GetCertFile()
		if err != nil {
			fmt.Println("get cert file failed, error info:", err)
		}
		keyFile, err := settingService.GetKeyFile()
		if err != nil {
			fmt.Println("get key file failed, error info:", err)
		}

		fmt.Println("cert:", certFile)
		fmt.Println("key:", keyFile)
	}
}

// GetListenIP displays the current panel listen IP address if getListen is true.
func GetListenIP(getListen bool) {
	if getListen {

		settingService := service.SettingService{}
		ListenIP, err := settingService.GetListen()
		if err != nil {
			log.Printf("Failed to retrieve listen IP: %v", err)
			return
		}

		fmt.Println("listenIP:", ListenIP)
	}
}

func GetApiToken(getApiToken bool) {
	if !getApiToken {
		return
	}
	err := database.InitDB(config.GetDBPath())
	if err != nil {
		fmt.Println("open database failed, error info:", err)
		return
	}
	apiTokenService := panel.ApiTokenService{}
	tokens, err := apiTokenService.List()
	if err != nil {
		fmt.Println("get apiToken failed, error info:", err)
		return
	}
	if len(tokens) > 0 {
		fmt.Printf("There are %d API token(s) configured. Existing tokens cannot be retrieved in plaintext because only hashes are stored.\n", len(tokens))
		fmt.Println("If you have lost your token, you can manage and generate new tokens through the Panel UI (Settings -> API Tokens).")

		// Create a new fallback token so the CLI is still useful without the UI
		fallbackName := fmt.Sprintf("cli-fallback-%d", time.Now().Unix())
		created, err := apiTokenService.Create(fallbackName)
		if err != nil {
			fmt.Println("Failed to create a fallback API token:", err)
			return
		}
		fmt.Println("\nA new fallback token has been generated for your convenience:")
		fmt.Println("apiToken:", created.Token)
		return
	}
	created, err := apiTokenService.Create("install")
	if err != nil {
		fmt.Println("create apiToken failed, error info:", err)
		return
	}
	fmt.Println("apiToken:", created.Token)
}

// checkMigrationQuiescence refuses a copy when accounting state is still in
// flight. Poll markers live in the source database; hook evidence is local to
// the panel being migrated. Both must be settled before a point-in-time copy.
func checkMigrationQuiescence(srcPath string) error {
	if err := database.SourceMigrationQuiescence(srcPath); err != nil {
		return err
	}
	if err := openvpn.CheckSessionEvidenceIncidents(); err != nil {
		return fmt.Errorf("unresolved OpenVPN session evidence: %w", err)
	}
	pending, err := openvpn.PendingSessionEvidence()
	if err != nil {
		return fmt.Errorf("inspect pending OpenVPN evidence: %w", err)
	}
	if pending > 0 {
		return fmt.Errorf("source has %d OpenVPN session(s) without final usage evidence; reconcile before migrating", pending)
	}
	return nil
}

// migrateDb performs database migration operations for the PHOENIX panel.
func migrateDb() {
	inboundService := service.InboundService{}

	err := database.InitDB(config.GetDBPath())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Start migrating database...")
	if err := inboundService.MigrateDB(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Migration done!")
}

// loadServiceEnvFile loads the systemd EnvironmentFile so CLI subcommands like
// "x-ui setting" hit the same database backend as the panel. godotenv.Load does
// not override variables already in the environment, so it is a no-op for the
// systemd-managed service.
func loadServiceEnvFile() {
	for _, path := range config.GetEnvFilePaths() {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := godotenv.Load(path); err != nil {
			log.Printf("warning: failed to load env file %s: %v", path, err)
		}
		return
	}
}

// runFleetAgent starts the outbound-only Phase C node agent. It deliberately
// does not initialize this host's panel database or Xray: the agent's narrow
// job is to reconcile authenticated fleet state through fixed local adapters.
func runFleetAgent(panelURL, bootstrapToken, statePath, tunnelDir, cloudflaredPath, certSHA256, updateArchitecture string, interval time.Duration, allowHTTP, once bool) error {
	// The agent updater deliberately has no CLI path override. Only the
	// installer-owned binary can opt in, so a panel response never chooses what
	// local program is replaced.
	updateBinary := ""
	if os.Geteuid() == 0 {
		if executable, err := os.Executable(); err == nil {
			if resolved, err := filepath.EvalSymlinks(executable); err == nil && resolved == "/usr/local/bin/x-ui" {
				updateBinary = resolved
			}
		}
	}
	agent, err := fleetagent.New(fleetagent.Config{
		PanelURL: panelURL, BootstrapToken: bootstrapToken, StatePath: statePath,
		TunnelDir: tunnelDir, CloudflaredPath: cloudflaredPath,
		PollInterval: interval, CertSHA256: certSHA256, AllowHTTP: allowHTTP, Once: once,
		UpdateBinaryPath: updateBinary, UpdateArchitecture: updateArchitecture,
	})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return agent.Run(ctx)
}

// main is the entry point of the PHOENIX application.
// It parses command-line arguments to run the web server, migrate database, or update settings.
func main() {
	loadServiceEnvFile()

	if len(os.Args) < 2 {
		runWebServer()
		return
	}

	var showVersion bool
	flag.BoolVar(&showVersion, "v", false, "show version")

	runCmd := flag.NewFlagSet("run", flag.ExitOnError)

	agentCmd := flag.NewFlagSet("agent", flag.ExitOnError)
	var agentPanelURL string
	var agentBootstrapToken string
	var agentStatePath string
	var agentTunnelDir string
	var agentCloudflaredPath string
	var agentCertSHA256 string
	var agentUpdateArchitecture string
	var agentPollInterval time.Duration
	var agentAllowHTTP bool
	var agentOnce bool
	agentCmd.StringVar(&agentPanelURL, "panel", "", "Central panel base URL (HTTPS)")
	agentCmd.StringVar(&agentBootstrapToken, "bootstrap-token", "", "One-time fleet enrollment token (not stored in the state file)")
	agentCmd.StringVar(&agentStatePath, "state", "/etc/x-ui/phoenix-agent.json", "Owner-only agent state file")
	agentCmd.StringVar(&agentTunnelDir, "tunnel-dir", "/etc/x-ui/managed-tunnels", "Owner-only managed tunnel configuration directory")
	agentCmd.StringVar(&agentCloudflaredPath, "cloudflared-path", "", "Absolute path to the locally installed cloudflared executable")
	agentCmd.StringVar(&agentCertSHA256, "cert-sha256", "", "Optional base64 SHA-256 pin for the central panel TLS certificate")
	agentCmd.StringVar(&agentUpdateArchitecture, "update-arch", "", "Locally pinned official update architecture (installer-only; armv5, armv6, or armv7 when needed)")
	agentCmd.DurationVar(&agentPollInterval, "interval", 15*time.Second, "Control-plane polling interval (5s-5m)")
	agentCmd.BoolVar(&agentAllowHTTP, "allow-http", false, "Allow HTTP only for a trusted development network")
	agentCmd.BoolVar(&agentOnce, "once", false, "Enroll or check in once, then exit (for a reviewed local bootstrap)")

	migrateDbCmd := flag.NewFlagSet("migrate-db", flag.ExitOnError)
	var migrateDsn string
	var migrateSrc string
	var migrateDump string
	var migrateRestore string
	var migrateOut string
	migrateDbCmd.StringVar(&migrateDsn, "dsn", "", "Destination PostgreSQL DSN (postgres://user:pass@host:port/db?sslmode=disable)")
	migrateDbCmd.StringVar(&migrateSrc, "src", "", "Source SQLite file (defaults to the configured x-ui.db)")
	migrateDbCmd.StringVar(&migrateDump, "dump", "", "Write a portable SQL text dump of --src to this file (.db -> .dump)")
	migrateDbCmd.StringVar(&migrateRestore, "restore", "", "Rebuild a SQLite database from this SQL text dump (.dump -> .db); requires --out")
	migrateDbCmd.StringVar(&migrateOut, "out", "", "Destination SQLite file for --restore (must not already exist)")

	settingCmd := flag.NewFlagSet("setting", flag.ExitOnError)
	var port int
	var username string
	var password string
	var webBasePath string
	var listenIP string
	var getListen bool
	var webCertFile string
	var webKeyFile string
	var tgbottoken string
	var tgbotchatid string
	var enabletgbot bool
	var tgbotRuntime string
	var reset bool
	var show bool
	var getCert bool
	var getApiToken bool
	var resetTwoFactor bool
	settingCmd.BoolVar(&reset, "reset", false, "Reset all settings")
	settingCmd.BoolVar(&show, "show", false, "Display current settings")
	settingCmd.IntVar(&port, "port", 0, "Set panel port number")
	settingCmd.StringVar(&username, "username", "", "Set login username")
	settingCmd.StringVar(&password, "password", "", "Set login password")
	settingCmd.StringVar(&webBasePath, "webBasePath", "", "Set base path for Panel")
	settingCmd.StringVar(&listenIP, "listenIP", "", "set panel listenIP IP")
	settingCmd.BoolVar(&resetTwoFactor, "resetTwoFactor", false, "Reset two-factor authentication settings")
	settingCmd.BoolVar(&getListen, "getListen", false, "Display current panel listenIP IP")
	settingCmd.BoolVar(&getCert, "getCert", false, "Display current certificate settings")
	settingCmd.BoolVar(&getApiToken, "getApiToken", false, "Display current API token")
	settingCmd.StringVar(&webCertFile, "webCert", "", "Set path to public key file for panel")
	settingCmd.StringVar(&webKeyFile, "webCertKey", "", "Set path to private key file for panel")
	settingCmd.StringVar(&tgbottoken, "tgbottoken", "", "Set token for Telegram bot")
	settingCmd.StringVar(&tgbotRuntime, "tgbotRuntime", "", "Set cron time for Telegram bot notifications")
	settingCmd.StringVar(&tgbotchatid, "tgbotchatid", "", "Set chat ID for Telegram bot notifications")
	settingCmd.BoolVar(&enabletgbot, "enabletgbot", false, "Enable notifications via Telegram bot")

	oldUsage := flag.Usage
	flag.Usage = func() {
		oldUsage()
		fmt.Println()
		fmt.Println("Commands:")
		fmt.Println("    run            run web panel")
		fmt.Println("    agent          run the outbound-only Fleet Node Agent")
		fmt.Println("    migrate        migrate form other/old x-ui")
		fmt.Println("    migrate-db     SQLite <-> .dump (--dump/--restore) or copy into PostgreSQL (--dsn)")
		fmt.Println("    setting        set settings")
	}

	flag.Parse()
	if showVersion {
		fmt.Println(config.GetVersion())
		return
	}

	switch os.Args[1] {
	case "run":
		err := runCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		runWebServer()
	case "agent":
		if err := agentCmd.Parse(os.Args[2:]); err != nil {
			fmt.Println(err)
			return
		}
		if agentPanelURL == "" {
			fmt.Println("agent requires --panel <https://central-panel[/base-path]>")
			return
		}
		if err := runFleetAgent(agentPanelURL, agentBootstrapToken, agentStatePath, agentTunnelDir, agentCloudflaredPath, agentCertSHA256, agentUpdateArchitecture, agentPollInterval, agentAllowHTTP, agentOnce); err != nil {
			fmt.Println("fleet agent stopped:", err)
			if errors.Is(err, fleetagent.ErrRestartRequired) {
				// Restart=on-failure is intentionally part of the installer unit;
				// this status hands control to it after an atomic official update.
				os.Exit(75)
			}
			return
		}
	case "migrate":
		migrateDb()
	case "migrate-db":
		if err := migrateDbCmd.Parse(os.Args[2:]); err != nil {
			fmt.Println(err)
			return
		}
		src := migrateSrc
		if src == "" {
			src = config.GetDBPath()
		}
		switch {
		case migrateDump != "":
			if err := database.DumpSQLite(src, migrateDump); err != nil {
				fmt.Println("dump failed:", err)
				os.Exit(1)
			}
			fmt.Printf("Dumped %s -> %s\n", src, migrateDump)
		case migrateRestore != "":
			if migrateOut == "" {
				fmt.Println("--out is required when using --restore: the destination .db path (must not exist)")
				return
			}
			if err := database.RestoreSQLite(migrateRestore, migrateOut); err != nil {
				fmt.Println("restore failed:", err)
				os.Exit(1)
			}
			fmt.Printf("Restored %s -> %s\n", migrateRestore, migrateOut)
		case migrateDsn != "":
			if err := checkMigrationQuiescence(src); err != nil {
				fmt.Println("migration preflight failed:", err)
				os.Exit(1)
			}
			if err := database.MigrateData(src, migrateDsn); err != nil {
				fmt.Println("migration failed:", err)
				os.Exit(1)
			}
		default:
			fmt.Println("nothing to do: pass --dump <file>, --restore <file> --out <db>, or --dsn <postgres-dsn>")
		}
	case "setting":
		err := settingCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		if reset {
			if err = resetSetting(); err != nil {
				return
			}
		} else {
			if err = updateSetting(port, username, password, webBasePath, listenIP, resetTwoFactor); err != nil {
				return
			}
		}
		if show {
			showSetting(show)
		}
		if getListen {
			GetListenIP(getListen)
		}
		if getCert {
			GetCertificate(getCert)
		}
		if getApiToken {
			GetApiToken(getApiToken)
		}
		if (tgbottoken != "") || (tgbotchatid != "") || (tgbotRuntime != "") {
			updateTgbotSetting(tgbottoken, tgbotchatid, tgbotRuntime)
		}
		if enabletgbot {
			updateTgbotEnableSts(enabletgbot)
		}
	case "cert":
		err := settingCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		if reset {
			updateCert("", "")
		} else {
			updateCert(webCertFile, webKeyFile)
		}
	default:
		fmt.Println("Invalid subcommands")
		fmt.Println()
		runCmd.Usage()
		fmt.Println()
		settingCmd.Usage()
	}
}
