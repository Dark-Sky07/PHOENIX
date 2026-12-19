package cloudflared

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testTunnelID = "12345678-1234-4234-8234-123456789abc"

func testCredentials(tunnelID string) string {
	return `{"AccountTag":"account","TunnelSecret":"secret-material","TunnelID":"` + tunnelID + `"}`
}

func TestValidateNamedTunnelCredentialsRejectsMismatchedTunnel(t *testing.T) {
	if err := ValidateNamedTunnelCredentials(testTunnelID, testCredentials(testTunnelID)); err != nil {
		t.Fatalf("valid credentials rejected: %v", err)
	}
	if err := ValidateNamedTunnelCredentials(testTunnelID, testCredentials("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")); err == nil {
		t.Fatal("mismatched tunnel credentials were accepted")
	}
	if err := ValidateNamedTunnelCredentials(testTunnelID, `{"AccountTag":"account","TunnelSecret":"secret","TunnelID":"`+testTunnelID+`","unexpected":true}`); err == nil {
		t.Fatal("unknown credential field was accepted")
	}
}

func TestBuildConfigUsesPrivateTLSOriginWithoutEmbeddingSecret(t *testing.T) {
	config, err := buildConfig(testTunnelID, "/private/credentials.json", []Route{{Hostname: "edge.example.com", OriginHost: "127.0.0.1", OriginPort: 8443}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"tunnel: '" + testTunnelID + "'",
		"credentials-file: '/private/credentials.json'",
		"hostname: 'edge.example.com'",
		"service: 'https://127.0.0.1:8443'",
		"noTLSVerify: true",
		"service: http_status:404",
	} {
		if !strings.Contains(config, want) {
			t.Fatalf("generated config missing %q:\n%s", want, config)
		}
	}
	if strings.Contains(config, "secret-material") {
		t.Fatalf("generated config leaked tunnel secret: %s", config)
	}
}

func TestManagerWritesOwnerOnlyFilesAndReportsRegisteredConnection(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "cloudflared-test")
	// The supervisor passes the normal cloudflared argv, but does not invoke a
	// shell itself. This tiny fixture reports the same registration phrase the
	// real connector emits, then stays alive until Manager.Close signals it.
	script := "#!/bin/sh\necho 'Registered tunnel connection connIndex=0' >&2\ntrap 'exit 0' INT TERM\nwhile true; do sleep 1; done\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := New(filepath.Join(dir, "state"), binary)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	desired := []Desired{{
		ID: 1, TunnelID: testTunnelID, Credentials: testCredentials(testTunnelID),
		Routes: []Route{{Hostname: "edge.example.com", OriginHost: "127.0.0.1", OriginPort: 8443}},
	}}
	if err := manager.Reconcile(desired); err != nil {
		t.Fatal(err)
	}
	waitForHealthy := func(stage string) {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			statuses := manager.Statuses()
			if len(statuses) == 1 && statuses[0].State == "healthy" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("connector did not become healthy after %s: %#v", stage, manager.Statuses())
	}
	waitForHealthy("initial start")
	credentialPath := filepath.Join(dir, "state", "tunnel-1", "credentials.json")
	configPath := filepath.Join(dir, "state", "tunnel-1", "config.yml")
	if info, err := os.Stat(credentialPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode = (%v, %v), want 0600", info, err)
	}
	config, err := os.ReadFile(configPath)
	if err != nil || strings.Contains(string(config), "secret-material") {
		t.Fatalf("config unexpectedly exposed credentials: %v %s", err, config)
	}

	manager.RestartAll()
	if statuses := manager.Statuses(); len(statuses) != 0 {
		t.Fatalf("RestartAll retained old connector status: %#v", statuses)
	}
	if err := manager.Reconcile(desired); err != nil {
		t.Fatal(err)
	}
	waitForHealthy("binary replacement")
}
