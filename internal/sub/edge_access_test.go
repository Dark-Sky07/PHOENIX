package sub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestRetiredEdgeMetadataNeverAddsDirectFallback(t *testing.T) {
	stream := map[string]any{edgeAccessSubscriptionFallbackKey: true}
	managed := []any{map[string]any{
		"managedBy": edgeAccessManagedByValue,
		"dest":      "edge.example.com",
		"port":      float64(443),
		"forceTls":  "tls",
		"remark":    "Cloudflare edge",
	}}
	entries := withSubscriptionDirectFallback(stream, managed, "direct.example.com", 443)
	if len(entries) != 1 {
		t.Fatalf("entries length = %d, want no synthetic direct fallback", len(entries))
	}
	if first, _ := entries[0].(map[string]any); first["dest"] != "edge.example.com" {
		t.Fatalf("unexpected managed endpoint: %#v", entries[0])
	}
}

func TestStrictTunnelEmitsOnlyHealthyCloudflareHostname(t *testing.T) {
	initSubDB(t)
	const (
		subID      = "strict-tunnel-subscription"
		email      = "strict-client@example.test"
		clientID   = "769c4f64-e61f-4f9e-879e-55378a7fcbe3"
		edgeHost   = "edge.example.test"
		originHost = "origin.example.test"
		directHost = "direct.example.test"
	)

	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "vless-strict-tunnel",
		Remark:   "VLESS strict tunnel",
		Enable:   true,
		Listen:   "127.0.0.1",
		Port:     8443,
		Protocol: model.VLESS,
		Settings: `{"clients":[{"id":"` + clientID + `","email":"` + email + `","enable":true,"subId":"` + subID + `"}]}`,
		StreamSettings: `{
			"network":"ws",
			"security":"tls",
			"wsSettings":{"path":"/edge","headers":{"Host":"origin.example.test"}},
			"tlsSettings":{"certificates":[{}]}
		}`,
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	seedSubClient(t, inbound, &model.ClientRecord{Email: email, SubID: subID, UUID: clientID, Enable: true})
	connector := &model.CloudflareTunnelConnector{
		Name: "primary", TunnelID: "12345678-1234-4234-8234-123456789abc", CredentialsEncrypted: "encrypted", Enabled: true, Status: "healthy",
	}
	if err := database.GetDB().Create(connector).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}
	if err := database.GetDB().Create(&model.CloudflareTunnelRoute{
		ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: edgeHost, Remark: "Cloudflare Tunnel", PreviousListen: "", Enabled: true,
	}).Error; err != nil {
		t.Fatalf("create route: %v", err)
	}

	textSvc := NewSubService(false, "-ie")
	links, _, _, _, err := textSvc.GetSubs(subID, directHost)
	if err != nil {
		t.Fatalf("GetSubs: %v", err)
	}
	if len(links) != 1 || !strings.Contains(links[0], "@"+edgeHost+":443") || strings.Contains(links[0], directHost) || strings.Contains(links[0], originHost) || strings.Contains(links[0], "127.0.0.1") {
		t.Fatalf("text strict endpoint leaked direct address: %#v", links)
	}

	jsonBody, _, err := NewSubJsonService("", "", "", NewSubService(false, "-ie")).GetJson(subID, directHost)
	if err != nil {
		t.Fatalf("GetJson: %v", err)
	}
	if !strings.Contains(jsonBody, edgeHost) || strings.Contains(jsonBody, directHost) || strings.Contains(jsonBody, originHost) || strings.Contains(jsonBody, "127.0.0.1") {
		t.Fatalf("JSON strict subscription leaked direct endpoint: %s", jsonBody)
	}

	clashBody, _, err := NewSubClashService(false, "", NewSubService(false, "-ie")).GetClash(subID, directHost)
	if err != nil {
		t.Fatalf("GetClash: %v", err)
	}
	if !strings.Contains(clashBody, edgeHost) || strings.Contains(clashBody, directHost) || strings.Contains(clashBody, originHost) || strings.Contains(clashBody, "127.0.0.1") {
		t.Fatalf("Clash strict subscription leaked direct endpoint: %s", clashBody)
	}

	singboxBody, _, err := NewSubSingboxService(NewSubService(false, "-ie")).GetSingbox(subID, directHost)
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	var singboxDoc struct {
		Outbounds []struct {
			Server string `json:"server"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(singboxBody), &singboxDoc); err != nil {
		t.Fatalf("decode sing-box subscription: %v\n%s", err, singboxBody)
	}
	if strings.Contains(singboxBody, directHost) || strings.Contains(singboxBody, originHost) || strings.Contains(singboxBody, "127.0.0.1") {
		t.Fatalf("sing-box strict subscription leaked direct endpoint: %s", singboxBody)
	}
	if len(singboxDoc.Outbounds) != 1 || singboxDoc.Outbounds[0].Server != edgeHost {
		t.Fatalf("sing-box strict endpoints = %#v", singboxDoc.Outbounds)
	}
}

func TestStrictTunnelFailsClosedBeforeConnectorIsHealthy(t *testing.T) {
	initSubDB(t)
	inbound := &model.Inbound{Id: 77, Listen: "127.0.0.1"}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	connector := &model.CloudflareTunnelConnector{Name: "starting", TunnelID: "12345678-1234-4234-8234-123456789abc", CredentialsEncrypted: "encrypted", Enabled: true, Status: "starting"}
	if err := database.GetDB().Create(connector).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.CloudflareTunnelRoute{ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: "edge.example.test", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	endpoints, strict := strictTunnelExternalProxies(inbound)
	if !strict || len(endpoints) != 0 {
		t.Fatalf("unhealthy strict tunnel must withhold all endpoints: strict=%v endpoints=%#v", strict, endpoints)
	}
}

func TestStrictTunnelFailsClosedWhenConnectorIsDisabled(t *testing.T) {
	initSubDB(t)
	inbound := &model.Inbound{Id: 78, Listen: "127.0.0.1"}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	connector := &model.CloudflareTunnelConnector{Name: "disabled", TunnelID: "12345678-1234-4234-8234-123456789abc", CredentialsEncrypted: "encrypted", Enabled: false, Status: "healthy"}
	if err := database.GetDB().Create(connector).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.CloudflareTunnelRoute{ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: "edge.example.test", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	endpoints, strict := strictTunnelExternalProxies(inbound)
	if !strict || len(endpoints) != 0 {
		t.Fatalf("disabled strict tunnel connector must withhold all endpoints: strict=%v endpoints=%#v", strict, endpoints)
	}
}

func TestStrictTunnelFailsClosedForOrphanedRoute(t *testing.T) {
	initSubDB(t)
	inbound := &model.Inbound{Id: 79, Listen: "127.0.0.1"}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	// Routes deliberately have no database foreign key: an older/manual database
	// migration can leave an orphan behind. The subscription lookup must see that
	// row and withhold the normal direct endpoint rather than treating it absent.
	if err := database.GetDB().Create(&model.CloudflareTunnelRoute{ConnectorID: 999, InboundID: inbound.Id, Hostname: "orphan.example.test", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	endpoints, strict := strictTunnelExternalProxies(inbound)
	if !strict || len(endpoints) != 0 {
		t.Fatalf("orphaned strict tunnel route must withhold all endpoints: strict=%v endpoints=%#v", strict, endpoints)
	}
}

func TestManagedEdgeClearsOriginTLSHints(t *testing.T) {
	params := map[string]string{
		"sni":  "origin.example.com",
		"fp":   "chrome",
		"alpn": "h2",
		"pcs":  "origin-cert-pin",
		"ech":  "origin-ech",
	}
	ep := map[string]any{
		"managedBy": edgeAccessManagedByValue,
		"sni":       "edge.example.com",
	}
	applyExternalProxyTLSParams(ep, params, "tls")
	if params["sni"] != "edge.example.com" {
		t.Fatalf("sni = %q, want edge hostname", params["sni"])
	}
	for _, key := range []string{"fp", "alpn", "pcs", "ech"} {
		if _, exists := params[key]; exists {
			t.Fatalf("managed Edge endpoint retained origin TLS hint %q: %#v", key, params)
		}
	}
}

func TestStrictTunnelEndpointClearsOriginHintsAndHost(t *testing.T) {
	ep := map[string]any{
		"managedBy": edgeAccessManagedByValue,
		"sni":       "edge.example.com",
		"host":      "edge.example.com",
	}
	stream := map[string]any{
		"network": "ws",
		"tlsSettings": map[string]any{
			"serverName": "origin.example.com",
			"alpn":       []any{"h2"},
			"settings": map[string]any{
				"fingerprint":          "chrome",
				"pinnedPeerCertSha256": []any{"origin-pin"},
				"echConfigList":        "origin-ech",
			},
		},
		"wsSettings": map[string]any{
			"host":    "origin.example.com",
			"headers": map[string]any{"Host": "origin.example.com"},
		},
	}
	applyExternalProxyTLSToStream(ep, stream, "tls")
	tls := stream["tlsSettings"].(map[string]any)
	if tls["serverName"] != "edge.example.com" {
		t.Fatalf("strict endpoint SNI = %#v, want public Cloudflare hostname", tls)
	}
	if _, exists := tls["alpn"]; exists {
		t.Fatalf("strict endpoint retained origin ALPN: %#v", tls)
	}
	if settings, _ := tls["settings"].(map[string]any); settings != nil {
		if _, exists := settings["fingerprint"]; exists {
			t.Fatalf("strict endpoint retained origin fingerprint: %#v", settings)
		}
		if _, exists := settings["pinnedPeerCertSha256"]; exists {
			t.Fatalf("strict endpoint retained origin certificate pin: %#v", settings)
		}
		if _, exists := settings["echConfigList"]; exists {
			t.Fatalf("strict endpoint retained origin ECH configuration: %#v", settings)
		}
	}
	ws := stream["wsSettings"].(map[string]any)
	if ws["host"] != "edge.example.com" || searchHost(ws["headers"]) != "edge.example.com" {
		t.Fatalf("strict endpoint retained origin WebSocket host: %#v", ws)
	}
}

func TestExternalProxyBuildersSkipMalformedEntries(t *testing.T) {
	svc := &SubService{}
	inbound := &model.Inbound{Remark: "edge", Protocol: model.VMESS}
	base := map[string]any{"tls": "tls"}
	entries := []any{
		"bad-entry",
		map[string]any{"dest": "missing-port.example.com"},
		map[string]any{"dest": "bad-port.example.com", "port": float64(70000)},
		map[string]any{"dest": "edge.example.com", "port": float64(443), "forceTls": "tls", "remark": "Cloudflare edge"},
	}
	links := svc.buildVmessExternalProxyLinks(entries, base, inbound, "client@example.com")
	if strings.Count(links, "vmess://") != 1 {
		t.Fatalf("malformed entries should be skipped without panicking, got %q", links)
	}
}


func TestFilterEnabledExternalProxiesAndEndpoint(t *testing.T) {
	entries := []any{
		map[string]any{"dest": "198.51.100.1", "port": float64(443), "remark": "Implicit"},
		map[string]any{"dest": "198.51.100.2", "port": float64(443), "remark": "Explicit", "enabled": true},
		map[string]any{"dest": "198.51.100.3", "port": float64(443), "remark": "Disabled", "enabled": false},
	}
	filtered := filterEnabledExternalProxies(entries)
	if len(filtered) != 2 {
		t.Fatalf("expected 2 enabled entries, got %d", len(filtered))
	}
	if _, _, _, _, _, ok := externalProxyEndpoint(entries[2]); ok {
		t.Fatalf("expected disabled entry to be rejected by externalProxyEndpoint")
	}
	if _, _, _, _, _, ok := externalProxyEndpoint(entries[0]); !ok {
		t.Fatalf("expected entry without enabled field to default to enabled")
	}
	if _, _, _, _, _, ok := externalProxyEndpoint(entries[1]); !ok {
		t.Fatalf("expected entry with enabled=true to be accepted")
	}
	if len(entries) != 3 {
		t.Fatalf("expected original slice length 3, got %d", len(entries))
	}
}
