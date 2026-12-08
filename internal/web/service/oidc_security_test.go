package service

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/util/netsafe"
)

func TestOIDCHTTPClientBlocksPrivateAddressesByDefault(t *testing.T) {
	transport, ok := oidcHTTPClient(time.Second).Transport.(*http.Transport)
	if !ok || transport.DialContext == nil {
		t.Fatal("OIDC client must use a guarded direct dialer")
	}
	_, err := transport.DialContext(context.Background(), "tcp", "127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "blocked private/internal address") {
		t.Fatalf("private OIDC target was not blocked: %v", err)
	}
}

func TestOIDCHTTPClientAllowsExplicitPrivateIssuerOptIn(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	transport := oidcHTTPClient(time.Second).Transport.(*http.Transport)
	conn, err := transport.DialContext(netsafe.ContextWithAllowPrivate(context.Background(), true), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("explicit private OIDC issuer opt-in should permit a direct dial: %v", err)
	}
	defer conn.Close()
}

func TestNormalizeOIDCConfigRetainsPrivateIssuerOptIn(t *testing.T) {
	config, err := normalizeOIDCConfig(OIDCConfigInput{
		Enabled:             true,
		Issuer:              "https://id.example.test",
		AllowPrivateAddress: true,
		ClientID:            "phoenix",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !config.AllowPrivateAddress {
		t.Fatal("private issuer opt-in was not persisted")
	}
	if !oidcConfigView(config).AllowPrivateAddress {
		t.Fatal("private issuer opt-in was not returned to the settings client")
	}
}
