package singbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/nativeprotocol"
)

func TestNormalizeSettings_ClosesNativeClientEnvelope(t *testing.T) {
	raw := `{
		"certificate":{"source":"panel"},
		"clients":[{
			"email":"alice@example.test","password":"secret","enable":true,
			"subId":"must-not-persist","totalGB":42,"tgId":12,"created_at":123
		}]
	}`
	canonical, settings, err := NormalizeSettings(ProtocolAnyTLS, raw)
	if err != nil {
		t.Fatalf("NormalizeSettings: %v", err)
	}
	if len(settings.Clients) != 1 || settings.Clients[0].Email != "alice@example.test" || settings.Clients[0].Password != "secret" || !settings.Clients[0].Enable {
		t.Fatalf("unexpected normalized clients: %#v", settings.Clients)
	}
	for _, forbidden := range []string{"subId", "totalGB", "tgId", "created_at"} {
		if strings.Contains(canonical, forbidden) {
			t.Fatalf("canonical settings leaked %q: %s", forbidden, canonical)
		}
	}
	if _, err := ParseSettings(ProtocolAnyTLS, canonical); err != nil {
		t.Fatalf("canonical settings must parse strictly: %v", err)
	}
}

func TestNormalizeSettings_RejectsUnmanagedCertificateData(t *testing.T) {
	for _, raw := range []string{
		`{"certificate":{"source":"panel","path":"/etc/secret.pem"},"clients":[{"email":"a","password":"p","enable":true}]}`,
		`{"certificate":{"source":"url","url":"https://example.test/cert"},"clients":[{"email":"a","password":"p","enable":true}]}`,
		`{"certificate":{"source":"panel"},"server_name":"evil.example","clients":[{"email":"a","password":"p","enable":true}]}`,
	} {
		if _, _, err := NormalizeSettings(ProtocolAnyTLS, raw); err == nil {
			t.Fatalf("NormalizeSettings unexpectedly accepted %s", raw)
		}
	}
}

func TestRenderConfig_NativeProtocolsUseClosedSchema(t *testing.T) {
	instances := []Instance{
		{
			ID: 1, Tag: "anytls-1", Protocol: ProtocolAnyTLS, Listen: "0.0.0.0", Port: 9443,
			CertFile: "/managed/cert.pem", KeyFile: "/managed/key.pem", CoverHost: "edge.example.test",
			Settings: Settings{Certificate: mustPanelRef(t), Clients: []Client{{Email: "alice@example.test", Password: "any-secret", Enable: true}}},
		},
		{
			ID: 2, Tag: "naive-2", Protocol: ProtocolNaive, Listen: "0.0.0.0", Port: 9444,
			CertFile: "/managed/cert.pem", KeyFile: "/managed/key.pem", CoverHost: "edge.example.test",
			Settings: Settings{Certificate: mustPanelRef(t), Network: "udp", Clients: []Client{{Email: "bob@example.test", Password: "naive-secret", Enable: true}}},
		},
		{
			ID: 3, Tag: "shadowtls-3", Protocol: ProtocolShadowTLS, Listen: "0.0.0.0", Port: 9445,
			CertFile: "/managed/cover.pem", KeyFile: "/managed/cover.key", CoverHost: "cover.example.test",
			Settings: Settings{CoverCertificate: mustPanelRef(t), Version: 3, Clients: []Client{{Email: "carol@example.test", Password: "shadow-secret", Enable: true}}},
		},
	}
	encoded, err := RenderConfig(instances)
	if err != nil {
		t.Fatalf("RenderConfig: %v", err)
	}
	var config struct {
		Inbounds     []map[string]any          `json:"inbounds"`
		Experimental map[string]map[string]any `json:"experimental"`
	}
	if err := json.Unmarshal(encoded, &config); err != nil {
		t.Fatalf("unmarshal rendered config: %v", err)
	}
	if got := len(config.Inbounds); got != 4 {
		t.Fatalf("inbound count = %d, want public AnyTLS + Naive + ShadowTLS plus synthetic Shadowsocks", got)
	}
	byTag := map[string]map[string]any{}
	for _, inbound := range config.Inbounds {
		if tag, _ := inbound["tag"].(string); tag != "" {
			byTag[tag] = inbound
		}
	}
	if got := byTag["anytls-1"]["type"]; got != "anytls" {
		t.Fatalf("AnyTLS type = %#v", got)
	}
	if tls, ok := byTag["anytls-1"]["tls"].(map[string]any); !ok || tls["certificate_path"] != "/managed/cert.pem" || tls["key_path"] != "/managed/key.pem" {
		t.Fatalf("AnyTLS TLS was not renderer-owned: %#v", byTag["anytls-1"]["tls"])
	}
	if got := byTag["naive-2"]["network"]; got != "udp" {
		t.Fatalf("Naive network = %#v", got)
	}
	shadow := byTag["shadowtls-3"]
	if shadow["detour"] != ShadowShadowsocksInboundTag(3) || shadow["strict_mode"] != true {
		t.Fatalf("ShadowTLS injection config = %#v", shadow)
	}
	if _, ok := byTag[ShadowShadowsocksInboundTag(3)]; !ok {
		t.Fatalf("missing synthetic ShadowTLS Shadowsocks inbound")
	}
	api, ok := config.Experimental["v2ray_api"]
	if !ok || api["listen"] != "127.0.0.1:64591" {
		t.Fatalf("missing fixed loopback v2ray API: %#v", config.Experimental)
	}
}

func mustPanelRef(t *testing.T) nativeprotocol.CertificateRef {
	t.Helper()
	return nativeprotocol.CertificateRef{Source: "panel"}
}
