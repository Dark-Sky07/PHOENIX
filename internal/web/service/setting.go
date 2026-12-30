package service

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/currency"
	"github.com/Dark-Sky07/phoenix/internal/util/netproxy"
	"github.com/Dark-Sky07/phoenix/internal/util/random"
	"github.com/Dark-Sky07/phoenix/internal/util/reflect_util"
	"github.com/Dark-Sky07/phoenix/internal/web/entity"
	"github.com/Dark-Sky07/phoenix/internal/xray"
	"github.com/google/uuid"
)

//go:embed config.json
var xrayTemplateConfig string

var defaultValueMap = map[string]string{
	"xrayTemplateConfig":                  xrayTemplateConfig,
	"webListen":                           "",
	"webDomain":                           "",
	"webPort":                             "2053",
	"webCertFile":                         "",
	"webKeyFile":                          "",
	"secret":                              random.Seq(32),
	"panelGuid":                           uuid.NewString(),
	"apiToken":                            "",
	"brandName":                           "PHOENIX",
	"brandLogo":                           "",
	"brandColor":                          "",
	"brandTheme":                          "default",
	"subBrandName":                        "",
	"subBrandLogo":                        "",
	"subBrandColor":                       "",
	"subBrandTheme":                       "default",
	"webBasePath":                         normalizeBasePath(getEnv("XUI_INIT_WEB_BASE_PATH", "/")),
	"sessionMaxAge":                       "360",
	"trustedProxyCIDRs":                   "127.0.0.1/32,::1/128",
	"pageSize":                            "25",
	"expireDiff":                          "0",
	"trafficDiff":                         "0",
	"resellerNotifTrafficWarningPercent":  "80",
	"resellerNotifTrafficCriticalPercent": "95",
	"resellerNotifClientWarningPercent":   "80",
	"resellerNotifExpiryWarningDays":      "7",
	"resellerNotifInPanelEnable":          "true",
	"resellerNotifTelegramEnable":         "true",
	"remarkModel":                         "-ieo",
	"timeLocation":                        "Local",
	"tgBotEnable":                         "false",
	"tgBotToken":                          "",
	"tgBotProxy":                          "",
	"tgBotAPIServer":                      "",
	"tgBotChatId":                         "",
	"tgRunTime":                           "@daily",
	"tgBotBackup":                         "false",
	"tgBotLoginNotify":                    "true",
	"tgBotUserReport":                     "false",
	"tgCpu":                               "80",
	"tgLang":                              "en-US",
	"discordEnable":                       "false",
	"discordWebhookURL":                   "",
	"discordBotToken":                     "",
	"discordChannelId":                    "",
	"discordLoginNotify":                  "true",
	"twoFactorEnable":                     "false",
	"twoFactorToken":                      "",
	"subEnable":                           "true",
	"subJsonEnable":                       "false",
	"subTitle":                            "",
	"subSupportUrl":                       "",
	"subProfileUrl":                       "",
	"subAnnounce":                         "",
	"subEnableRouting":                    "false",
	"subRoutingRules":                     "",
	"subListen":                           "",
	"subPort":                             "2096",
	"subPath":                             "/sub/",
	"subDomain":                           "",
	"subCertFile":                         "",
	"subKeyFile":                          "",
	"subUpdates":                          "12",
	"subEncrypt":                          "true",
	"subShowInfo":                         "true",
	"subEmailInRemark":                    "true",
	"subStatusNode":                       "false",
	"subExpiredNotice":                    "",
	"subURI":                              "",
	"subJsonPath":                         "/json/",
	"subJsonURI":                          "",
	"subClashEnable":                      "false",
	"subClashPath":                        "/clash/",
	"subClashURI":                         "",
	"subClashEnableRouting":               "false",
	"subClashRules":                       "",
	"subSingboxEnable":                    "false",
	"subSingboxPath":                      "/singbox/",
	"subSingboxURI":                       "",
	"subOutlineEnable":                    "false",
	"subOutlinePath":                      "/outline/",
	"subOutlineURI":                       "",
	"subJsonMux":                          "",
	"subJsonRules":                        "",
	"subJsonFinalMask":                    "",
	"subThemeDir":                         "",
	"datepicker":                          "gregorian",
	"panelAutoRestartEnable":              "false",
	"panelAutoRestartCron":                "0 0 4 * * *",
	"warp":                                "",
	"warpUpdateInterval":                  "0",
	"nord":                                "",
	"externalTrafficInformEnable":         "false",
	"externalTrafficInformURI":            "",
	"restartXrayOnClientDisable":          "true",
	"xrayOutboundTestUrl":                 "https://www.google.com/generate_204",
	"panelOutbound":                       "",

	// LDAP defaults
	"ldapEnable":            "false",
	"ldapHost":              "",
	"ldapPort":              "389",
	"ldapUseTLS":            "false",
	"ldapBindDN":            "",
	"ldapPassword":          "",
	"ldapBaseDN":            "",
	"ldapUserFilter":        "(objectClass=person)",
	"ldapUserAttr":          "mail",
	"ldapVlessField":        "vless_enabled",
	"ldapSyncCron":          "@every 1m",
	"ldapFlagField":         "",
	"ldapTruthyValues":      "true,1,yes,on",
	"ldapInvertFlag":        "false",
	"ldapInboundTags":       "",
	"ldapAutoCreate":        "false",
	"ldapAutoDelete":        "false",
	"ldapDefaultTotalGB":    "0",
	"ldapDefaultExpiryDays": "0",
	"ldapDefaultLimitIP":    "0",

	// Cloud Backup defaults
	"cloudBackupEnable":        "false",
	"cloudBackupProvider":      "s3",
	"cloudBackupEndpoint":      "",
	"cloudBackupRegion":        "auto",
	"cloudBackupBucket":        "",
	"cloudBackupPrefix":        "phoenix-backups/",
	"cloudBackupAccessKey":     "",
	"cloudBackupSecretKey":     "",
	"cloudBackupIntervalHours": "12",
	"cloudBackupRetention":     "14",

	// Smart Outbound Watchdog defaults
	"outboundWatchdogEnable":        "false",
	"outboundWatchdogTags":          "",
	"outboundWatchdogIntervalSec":   "120",
	"outboundWatchdogFailThreshold": "2",

	// Public client checkout defaults
	"checkoutEnable":        "false",
	"checkoutCurrency":      "USD",
	"checkoutPricePerGB":    "0",
	"checkoutPricePerMonth": "0",
	"checkoutGatewayURL":    "",
	"checkoutPayInfo":       "",
}

// SettingService provides business logic for application settings management.
// It handles configuration storage, retrieval, and validation for all system settings.
type SettingService struct{}

func (s *SettingService) GetDefaultJSONConfig() (any, error) {
	var jsonData any
	err := json.Unmarshal([]byte(xrayTemplateConfig), &jsonData)
	if err != nil {
		return nil, err
	}
	return jsonData, nil
}

func (s *SettingService) GetAllSetting() (*entity.AllSetting, error) {
	db := database.GetDB()
	settings := make([]*model.Setting, 0)
	err := db.Model(model.Setting{}).Not("key = ?", "xrayTemplateConfig").Find(&settings).Error
	if err != nil {
		return nil, err
	}
	allSetting := &entity.AllSetting{}
	t := reflect.TypeFor[entity.AllSetting]()
	v := reflect.ValueOf(allSetting).Elem()
	fields := reflect_util.GetFields(t)

	setSetting := func(key, value string) (err error) {
		defer func() {
			panicErr := recover()
			if panicErr != nil {
				err = errors.New(fmt.Sprint(panicErr))
			}
		}()

		var found bool
		var field reflect.StructField
		for _, f := range fields {
			if f.Tag.Get("json") == key {
				field = f
				found = true
				break
			}
		}

		if !found {
			// Some settings are automatically generated, no need to return to the front end to modify the user
			return nil
		}

		fieldV := v.FieldByName(field.Name)
		switch t := fieldV.Interface().(type) {
		case int:
			n, err := strconv.ParseInt(effectiveSettingValue(key, value), 10, 64)
			if err != nil {
				return err
			}
			fieldV.SetInt(n)
		case string:
			fieldV.SetString(value)
		case bool:
			fieldV.SetBool(effectiveSettingValue(key, value) == "true")
		case float64:
			f, err := strconv.ParseFloat(effectiveSettingValue(key, value), 64)
			if err != nil {
				return err
			}
			fieldV.SetFloat(f)
		default:
			return common.NewErrorf("unknown field %v type %v", key, t)
		}
		return
	}

	keyMap := map[string]bool{}
	for _, setting := range settings {
		err := setSetting(setting.Key, setting.Value)
		if err != nil {
			return nil, err
		}
		keyMap[setting.Key] = true
	}

	for key, value := range defaultValueMap {
		if keyMap[key] {
			continue
		}
		err := setSetting(key, value)
		if err != nil {
			return nil, err
		}
	}

	return allSetting, nil
}

func (s *SettingService) GetAllSettingView() (*entity.AllSettingView, error) {
	allSetting, err := s.GetAllSetting()
	if err != nil {
		return nil, err
	}
	view := &entity.AllSettingView{AllSetting: *allSetting}
	view.HasTgBotToken = secretConfigured(allSetting.TgBotToken)
	view.HasDiscordBotToken = secretConfigured(allSetting.DiscordBotToken)
	view.HasDiscordWebhookURL = secretConfigured(allSetting.DiscordWebhookURL)
	view.HasTwoFactorToken = secretConfigured(allSetting.TwoFactorToken)
	view.HasLdapPassword = secretConfigured(allSetting.LdapPassword)
	view.HasCloudBackupAccessKey = secretConfigured(allSetting.CloudBackupAccessKey)
	view.HasCloudBackupSecretKey = secretConfigured(allSetting.CloudBackupSecretKey)
	view.HasCloudBackupEndpointSecret = isGoogleDriveCloudBackupProvider(allSetting.CloudBackupProvider) && secretConfigured(allSetting.CloudBackupEndpoint)
	view.HasWarpSecret = secretConfigured(mustString(s.GetWarp()))
	view.HasNordSecret = secretConfigured(mustString(s.GetNord()))
	var apiTokenCount int64
	if err := database.GetDB().Model(model.ApiToken{}).Where("enabled = ?", true).Count(&apiTokenCount).Error; err == nil {
		view.HasApiToken = apiTokenCount > 0
	}
	view.TgBotToken = ""
	view.DiscordBotToken = ""
	view.DiscordWebhookURL = ""
	view.TwoFactorToken = ""
	view.LdapPassword = ""
	view.CloudBackupAccessKey = ""
	view.CloudBackupSecretKey = ""
	if view.HasCloudBackupEndpointSecret {
		view.CloudBackupEndpoint = ""
	}
	return view, nil
}

func isGoogleDriveCloudBackupProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "gdrive", "google_drive", "googledrive":
		return true
	default:
		return false
	}
}

func secretConfigured(value string) bool {
	return strings.TrimSpace(value) != ""
}

func mustString(value string, _ error) string {
	return value
}

func getEnv(key, fallback string) string {
	val, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return fallback
	}
	return val
}

func (s *SettingService) ResetSettings() error {
	db := database.GetDB()
	err := db.Where("1 = 1").Delete(model.Setting{}).Error
	if err != nil {
		return err
	}
	return db.Model(model.User{}).
		Where("1 = 1").Error
}

func (s *SettingService) getSetting(key string) (*model.Setting, error) {
	db := database.GetDB()
	setting := &model.Setting{}
	err := db.Model(model.Setting{}).Where("key = ?", key).First(setting).Error
	if err != nil {
		return nil, err
	}
	return setting, nil
}

func (s *SettingService) saveSetting(key string, value string) error {
	setting, err := s.getSetting(key)
	db := database.GetDB()
	if database.IsNotFound(err) {
		return db.Create(&model.Setting{
			Key:   key,
			Value: value,
		}).Error
	} else if err != nil {
		return err
	}
	setting.Key = key
	setting.Value = value
	return db.Save(setting).Error
}

func (s *SettingService) getString(key string) (string, error) {
	setting, err := s.getSetting(key)
	if database.IsNotFound(err) {
		value, ok := defaultValueMap[key]
		if !ok {
			return "", common.NewErrorf("key <%v> not in defaultValueMap", key)
		}
		return value, nil
	} else if err != nil {
		return "", err
	}
	return setting.Value, nil
}

func (s *SettingService) setString(key string, value string) error {
	return s.saveSetting(key, value)
}

func effectiveSettingValue(key, stored string) string {
	if stored == "" {
		if def, ok := defaultValueMap[key]; ok {
			return def
		}
	}
	return stored
}

func (s *SettingService) getBool(key string) (bool, error) {
	str, err := s.getString(key)
	if err != nil {
		return false, err
	}
	return strconv.ParseBool(effectiveSettingValue(key, str))
}

func (s *SettingService) setBool(key string, value bool) error {
	return s.setString(key, strconv.FormatBool(value))
}

func (s *SettingService) getInt(key string) (int, error) {
	str, err := s.getString(key)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(effectiveSettingValue(key, str))
}

func (s *SettingService) setInt(key string, value int) error {
	return s.setString(key, strconv.Itoa(value))
}

func (s *SettingService) getFloat(key string) (float64, error) {
	str, err := s.getString(key)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(effectiveSettingValue(key, str), 64)
}

// GetCheckoutEnable reports whether the public client checkout page is on.
func (s *SettingService) GetCheckoutEnable() (bool, error) {
	return s.getBool("checkoutEnable")
}

// GetCheckoutCurrency returns the configured ISO currency code (or a legacy label).
func (s *SettingService) GetCheckoutCurrency() (string, error) {
	return s.getString("checkoutCurrency")
}

// GetCheckoutPricePerGB returns the price charged per added gigabyte.
func (s *SettingService) GetCheckoutPricePerGB() (float64, error) {
	return s.getFloat("checkoutPricePerGB")
}

// GetCheckoutPricePerMonth returns the price charged per 30-day renewal.
func (s *SettingService) GetCheckoutPricePerMonth() (float64, error) {
	return s.getFloat("checkoutPricePerMonth")
}

// GetCheckoutGatewayURL returns the payment link template ("" when unset).
func (s *SettingService) GetCheckoutGatewayURL() (string, error) {
	return s.getString("checkoutGatewayURL")
}

// GetCheckoutPayInfo returns the manual payment instructions shown when no
// gateway URL is configured.
func (s *SettingService) GetCheckoutPayInfo() (string, error) {
	return s.getString("checkoutPayInfo")
}

func (s *SettingService) GetWarpLastUpdate() (int64, error) {
	val, err := s.getString("warpLastUpdate")
	if err != nil || val == "" {
		return 0, err
	}
	return strconv.ParseInt(val, 10, 64)
}

func (s *SettingService) SetWarpLastUpdate(val int64) error {
	return s.saveSetting("warpLastUpdate", strconv.FormatInt(val, 10))
}

func (s *SettingService) SetWarpUpdateInterval(val int) error {
	return s.setInt("warpUpdateInterval", val)
}

func (s *SettingService) GetXrayConfigTemplate() (string, error) {
	return s.getString("xrayTemplateConfig")
}

func (s *SettingService) GetXrayOutboundTestUrl() (string, error) {
	return s.getString("xrayOutboundTestUrl")
}

func (s *SettingService) SetXrayOutboundTestUrl(url string) error {
	clean, err := SanitizeHTTPURL(url)
	if err != nil {
		return err
	}
	return s.setString("xrayOutboundTestUrl", clean)
}

func (s *SettingService) GetListen() (string, error) {
	return s.getString("webListen")
}

func (s *SettingService) SetListen(ip string) error {
	return s.setString("webListen", ip)
}

func (s *SettingService) GetWebDomain() (string, error) {
	return s.getString("webDomain")
}

func (s *SettingService) GetTgBotToken() (string, error) {
	return s.getString("tgBotToken")
}

func (s *SettingService) SetTgBotToken(token string) error {
	return s.setString("tgBotToken", token)
}

func (s *SettingService) GetTgBotProxy() (string, error) {
	return s.getString("tgBotProxy")
}

func (s *SettingService) SetTgBotProxy(token string) error {
	return s.setString("tgBotProxy", token)
}

// GetPanelOutbound returns the Xray outbound tag the panel's own outbound
// requests (version checks, Telegram, subscription fetches) are routed through.
func (s *SettingService) GetPanelOutbound() (string, error) {
	return s.getString("panelOutbound")
}

func (s *SettingService) SetPanelOutbound(tag string) error {
	return s.setString("panelOutbound", tag)
}

// PanelEgressProxyURL resolves the loopback SOCKS bridge that the generated
// config exposes when a panel outbound is configured (see injectPanelEgress).
// It returns "" — meaning a direct connection — when the feature is off or
// the bridge is not present in the running core yet.
func (s *SettingService) PanelEgressProxyURL() string {
	tag, err := s.GetPanelOutbound()
	if err != nil || tag == "" {
		return ""
	}
	proc := XrayProcess()
	if proc == nil || !proc.IsRunning() {
		logger.Warning("panel outbound [", tag, "] is set but Xray is not running, using a direct connection")
		return ""
	}
	cfg := proc.GetConfig()
	if cfg == nil {
		return ""
	}
	for i := range cfg.InboundConfigs {
		if cfg.InboundConfigs[i].Tag == PanelEgressInboundTag {
			return fmt.Sprintf("socks5://127.0.0.1:%d", cfg.InboundConfigs[i].Port)
		}
	}
	logger.Warning("panel outbound [", tag, "] is set but the egress bridge is not in the running config, using a direct connection")
	return ""
}

// NewProxiedHTTPClient returns an HTTP client that routes the panel's own
// outbound requests through the configured panel outbound (via the loopback
// SOCKS bridge in the running Xray). When the feature is off or the bridge
// is unavailable it falls back to a direct client.
func (s *SettingService) NewProxiedHTTPClient(timeout time.Duration) *http.Client {
	proxyUrl := s.PanelEgressProxyURL()
	client, err := netproxy.NewHTTPClient(proxyUrl, timeout)
	if err != nil {
		logger.Warningf("Invalid panel egress proxy %q, using direct connection: %v", proxyUrl, err)
		return &http.Client{Timeout: timeout}
	}
	return client
}

func (s *SettingService) GetTgBotAPIServer() (string, error) {
	return s.getString("tgBotAPIServer")
}

func (s *SettingService) SetTgBotAPIServer(rawURL string) error {
	cleanURL, err := SanitizePublicHTTPURL(rawURL, false)
	if err != nil {
		return err
	}
	return s.setString("tgBotAPIServer", cleanURL)
}

func (s *SettingService) GetTgBotChatId() (string, error) {
	return s.getString("tgBotChatId")
}

func (s *SettingService) SetTgBotChatId(chatIds string) error {
	return s.setString("tgBotChatId", chatIds)
}

func (s *SettingService) GetTgbotEnabled() (bool, error) {
	return s.getBool("tgBotEnable")
}

func (s *SettingService) SetTgbotEnabled(value bool) error {
	return s.setBool("tgBotEnable", value)
}

func (s *SettingService) GetTgbotRuntime() (string, error) {
	return s.getString("tgRunTime")
}

func (s *SettingService) SetTgbotRuntime(time string) error {
	return s.setString("tgRunTime", time)
}

func (s *SettingService) GetTgBotBackup() (bool, error) {
	return s.getBool("tgBotBackup")
}

func (s *SettingService) GetTgBotLoginNotify() (bool, error) {
	return s.getBool("tgBotLoginNotify")
}

// GetTgBotUserReport reports whether each client with a linked Telegram
// account should receive a personal usage digest at the periodic report time.
// Defaults to false: existing deployments keep exactly their old behavior.
func (s *SettingService) GetTgBotUserReport() (bool, error) {
	return s.getBool("tgBotUserReport")
}

func (s *SettingService) GetDiscordEnable() (bool, error) {
	return s.getBool("discordEnable")
}

func (s *SettingService) GetDiscordWebhookURL() (string, error) {
	return s.getString("discordWebhookURL")
}

func (s *SettingService) GetDiscordBotToken() (string, error) {
	return s.getString("discordBotToken")
}

func (s *SettingService) GetDiscordChannelId() (string, error) {
	return s.getString("discordChannelId")
}

func (s *SettingService) GetDiscordLoginNotify() (bool, error) {
	return s.getBool("discordLoginNotify")
}

func (s *SettingService) GetTgCpu() (int, error) {
	return s.getInt("tgCpu")
}

func (s *SettingService) GetTgLang() (string, error) {
	return s.getString("tgLang")
}

func (s *SettingService) GetTwoFactorEnable() (bool, error) {
	return s.getBool("twoFactorEnable")
}

func (s *SettingService) SetTwoFactorEnable(value bool) error {
	return s.setBool("twoFactorEnable", value)
}

func (s *SettingService) GetTwoFactorToken() (string, error) {
	return s.getString("twoFactorToken")
}

func (s *SettingService) SetTwoFactorToken(value string) error {
	return s.setString("twoFactorToken", value)
}

func (s *SettingService) GetPort() (int, error) {
	return s.getInt("webPort")
}

func (s *SettingService) SetPort(port int) error {
	return s.setInt("webPort", port)
}

func (s *SettingService) SetCertFile(webCertFile string) error {
	return s.setString("webCertFile", webCertFile)
}

func (s *SettingService) GetCertFile() (string, error) {
	return s.getString("webCertFile")
}

func (s *SettingService) SetKeyFile(webKeyFile string) error {
	return s.setString("webKeyFile", webKeyFile)
}

func (s *SettingService) GetKeyFile() (string, error) {
	return s.getString("webKeyFile")
}

func (s *SettingService) GetExpireDiff() (int, error) {
	return s.getInt("expireDiff")
}

func (s *SettingService) GetTrafficDiff() (int, error) {
	return s.getInt("trafficDiff")
}

func (s *SettingService) GetSessionMaxAge() (int, error) {
	return s.getInt("sessionMaxAge")
}

func (s *SettingService) GetTrustedProxyCIDRs() (string, error) {
	return s.getString("trustedProxyCIDRs")
}

func (s *SettingService) GetRemarkModel() (string, error) {
	return s.getString("remarkModel")
}

func (s *SettingService) GetSecret() ([]byte, error) {
	secret, err := s.getString("secret")
	if secret == defaultValueMap["secret"] {
		err := s.saveSetting("secret", secret)
		if err != nil {
			logger.Warning("save secret failed:", err)
		}
	}
	return []byte(secret), err
}

// GetPanelGuid returns this panel's stable self-identifier, persisting a
// freshly generated UUID on first read. It is the globally stable node
// identity used to attribute online clients and inbounds to the physical
// node that hosts them across a chain of nodes (#4983), where per-panel
// autoincrement node ids are meaningless one hop away.
func (s *SettingService) GetPanelGuid() (string, error) {
	guid, err := s.getString("panelGuid")
	if err != nil {
		return "", err
	}
	if guid == defaultValueMap["panelGuid"] {
		if saveErr := s.saveSetting("panelGuid", guid); saveErr != nil {
			logger.Warning("save panelGuid failed:", saveErr)
		}
	}
	return guid, nil
}

func (s *SettingService) SetBasePath(basePath string) error {
	if !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	return s.setString("webBasePath", basePath)
}

func (s *SettingService) GetBasePath() (string, error) {
	basePath, err := s.getString("webBasePath")
	if err != nil {
		return "", err
	}
	return normalizeBasePath(basePath), nil
}

func (s *SettingService) GetTimeLocation() (*time.Location, error) {
	l, err := s.getString("timeLocation")
	if err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(l)
	if err != nil {
		defaultLocation := defaultValueMap["timeLocation"]
		logger.Errorf("location <%v> not exist, using default location: %v", l, defaultLocation)
		location, err = time.LoadLocation(defaultLocation)
		if err != nil {
			logger.Errorf("failed to load default location, using UTC: %v", err)
			return time.UTC, nil
		}
		return location, nil
	}
	return location, nil
}

func (s *SettingService) GetSubEnable() (bool, error) {
	return s.getBool("subEnable")
}

func (s *SettingService) GetSubJsonEnable() (bool, error) {
	return s.getBool("subJsonEnable")
}

func (s *SettingService) GetSubTitle() (string, error) {
	return s.getString("subTitle")
}

func (s *SettingService) GetSubSupportUrl() (string, error) {
	return s.getString("subSupportUrl")
}

func (s *SettingService) GetSubProfileUrl() (string, error) {
	return s.getString("subProfileUrl")
}

func (s *SettingService) GetSubAnnounce() (string, error) {
	return s.getString("subAnnounce")
}

func (s *SettingService) GetSubEnableRouting() (bool, error) {
	return s.getBool("subEnableRouting")
}

func (s *SettingService) GetSubRoutingRules() (string, error) {
	return s.getString("subRoutingRules")
}

func (s *SettingService) GetSubListen() (string, error) {
	return s.getString("subListen")
}

func (s *SettingService) GetSubPort() (int, error) {
	return s.getInt("subPort")
}

func (s *SettingService) GetSubPath() (string, error) {
	return s.getString("subPath")
}

func (s *SettingService) GetSubJsonPath() (string, error) {
	return s.getString("subJsonPath")
}

func (s *SettingService) GetSubDomain() (string, error) {
	return s.getString("subDomain")
}

func (s *SettingService) SetSubCertFile(subCertFile string) error {
	return s.setString("subCertFile", subCertFile)
}

func (s *SettingService) GetSubCertFile() (string, error) {
	return s.getString("subCertFile")
}

func (s *SettingService) SetSubKeyFile(subKeyFile string) error {
	return s.setString("subKeyFile", subKeyFile)
}

func (s *SettingService) GetSubKeyFile() (string, error) {
	return s.getString("subKeyFile")
}

func (s *SettingService) GetSubUpdates() (string, error) {
	return s.getString("subUpdates")
}

func (s *SettingService) GetSubEncrypt() (bool, error) {
	return s.getBool("subEncrypt")
}

func (s *SettingService) GetSubShowInfo() (bool, error) {
	return s.getBool("subShowInfo")
}

func (s *SettingService) GetSubEmailInRemark() (bool, error) {
	return s.getBool("subEmailInRemark")
}

func (s *SettingService) GetSubStatusNode() (bool, error) {
	return s.getBool("subStatusNode")
}

func (s *SettingService) GetSubExpiredNotice() (string, error) {
	return s.getString("subExpiredNotice")
}

func (s *SettingService) GetPageSize() (int, error) {
	return s.getInt("pageSize")
}

func (s *SettingService) GetSubURI() (string, error) {
	return s.getString("subURI")
}

func (s *SettingService) GetSubJsonURI() (string, error) {
	return s.getString("subJsonURI")
}

func (s *SettingService) GetSubClashEnable() (bool, error) {
	return s.getBool("subClashEnable")
}

func (s *SettingService) GetSubClashPath() (string, error) {
	return s.getString("subClashPath")
}

func (s *SettingService) GetSubClashURI() (string, error) {
	return s.getString("subClashURI")
}

func (s *SettingService) GetSubSingboxEnable() (bool, error) {
	return s.getBool("subSingboxEnable")
}

func (s *SettingService) GetSubSingboxPath() (string, error) {
	return s.getString("subSingboxPath")
}

func (s *SettingService) GetSubSingboxURI() (string, error) {
	return s.getString("subSingboxURI")
}

func (s *SettingService) GetSubOutlineEnable() (bool, error) {
	return s.getBool("subOutlineEnable")
}

func (s *SettingService) GetSubOutlinePath() (string, error) {
	return s.getString("subOutlinePath")
}

func (s *SettingService) GetSubOutlineURI() (string, error) {
	return s.getString("subOutlineURI")
}

func (s *SettingService) GetSubClashEnableRouting() (bool, error) {
	return s.getBool("subClashEnableRouting")
}

func (s *SettingService) GetSubClashRules() (string, error) {
	return s.getString("subClashRules")
}

func (s *SettingService) GetSubJsonMux() (string, error) {
	return s.getString("subJsonMux")
}

func (s *SettingService) GetSubJsonRules() (string, error) {
	return s.getString("subJsonRules")
}

func (s *SettingService) GetSubJsonFinalMask() (string, error) {
	return s.getString("subJsonFinalMask")
}

func (s *SettingService) GetCloudBackupEnable() (bool, error) {
	return s.getBool("cloudBackupEnable")
}

func (s *SettingService) GetCloudBackupProvider() (string, error) {
	return s.getString("cloudBackupProvider")
}

func (s *SettingService) GetCloudBackupEndpoint() (string, error) {
	return s.getString("cloudBackupEndpoint")
}

func (s *SettingService) GetCloudBackupRegion() (string, error) {
	return s.getString("cloudBackupRegion")
}

func (s *SettingService) GetCloudBackupBucket() (string, error) {
	return s.getString("cloudBackupBucket")
}

func (s *SettingService) GetCloudBackupPrefix() (string, error) {
	return s.getString("cloudBackupPrefix")
}

func (s *SettingService) GetCloudBackupAccessKey() (string, error) {
	return s.getString("cloudBackupAccessKey")
}

func (s *SettingService) GetCloudBackupSecretKey() (string, error) {
	return s.getString("cloudBackupSecretKey")
}

func (s *SettingService) GetCloudBackupIntervalHours() (int, error) {
	return s.getInt("cloudBackupIntervalHours")
}

func (s *SettingService) GetCloudBackupRetention() (int, error) {
	return s.getInt("cloudBackupRetention")
}

func (s *SettingService) GetOutboundWatchdogEnable() (bool, error) {
	return s.getBool("outboundWatchdogEnable")
}

func (s *SettingService) GetOutboundWatchdogTags() (string, error) {
	return s.getString("outboundWatchdogTags")
}

func (s *SettingService) GetOutboundWatchdogIntervalSec() (int, error) {
	return s.getInt("outboundWatchdogIntervalSec")
}

func (s *SettingService) GetOutboundWatchdogFailThreshold() (int, error) {
	return s.getInt("outboundWatchdogFailThreshold")
}

func (s *SettingService) GetSubBrandName() (string, error)  { return s.getString("subBrandName") }
func (s *SettingService) GetSubBrandLogo() (string, error)  { return s.getString("subBrandLogo") }
func (s *SettingService) GetSubBrandColor() (string, error) { return s.getString("subBrandColor") }
func (s *SettingService) GetSubBrandTheme() (string, error) { return s.getString("subBrandTheme") }

func (s *SettingService) GetSubThemeDir() (string, error) {
	return s.getString("subThemeDir")
}

func (s *SettingService) GetDatepicker() (string, error) {
	return s.getString("datepicker")
}

func (s *SettingService) GetWarp() (string, error) {
	return s.getString("warp")
}

func (s *SettingService) SetWarp(data string) error {
	return s.setString("warp", data)
}

func (s *SettingService) GetNord() (string, error) {
	return s.getString("nord")
}

func (s *SettingService) SetNord(data string) error {
	return s.setString("nord", data)
}

func (s *SettingService) GetExternalTrafficInformEnable() (bool, error) {
	return s.getBool("externalTrafficInformEnable")
}

func (s *SettingService) SetExternalTrafficInformEnable(value bool) error {
	return s.setBool("externalTrafficInformEnable", value)
}

func (s *SettingService) GetExternalTrafficInformURI() (string, error) {
	return s.getString("externalTrafficInformURI")
}

func (s *SettingService) SetExternalTrafficInformURI(InformURI string) error {
	return s.setString("externalTrafficInformURI", InformURI)
}

func (s *SettingService) GetRestartXrayOnClientDisable() (bool, error) {
	return s.getBool("restartXrayOnClientDisable")
}

func (s *SettingService) SetRestartXrayOnClientDisable(value bool) error {
	return s.setBool("restartXrayOnClientDisable", value)
}

// GetIpLimitEnable reports whether the IP-limit feature is available. Always
// true since the panel enforces limits via the core's online-stats API; on an
// older core the job falls back to access-log parsing and warns there when the
// log is missing, so the UI no longer hides the field behind that condition.
func (s *SettingService) GetIpLimitEnable() (bool, error) {
	return true, nil
}

// GetAccessLogEnable reports whether an Xray access log is configured. Used by
// the UI for features that genuinely read the log file (the xray log viewer) —
// distinct from IP limiting, which works without it.
func (s *SettingService) GetAccessLogEnable() (bool, error) {
	accessLogPath, err := xray.GetAccessLogPath()
	if err != nil {
		return false, err
	}
	return (accessLogPath != "none" && accessLogPath != ""), nil
}

// GetLdapEnable returns whether LDAP is enabled.
func (s *SettingService) GetLdapEnable() (bool, error) {
	return s.getBool("ldapEnable")
}

func (s *SettingService) GetLdapHost() (string, error) {
	return s.getString("ldapHost")
}

func (s *SettingService) GetLdapPort() (int, error) {
	return s.getInt("ldapPort")
}

func (s *SettingService) GetLdapUseTLS() (bool, error) {
	return s.getBool("ldapUseTLS")
}

func (s *SettingService) GetLdapBindDN() (string, error) {
	return s.getString("ldapBindDN")
}

func (s *SettingService) GetLdapPassword() (string, error) {
	return s.getString("ldapPassword")
}

func (s *SettingService) GetLdapBaseDN() (string, error) {
	return s.getString("ldapBaseDN")
}

func (s *SettingService) GetLdapUserFilter() (string, error) {
	return s.getString("ldapUserFilter")
}

func (s *SettingService) GetLdapUserAttr() (string, error) {
	return s.getString("ldapUserAttr")
}

func (s *SettingService) GetLdapVlessField() (string, error) {
	return s.getString("ldapVlessField")
}

func (s *SettingService) GetLdapSyncCron() (string, error) {
	return s.getString("ldapSyncCron")
}

func (s *SettingService) GetLdapFlagField() (string, error) {
	return s.getString("ldapFlagField")
}

func (s *SettingService) GetLdapTruthyValues() (string, error) {
	return s.getString("ldapTruthyValues")
}

func (s *SettingService) GetLdapInvertFlag() (bool, error) {
	return s.getBool("ldapInvertFlag")
}

func (s *SettingService) GetLdapInboundTags() (string, error) {
	return s.getString("ldapInboundTags")
}

func (s *SettingService) GetLdapAutoCreate() (bool, error) {
	return s.getBool("ldapAutoCreate")
}

func (s *SettingService) GetLdapAutoDelete() (bool, error) {
	return s.getBool("ldapAutoDelete")
}

func (s *SettingService) GetLdapDefaultTotalGB() (int, error) {
	return s.getInt("ldapDefaultTotalGB")
}

func (s *SettingService) GetLdapDefaultExpiryDays() (int, error) {
	return s.getInt("ldapDefaultExpiryDays")
}

func (s *SettingService) GetLdapDefaultLimitIP() (int, error) {
	return s.getInt("ldapDefaultLimitIP")
}

func validateBrandSettings(settings *entity.AllSetting) error {
	var err error
	settings.BrandName, settings.BrandLogo, settings.BrandColor, err = NormalizeResellerBranding(settings.BrandName, settings.BrandLogo, settings.BrandColor)
	if err != nil {
		return err
	}
	settings.SubBrandName, settings.SubBrandLogo, settings.SubBrandColor, err = NormalizeResellerBranding(settings.SubBrandName, settings.SubBrandLogo, settings.SubBrandColor)
	if err != nil {
		return err
	}
	settings.BrandTheme = strings.ToLower(strings.TrimSpace(settings.BrandTheme))
	settings.SubBrandTheme = strings.ToLower(strings.TrimSpace(settings.SubBrandTheme))
	validTheme := func(theme string) bool {
		return theme == "" || theme == "default" || theme == "ocean" || theme == "forest" || theme == "sunset"
	}
	if !validTheme(settings.BrandTheme) || !validTheme(settings.SubBrandTheme) {
		return errors.New("unsupported brand theme")
	}
	return nil
}

func (s *SettingService) UpdateAllSetting(allSetting *entity.AllSetting) error {
	currentCurrency, _ := s.GetCheckoutCurrency()
	currentSubDomain, err := s.GetSubDomain()
	if err != nil {
		return err
	}
	requestedDomain := strings.TrimSpace(allSetting.SubDomain)
	canonicalRequestedDomain := requestedDomain
	if requestedDomain != "" {
		canonicalRequestedDomain, err = ValidateCertDomain(requestedDomain)
		if err != nil {
			return err
		}
		allSetting.SubDomain = canonicalRequestedDomain
	}
	canonicalCurrentDomain := strings.ToLower(strings.TrimSpace(currentSubDomain))
	if clean, err := ValidateCertDomain(currentSubDomain); err == nil {
		canonicalCurrentDomain = clean
	}
	requestedCurrency := strings.TrimSpace(allSetting.CheckoutCurrency)
	if requestedCurrency == "" {
		requestedCurrency = strings.TrimSpace(currentCurrency)
		if requestedCurrency == "" {
			requestedCurrency = defaultValueMap["checkoutCurrency"]
		}
	}
	if code, ok := currency.Normalize(requestedCurrency); ok {
		allSetting.CheckoutCurrency = code
	} else if strings.EqualFold(requestedCurrency, strings.TrimSpace(currentCurrency)) {
		// Preserve a pre-existing custom currency label when an older client
		// sends a full settings update. New labels must use supported codes.
		allSetting.CheckoutCurrency = currentCurrency
	} else {
		return errors.New("checkout currency must be a supported currency code")
	}
	if canonicalRequestedDomain != "" && !strings.EqualFold(canonicalCurrentDomain, canonicalRequestedDomain) {
		var resellers []model.Reseller
		if err := database.GetDB().Select("id, sub_domain").Where("sub_domain <> ''").Find(&resellers).Error; err != nil {
			return err
		}
		for _, reseller := range resellers {
			if assigned, err := ValidateCertDomain(reseller.SubDomain); err == nil && assigned == canonicalRequestedDomain {
				return errors.New("subscription domain is already assigned to a reseller")
			}
		}
	}
	if !strings.EqualFold(strings.TrimSpace(currentCurrency), allSetting.CheckoutCurrency) {
		var pending int64
		if err := database.GetDB().Model(&model.PaymentOrder{}).
			Where("gateway = ? AND status = ?", "checkout", "pending").Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return errors.New("cannot change currency while checkout payments are pending")
		}
	}
	if err := validateBrandSettings(allSetting); err != nil {
		return err
	}
	if err := s.preserveRedactedSecrets(allSetting); err != nil {
		return err
	}
	if err := validateSettingsURLs(allSetting); err != nil {
		return err
	}
	if err := allSetting.CheckValid(); err != nil {
		return err
	}

	v := reflect.ValueOf(allSetting).Elem()
	t := reflect.TypeFor[entity.AllSetting]()
	fields := reflect_util.GetFields(t)
	errs := make([]error, 0)
	for _, field := range fields {
		key := field.Tag.Get("json")
		fieldV := v.FieldByName(field.Name)
		value := fmt.Sprint(fieldV.Interface())
		err := s.saveSetting(key, value)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return common.Combine(errs...)
}

func (s *SettingService) preserveRedactedSecrets(allSetting *entity.AllSetting) error {
	currentCloudBackupProvider, err := s.GetCloudBackupProvider()
	if err != nil {
		return err
	}
	preserveCloudBackupSecrets := normalizeCloudBackupProvider(currentCloudBackupProvider) == normalizeCloudBackupProvider(allSetting.CloudBackupProvider)
	if strings.TrimSpace(allSetting.TgBotToken) == "" {
		value, err := s.GetTgBotToken()
		if err != nil {
			return err
		}
		allSetting.TgBotToken = value
	}
	if strings.TrimSpace(allSetting.DiscordBotToken) == "" {
		value, err := s.GetDiscordBotToken()
		if err != nil {
			return err
		}
		allSetting.DiscordBotToken = value
	}
	if strings.TrimSpace(allSetting.DiscordWebhookURL) == "" {
		value, err := s.GetDiscordWebhookURL()
		if err != nil {
			return err
		}
		allSetting.DiscordWebhookURL = value
	}
	if strings.TrimSpace(allSetting.LdapPassword) == "" {
		value, err := s.GetLdapPassword()
		if err != nil {
			return err
		}
		allSetting.LdapPassword = value
	}
	// The browser-safe settings view deliberately leaves cloud credentials
	// empty. Preserve them only while editing the same provider; switching
	// providers must not accidentally reuse incompatible credentials.
	if preserveCloudBackupSecrets && strings.TrimSpace(allSetting.CloudBackupAccessKey) == "" {
		value, err := s.GetCloudBackupAccessKey()
		if err != nil {
			return err
		}
		allSetting.CloudBackupAccessKey = value
	}
	if preserveCloudBackupSecrets && strings.TrimSpace(allSetting.CloudBackupSecretKey) == "" {
		value, err := s.GetCloudBackupSecretKey()
		if err != nil {
			return err
		}
		allSetting.CloudBackupSecretKey = value
	}
	if preserveCloudBackupSecrets && isGoogleDriveCloudBackupProvider(allSetting.CloudBackupProvider) && strings.TrimSpace(allSetting.CloudBackupEndpoint) == "" {
		value, err := s.GetCloudBackupEndpoint()
		if err != nil {
			return err
		}
		allSetting.CloudBackupEndpoint = value
	}
	if allSetting.TwoFactorEnable && strings.TrimSpace(allSetting.TwoFactorToken) == "" {
		value, err := s.GetTwoFactorToken()
		if err != nil {
			return err
		}
		allSetting.TwoFactorToken = value
	}
	return nil
}

func validateSettingsURLs(allSetting *entity.AllSetting) error {
	if allSetting.ExternalTrafficInformURI != "" {
		u, err := SanitizeHTTPURL(allSetting.ExternalTrafficInformURI)
		if err != nil {
			return common.NewError("external traffic inform URI is invalid:", err)
		}
		allSetting.ExternalTrafficInformURI = u
	}
	if allSetting.TgBotAPIServer != "" {
		// This endpoint receives the bot token. It must be public; NewBot also
		// guards the final direct dial in case a hostname is rebound after save.
		u, err := SanitizePublicHTTPURL(allSetting.TgBotAPIServer, false)
		if err != nil {
			return common.NewError("telegram API server URL is invalid:", err)
		}
		allSetting.TgBotAPIServer = u
	}
	if allSetting.DiscordWebhookURL != "" {
		u, err := validateDiscordWebhookURL(allSetting.DiscordWebhookURL)
		if err != nil {
			return common.NewError("discord webhook URL is invalid:", err)
		}
		allSetting.DiscordWebhookURL = u
	}
	if allSetting.CheckoutGatewayURL != "" {
		u, err := SanitizeHTTPURL(allSetting.CheckoutGatewayURL)
		if err != nil {
			return common.NewError("checkout gateway URL is invalid:", err)
		}
		allSetting.CheckoutGatewayURL = u
	}
	return nil
}

func (s *SettingService) UpdateSecret(key string, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case "discordWebhookURL":
		if value == "" {
			return s.saveSetting(key, "")
		}
		cleanURL, err := validateDiscordWebhookURL(value)
		if err != nil {
			return err
		}
		return s.saveSetting(key, cleanURL)
	case "tgBotToken", "discordBotToken", "ldapPassword", "twoFactorToken":
		return s.saveSetting(key, value)
	default:
		return common.NewError("secret key is not replaceable:", key)
	}
}

func (s *SettingService) GetDefaultXrayConfig() (any, error) {
	var jsonData any
	err := json.Unmarshal([]byte(xrayTemplateConfig), &jsonData)
	if err != nil {
		return nil, err
	}
	return jsonData, nil
}

func extractHostname(host string) string {
	h, _, err := net.SplitHostPort(host)
	// Err is not nil means host does not contain port
	if err != nil {
		h = host
	}

	ip := net.ParseIP(h)
	// If it's not an IP, return as is
	if ip == nil {
		return h
	}

	// If it's an IPv4, return as is
	if ip.To4() != nil {
		return h
	}

	// IPv6 needs bracketing
	return "[" + h + "]"
}

// BuildSubURIBase is shared by GetDefaultSettings (the panel's Client
// Information page) and the subscription page so both render subscription
// URLs identically.
func (s *SettingService) BuildSubURIBase(host string) string {
	subPort, _ := s.GetSubPort()
	subDomain, _ := s.GetSubDomain()
	subKeyFile, _ := s.GetSubKeyFile()
	subCertFile, _ := s.GetSubCertFile()
	subTLS := subKeyFile != "" && subCertFile != ""
	if subDomain == "" {
		subDomain = extractHostname(host)
	}
	scheme := "http"
	if subTLS {
		scheme = "https"
	}
	if (subPort == 443 && subTLS) || (subPort == 80 && !subTLS) {
		return scheme + "://" + subDomain
	}
	return fmt.Sprintf("%s://%s:%d", scheme, subDomain, subPort)
}

func (s *SettingService) GetDefaultSettings(host string) (any, error) {
	type settingFunc func() (any, error)
	settings := map[string]settingFunc{
		"expireDiff":       func() (any, error) { return s.GetExpireDiff() },
		"trafficDiff":      func() (any, error) { return s.GetTrafficDiff() },
		"pageSize":         func() (any, error) { return s.GetPageSize() },
		"defaultCert":      func() (any, error) { return s.GetCertFile() },
		"defaultKey":       func() (any, error) { return s.GetKeyFile() },
		"tgBotEnable":      func() (any, error) { return s.GetTgbotEnabled() },
		"subThemeDir":      func() (any, error) { return s.GetSubThemeDir() },
		"subEnable":        func() (any, error) { return s.GetSubEnable() },
		"subJsonEnable":    func() (any, error) { return s.GetSubJsonEnable() },
		"subClashEnable":   func() (any, error) { return s.GetSubClashEnable() },
		"subSingboxEnable": func() (any, error) { return s.GetSubSingboxEnable() },
		"subOutlineEnable": func() (any, error) { return s.GetSubOutlineEnable() },
		"subTitle":         func() (any, error) { return s.GetSubTitle() },
		"subURI":           func() (any, error) { return s.GetSubURI() },
		"subJsonURI":       func() (any, error) { return s.GetSubJsonURI() },
		"subClashURI":      func() (any, error) { return s.GetSubClashURI() },
		"subSingboxURI":    func() (any, error) { return s.GetSubSingboxURI() },
		"subOutlineURI":    func() (any, error) { return s.GetSubOutlineURI() },
		"remarkModel":      func() (any, error) { return s.GetRemarkModel() },
		"datepicker":       func() (any, error) { return s.GetDatepicker() },
		"ipLimitEnable":    func() (any, error) { return s.GetIpLimitEnable() },
		"accessLogEnable":  func() (any, error) { return s.GetAccessLogEnable() },
		"webDomain":        func() (any, error) { return s.GetWebDomain() },
		"subDomain":        func() (any, error) { return s.GetSubDomain() },
	}

	result := make(map[string]any)

	for key, fn := range settings {
		value, err := fn()
		if err != nil {
			return "", err
		}
		result[key] = value
	}

	subEnable := result["subEnable"].(bool)
	subJsonEnable := false
	if v, ok := result["subJsonEnable"]; ok {
		if b, ok2 := v.(bool); ok2 {
			subJsonEnable = b
		}
	}
	subClashEnable := false
	if v, ok := result["subClashEnable"]; ok {
		if b, ok2 := v.(bool); ok2 {
			subClashEnable = b
		}
	}
	subSingboxEnable := false
	if v, ok := result["subSingboxEnable"]; ok {
		if b, ok2 := v.(bool); ok2 {
			subSingboxEnable = b
		}
	}
	subOutlineEnable := false
	if v, ok := result["subOutlineEnable"]; ok {
		if b, ok2 := v.(bool); ok2 {
			subOutlineEnable = b
		}
	}
	if (subEnable && result["subURI"].(string) == "") || (subJsonEnable && result["subJsonURI"].(string) == "") || (subClashEnable && result["subClashURI"].(string) == "") ||
		(subSingboxEnable && result["subSingboxURI"].(string) == "") || (subOutlineEnable && result["subOutlineURI"].(string) == "") {
		subURI := s.BuildSubURIBase(host)
		subTitle, _ := s.GetSubTitle()
		subPath, _ := s.GetSubPath()
		subJsonPath, _ := s.GetSubJsonPath()
		subClashPath, _ := s.GetSubClashPath()
		subSingboxPath, _ := s.GetSubSingboxPath()
		subOutlinePath, _ := s.GetSubOutlinePath()
		if subEnable && result["subURI"].(string) == "" {
			result["subURI"] = subURI + subPath
		}
		if result["subTitle"].(string) == "" {
			result["subTitle"] = subTitle
		}
		if subJsonEnable && result["subJsonURI"].(string) == "" {
			result["subJsonURI"] = subURI + subJsonPath
		}
		if subClashEnable && result["subClashURI"].(string) == "" {
			result["subClashURI"] = subURI + subClashPath
		}
		if subSingboxEnable && result["subSingboxURI"].(string) == "" {
			result["subSingboxURI"] = subURI + subSingboxPath
		}
		if subOutlineEnable && result["subOutlineURI"].(string) == "" {
			result["subOutlineURI"] = subURI + subOutlinePath
		}
	}

	return result, nil
}

// GetISPHealthSettings returns persisted ISP Health thresholds with safe defaults.
func (s *SettingService) GetISPHealthSettings() ISPHealthSettings {
	cfg := DefaultISPHealthSettings()
	if v, err := s.getBool("ispHealthEnabled"); err == nil {
		cfg.Enabled = v
	}
	if v, err := s.getInt("ispHealthMinSamples"); err == nil && v > 0 {
		cfg.MinSamples = int64(v)
	}
	if v, err := s.getInt("ispHealthMaxErrorRatePct"); err == nil && v > 0 && v <= 100 {
		cfg.MaxErrorRatePct = float64(v)
	}
	if v, err := s.getInt("ispHealthMaxAvgLatencyMs"); err == nil && v > 0 {
		cfg.MaxAvgLatencyMs = float64(v)
	}
	if v, err := s.getInt("ispHealthAlertCooldownMin"); err == nil && v >= 0 {
		cfg.AlertCooldownMin = v
	}
	if v, err := s.getBool("ispHealthNotifyEnabled"); err == nil {
		cfg.NotifyEnabled = v
	}
	return cfg
}

// SaveISPHealthSettings persists validated ISP Health settings into the key/value table.
func (s *SettingService) SaveISPHealthSettings(cfg ISPHealthSettings) error {
	if cfg.MinSamples < 1 {
		cfg.MinSamples = 1
	}
	if cfg.MaxErrorRatePct < 1 || cfg.MaxErrorRatePct > 100 {
		cfg.MaxErrorRatePct = 20
	}
	if cfg.MaxAvgLatencyMs < 10 {
		cfg.MaxAvgLatencyMs = 800
	}
	if cfg.AlertCooldownMin < 0 {
		cfg.AlertCooldownMin = 0
	}
	if err := s.setBool("ispHealthEnabled", cfg.Enabled); err != nil {
		return err
	}
	if err := s.setInt("ispHealthMinSamples", int(cfg.MinSamples)); err != nil {
		return err
	}
	if err := s.setInt("ispHealthMaxErrorRatePct", int(cfg.MaxErrorRatePct)); err != nil {
		return err
	}
	if err := s.setInt("ispHealthMaxAvgLatencyMs", int(cfg.MaxAvgLatencyMs)); err != nil {
		return err
	}
	if err := s.setInt("ispHealthAlertCooldownMin", cfg.AlertCooldownMin); err != nil {
		return err
	}
	if err := s.setBool("ispHealthNotifyEnabled", cfg.NotifyEnabled); err != nil {
		return err
	}
	DefaultISPMonitor.SetEnabled(cfg.Enabled)
	return nil
}

// CleanupRemovedSmartDnsSetting removes the legacy smartDnsConfig setting key
// left behind by the removed Smart DNS feature (v7.3.0/v7.4.0) without touching
// native/Xray DNS, inbounds, clients, or any other panel settings.
func CleanupRemovedSmartDnsSetting() error {
	db := database.GetDB()
	return db.Where("key = ?", "smartDnsConfig").Delete(&model.Setting{}).Error
}
