package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

type resellerMutationResponse struct {
	Success bool   `json:"success"`
	Msg     string `json:"msg"`
}

func postResellerMutation(t *testing.T, router *gin.Engine, path string, payload any) resellerMutationResponse {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST %s: status=%d body=%s", path, w.Code, w.Body.String())
	}
	var response resellerMutationResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("POST %s: invalid JSON response: %v (%s)", path, err, w.Body.String())
	}
	return response
}

// TestTransferredResellerMetadataCanBeEditedDuringTrafficRecovery protects the
// post-transfer repair path. An interrupted source-side traffic poll is not
// evidence that a destination reseller's account record or inbound ownership
// is unsafe to edit, but it must continue to fence quota/ownership-release
// operations until reconciliation completes.
func TestTransferredResellerMetadataCanBeEditedDuringTrafficRecovery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// Reuse the test database bootstrap, but not its reseller-session router:
	// these mutations are issued by the destination administrator.
	setupResellerInboundRouter(t)
	router := gin.New()
	router.Use(sessions.Sessions("phoenix", cookie.NewStore([]byte("reseller-post-transfer-edit-test"))))
	NewResellerController(router.Group("/panel/api/resellers"))

	db := database.GetDB()
	var reseller model.Reseller
	if err := db.Where("username = ?", "sara").First(&reseller).Error; err != nil {
		t.Fatal(err)
	}
	inbound := &model.Inbound{
		UserId:   1,
		Port:     29501,
		Tag:      "transferred-reseller-inbound",
		Protocol: model.VLESS,
		Enable:   true,
		Settings: `{"clients":[]}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.XrayTrafficInFlight{ID: "source-server-poll"}).Error; err != nil {
		t.Fatal(err)
	}

	resellerPathID := strconv.Itoa(reseller.Id)
	update := postResellerMutation(t, router, "/panel/api/resellers/update/"+resellerPathID, map[string]any{
		"username":     reseller.Username,
		"password":     "migrated-password",
		"name":         "Sara after transfer",
		"comment":      "destination metadata",
		"enable":       true,
		"trafficLimit": reseller.TrafficLimit,
		"clientLimit":  reseller.ClientLimit,
		"expiryTime":   reseller.ExpiryTime,
		"pricePerGB":   reseller.PricePerGB,
	})
	if !update.Success {
		t.Fatalf("update was blocked by a recoverable traffic marker: %s", update.Msg)
	}
	if _, err := (&service.ResellerService{}).CheckReseller(reseller.Username, "migrated-password"); err != nil {
		t.Fatalf("updated transferred password cannot authenticate: %v", err)
	}

	reset := postResellerMutation(t, router, "/panel/api/resellers/resetPassword/"+resellerPathID, map[string]string{
		"password": "reset-after-transfer",
	})
	if !reset.Success {
		t.Fatalf("password reset was blocked by a recoverable traffic marker: %s", reset.Msg)
	}
	if _, err := (&service.ResellerService{}).CheckReseller(reseller.Username, "reset-after-transfer"); err != nil {
		t.Fatalf("reset transferred password cannot authenticate: %v", err)
	}

	setInbounds := postResellerMutation(t, router, "/panel/api/resellers/setInbounds", map[string]any{
		"resellerId": reseller.Id,
		"inboundIds": []int{inbound.Id},
	})
	if !setInbounds.Success {
		t.Fatalf("inbound assignment was blocked by a recoverable traffic marker: %s", setInbounds.Msg)
	}
	var mapping model.ResellerInbound
	if err := db.Where("reseller_id = ? AND inbound_id = ?", reseller.Id, inbound.Id).First(&mapping).Error; err != nil {
		t.Fatalf("edited transferred inbound ownership was not saved: %v", err)
	}

	// Releasing ownership remains allocation-sensitive and must still wait for
	// the marker to be reconciled. This confirms the metadata exception does
	// not weaken the accounting fence.
	deleteResponse := postResellerMutation(t, router, "/panel/api/resellers/del/"+resellerPathID, map[string]any{})
	if deleteResponse.Success {
		t.Fatal("deletion bypassed the Xray traffic recovery fence")
	}
	var remaining int64
	if err := db.Model(&model.Reseller{}).Where("id = ?", reseller.Id).Count(&remaining).Error; err != nil || remaining != 1 {
		t.Fatalf("reseller was deleted despite pending traffic recovery: count=%d err=%v", remaining, err)
	}
}
