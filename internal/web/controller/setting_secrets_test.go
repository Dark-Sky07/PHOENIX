package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/gin-gonic/gin"
)

func setupSettingControllerTestDB(t *testing.T) {
	t.Helper()
	if err := database.InitDB(filepath.Join(t.TempDir(), "x-ui.db")); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

func setControllerTestSetting(t *testing.T, key, value string) {
	t.Helper()
	if err := database.GetDB().Where("key = ?", key).Delete(&model.Setting{}).Error; err != nil {
		t.Fatalf("remove %s: %v", key, err)
	}
	if err := database.GetDB().Create(&model.Setting{Key: key, Value: value}).Error; err != nil {
		t.Fatalf("create %s: %v", key, err)
	}
}

func getControllerTestSetting(t *testing.T, key string) string {
	t.Helper()
	var setting model.Setting
	if err := database.GetDB().Where("key = ?", key).First(&setting).Error; err != nil {
		t.Fatalf("read %s: %v", key, err)
	}
	return setting.Value
}

func TestReadLimitedRequestBodyRejectsOversizedPayload(t *testing.T) {
	body, err := readLimitedRequestBody(strings.NewReader("abc"), 3)
	if err != nil || string(body) != "abc" {
		t.Fatalf("read at limit = %q, %v", body, err)
	}
	if _, err := readLimitedRequestBody(strings.NewReader("abcd"), 3); err == nil {
		t.Fatal("oversized request body was accepted")
	}
}

func TestGetAllSettingRouteRedactsCloudBackupAndOtherSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupSettingControllerTestDB(t)

	secrets := map[string]string{
		"tgBotToken":           "telegram-route-secret",
		"discordBotToken":      "discord-bot-route-secret",
		"discordWebhookURL":    "https://discord.example.invalid/discord-route-secret",
		"twoFactorToken":       "totp-route-secret",
		"ldapPassword":         "ldap-route-secret",
		"cloudBackupAccessKey": "cloud-access-route-secret",
		"cloudBackupSecretKey": "cloud-secret-route-secret",
		"cloudBackupEndpoint":  "cloud-oauth-client-secret-route",
	}
	setControllerTestSetting(t, "cloudBackupProvider", "gdrive")
	for key, value := range secrets {
		setControllerTestSetting(t, key, value)
	}

	controller := &SettingController{}
	router := gin.New()
	router.POST("/panel/api/setting/all", controller.getAllSetting)
	req := httptest.NewRequest(http.MethodPost, "/panel/api/setting/all", nil)
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, req)
	if writer.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", writer.Code, writer.Body.String())
	}
	body := writer.Body.String()
	for _, secret := range secrets {
		if strings.Contains(body, secret) {
			t.Fatalf("settings response disclosed %q: %s", secret, body)
		}
	}
	var response struct {
		Success bool           `json:"success"`
		Obj     map[string]any `json:"obj"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Success {
		t.Fatalf("settings response failed: %s", body)
	}
	for _, key := range []string{
		"hasTgBotToken", "hasDiscordBotToken", "hasDiscordWebhookURL", "hasTwoFactorToken", "hasLdapPassword",
		"hasCloudBackupAccessKey", "hasCloudBackupSecretKey", "hasCloudBackupEndpointSecret",
	} {
		if configured, _ := response.Obj[key].(bool); !configured {
			t.Errorf("%s = %v, want true", key, response.Obj[key])
		}
	}
}

func TestUpdateSettingRoutePreservesRedactedGoogleDriveSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupSettingControllerTestDB(t)

	settings := service.SettingService{}
	for key, value := range map[string]string{
		"cloudBackupProvider":  "gdrive",
		"cloudBackupAccessKey": "original-google-client-id",
		"cloudBackupSecretKey": "original-google-refresh-token",
		"cloudBackupEndpoint":  "original-google-client-secret",
	} {
		setControllerTestSetting(t, key, value)
	}
	view, err := settings.GetAllSettingView()
	if err != nil {
		t.Fatalf("GetAllSettingView: %v", err)
	}
	payload, err := json.Marshal(view.AllSetting)
	if err != nil {
		t.Fatalf("marshal safe settings: %v", err)
	}

	controller := &SettingController{}
	router := gin.New()
	router.POST("/panel/api/setting/update", controller.updateSetting)
	req := httptest.NewRequest(http.MethodPost, "/panel/api/setting/update", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, req)
	if writer.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", writer.Code, writer.Body.String())
	}
	var response struct {
		Success bool `json:"success"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Success {
		t.Fatalf("update failed: %s", writer.Body.String())
	}
	for key, want := range map[string]string{
		"cloudBackupAccessKey": "original-google-client-id",
		"cloudBackupSecretKey": "original-google-refresh-token",
		"cloudBackupEndpoint":  "original-google-client-secret",
	} {
		got := getControllerTestSetting(t, key)
		if got != want {
			t.Errorf("%s = %q, want preserved %q", key, got, want)
		}
	}
}
