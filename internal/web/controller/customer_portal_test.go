package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Dark-Sky07/phoenix/internal/database"
)

func TestCustomerPortalRejectsRepeatedAnonymousCredentialAttempts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if err := database.InitDB(filepath.Join(t.TempDir(), "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })

	previous := defaultCustomerPortalLimiter
	defaultCustomerPortalLimiter = newLoginLimiter(2, time.Hour, time.Hour)
	t.Cleanup(func() { defaultCustomerPortalLimiter = previous })

	router := gin.New()
	NewCustomerPortalController(router.Group(""))
	request := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		r.RemoteAddr = "198.51.100.55:4242"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	for i := 0; i < 2; i++ {
		if got := request("/api/portal/login", `{"email":"nobody@example.test","password":"not-the-right-password"}`).Code; got != http.StatusUnauthorized {
			t.Fatalf("failed login %d status = %d, want %d", i+1, got, http.StatusUnauthorized)
		}
	}
	if got := request("/api/portal/login", `{"email":"nobody@example.test","password":"not-the-right-password"}`).Code; got != http.StatusTooManyRequests {
		t.Fatalf("blocked login status = %d, want %d", got, http.StatusTooManyRequests)
	}

	for i := 0; i < 2; i++ {
		if got := request("/api/portal/register", `{"email":"invalid","password":"short"}`).Code; got != http.StatusBadRequest {
			t.Fatalf("failed registration %d status = %d, want %d", i+1, got, http.StatusBadRequest)
		}
	}
	if got := request("/api/portal/register", `{"email":"invalid","password":"short"}`).Code; got != http.StatusTooManyRequests {
		t.Fatalf("blocked registration status = %d, want %d", got, http.StatusTooManyRequests)
	}
}

func TestCustomerPortalOwnsSeparateSessionAndCSRFBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if err := database.InitDB(filepath.Join(t.TempDir(), "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })

	router := gin.New()
	NewCustomerPortalController(router.Group(""))

	register := httptest.NewRequest(http.MethodPost, "/api/portal/register", strings.NewReader(`{"email":"portal@example.test","password":"correct horse battery staple"}`))
	register.Header.Set("Content-Type", "application/json")
	registered := httptest.NewRecorder()
	router.ServeHTTP(registered, register)
	if registered.Code != http.StatusCreated {
		t.Fatalf("registration status = %d, body = %s", registered.Code, registered.Body.String())
	}
	cookies := registered.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != customerPortalCookie || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("portal cookie = %#v", cookies)
	}
	var body struct {
		Success bool `json:"success"`
		Obj     struct {
			CSRF string `json:"csrfToken"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(registered.Body.Bytes(), &body); err != nil || !body.Success || body.Obj.CSRF == "" {
		t.Fatalf("registration response = %#v, err %v", body, err)
	}

	me := httptest.NewRequest(http.MethodGet, "/api/portal/me", nil)
	me.AddCookie(cookies[0])
	meRec := httptest.NewRecorder()
	router.ServeHTTP(meRec, me)
	if meRec.Code != http.StatusOK || strings.Contains(meRec.Body.String(), "PasswordHash") {
		t.Fatalf("me = %d %s", meRec.Code, meRec.Body.String())
	}
	var meBody struct {
		Success bool `json:"success"`
		Obj     struct {
			CSRF string `json:"csrfToken"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(meRec.Body.Bytes(), &meBody); err != nil || !meBody.Success || meBody.Obj.CSRF == "" || meBody.Obj.CSRF == body.Obj.CSRF {
		t.Fatalf("me response = %#v, err %v", meBody, err)
	}

	noCSRF := httptest.NewRequest(http.MethodPost, "/api/portal/logout", nil)
	noCSRF.AddCookie(cookies[0])
	noCSRFRec := httptest.NewRecorder()
	router.ServeHTTP(noCSRFRec, noCSRF)
	if noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("logout without CSRF = %d", noCSRFRec.Code)
	}

	logout := httptest.NewRequest(http.MethodPost, "/api/portal/logout", nil)
	logout.Host = "portal.example.test"
	logout.Header.Set("Origin", "https://portal.example.test")
	logout.Header.Set("X-Phoenix-Customer-CSRF", meBody.Obj.CSRF)
	logout.AddCookie(cookies[0])
	logoutRec := httptest.NewRecorder()
	router.ServeHTTP(logoutRec, logout)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout = %d %s", logoutRec.Code, logoutRec.Body.String())
	}

	stale := httptest.NewRequest(http.MethodGet, "/api/portal/me", nil)
	stale.AddCookie(cookies[0])
	staleRec := httptest.NewRecorder()
	router.ServeHTTP(staleRec, stale)
	if staleRec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked portal session = %d", staleRec.Code)
	}
}
