package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/session"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

func TestVPSOptimizerMutationsRejectBearerTokenPrincipals(t *testing.T) {
	gin.SetMode(gin.TestMode)
	writer := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(writer)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/panel/api/server/optimizer/actions", bytes.NewBufferString(`{"action":"clean_package_cache"}`))
	ctx.Set("api_authed", true)
	session.SetAPIAuthUser(ctx, &model.User{Id: 1})

	(&ServerController{}).optimizerAction(ctx)
	if writer.Code != http.StatusForbidden {
		t.Fatalf("bearer token principal reached VPS Optimizer mutation: status=%d body=%s", writer.Code, writer.Body.String())
	}
}

func TestVPSOptimizerActionKeepsSessionOnExpiredReauthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(sessions.Sessions("phoenix", cookie.NewStore([]byte("optimizer-stale-auth-test-secret-key-123456"))))
	controller := &ServerController{}
	router.POST("/panel/api/server/optimizer/actions", func(c *gin.Context) {
		session.SetAPIAuthUser(c, &model.User{Id: 1})
		controller.optimizerAction(c)
	})

	writer := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/panel/api/server/optimizer/actions", bytes.NewBufferString(`{"action":"clean_package_cache"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(writer, request)
	if writer.Code != http.StatusPreconditionRequired || !bytes.Contains(writer.Body.Bytes(), []byte("recent reauthentication required")) {
		t.Fatalf("stale optimizer session status=%d body=%s", writer.Code, writer.Body.String())
	}
}

func TestVPSOptimizerActionRejectsMalformedInputAfterFreshGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(sessions.Sessions("phoenix", cookie.NewStore([]byte("optimizer-input-test-secret-key-123456"))))
	controller := &ServerController{}
	router.POST("/panel/api/server/optimizer/actions", func(c *gin.Context) {
		session.SetAPIAuthUser(c, &model.User{Id: 1})
		session.SetRecentAuthentication(c)
		controller.optimizerAction(c)
	})

	writer := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/panel/api/server/optimizer/actions", bytes.NewBufferString("{not-json"))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(writer, request)
	if writer.Code != http.StatusOK || !bytes.Contains(writer.Body.Bytes(), []byte(`"success":false`)) {
		t.Fatalf("malformed optimizer request status=%d body=%s", writer.Code, writer.Body.String())
	}
}
