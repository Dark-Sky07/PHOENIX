package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGetRemoteIpIgnoresForwardedHeadersFromUntrustedRemote(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.RemoteAddr = "203.0.113.10:12345"
	c.Request.Header.Set("X-Real-IP", "198.51.100.9")
	c.Request.Header.Set("X-Forwarded-For", "198.51.100.8")

	if got := getRemoteIp(c); got != "203.0.113.10" {
		t.Fatalf("remote IP = %q, want request remote address", got)
	}
}

func TestResolveHostOnlyUsesForwardedHostFromTrustedProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newContext := func(remote, host, forwardedHost, realIP string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
		c.Request.RemoteAddr = remote
		c.Request.Host = host
		c.Request.Header.Set("X-Forwarded-Host", forwardedHost)
		c.Request.Header.Set("X-Real-IP", realIP)
		return c
	}
	if got := resolveHost(newContext("203.0.113.10:12345", "panel.example:8443", "attacker.example", "198.51.100.5")); got != "panel.example" {
		t.Fatalf("untrusted forwarded host = %q, want panel.example", got)
	}
	if got := resolveHost(newContext("127.0.0.1:12345", "panel.example:8443", "proxy.example:443", "198.51.100.5")); got != "proxy.example" {
		t.Fatalf("trusted forwarded host = %q, want proxy.example", got)
	}
	if got := resolveHost(newContext("127.0.0.1:12345", "panel.example:8443", "", "198.51.100.5")); got != "panel.example" {
		t.Fatalf("X-Real-IP was used as host = %q, want panel.example", got)
	}
}

func TestGetRemoteIpHonorsForwardedHeadersFromTrustedLoopbackProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Request.RemoteAddr = "127.0.0.1:12345"
	c.Request.Header.Set("X-Forwarded-For", "198.51.100.8, 127.0.0.1")

	if got := getRemoteIp(c); got != "198.51.100.8" {
		t.Fatalf("remote IP = %q, want forwarded client IP", got)
	}
}
