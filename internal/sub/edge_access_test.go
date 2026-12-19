package sub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
)

func TestWithSubscriptionDirectFallbackOnlyForManagedEdge(t *testing.T) {
	stream := map[string]any{edgeAccessSubscriptionFallbackKey: true}
	managed := []any{map[string]any{
		"managedBy": edgeAccessManagedByValue,
		"dest":      "edge.example.com",
		"port":      float64(443),
		"forceTls":  "tls",
		"remark":    "Cloudflare edge",
	}}
	entries := withSubscriptionDirectFallback(stream, managed, "direct.example.com", 443)
	if len(entries) != 2 {
		t.Fatalf("entries length = %d, want direct fallback plus Edge endpoint", len(entries))
	}
	fallback, ok := entries[1].(map[string]any)
	if !ok || fallback["dest"] != "direct.example.com" || fallback["remark"] != edgeAccessDirectFallbackRemark {
		t.Fatalf("unexpected fallback: %#v", entries[1])
	}
	if first, _ := entries[0].(map[string]any); first["dest"] != "edge.example.com" {
		t.Fatalf("Cloudflare route must remain first: %#v", entries[0])
	}

	manual := []any{map[string]any{"dest": "manual.example.com", "port": float64(443)}}
	entries = withSubscriptionDirectFallback(stream, manual, "direct.example.com", 443)
	if len(entries) != 1 {
		t.Fatalf("manual external proxy entries must preserve existing semantics, got %d entries", len(entries))
	}
}

func TestStageEmitsCloudflareAndDirectEndpointsInSubscriptions(t *testing.T) {
	initSubDB(t)
	const (
		subID      = "edge-subscription"
		email      = "edge-client@example.test"
		clientID   = "769c4f64-e61f-4f9e-879e-55378a7fcbe3"
		edgeHost   = "edge.example.test"
		directHost = "direct.example.test"
	)

	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "vless-edge-subscription",
		Remark:   "VLESS Edge",
		Enable:   true,
		Port:     443,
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

	staged, err := (&service.EdgeAccessService{}).Stage(service.EdgeAccessStageInput{
		InboundID: inbound.Id,
		Hostname:  edgeHost,
		Remark:    "Cloudflare edge",
	})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if len(staged.Profiles) != 1 || staged.Profiles[0].Hostname != edgeHost || !staged.DirectFallback {
		t.Fatalf("staged profile response = %#v", staged)
	}

	// Reload from the database before rendering: this proves that every
	// subscription format consumes the durable Stage metadata rather than the
	// service's in-memory response object.
	var stored model.Inbound
	if err := database.GetDB().First(&stored, inbound.Id).Error; err != nil {
		t.Fatalf("reload staged inbound: %v", err)
	}
	if !strings.Contains(stored.StreamSettings, `"externalProxy"`) || !strings.Contains(stored.StreamSettings, `"subscriptionFallback":true`) {
		t.Fatalf("staged stream settings = %s", stored.StreamSettings)
	}

	textSvc := NewSubService(false, "-ie")
	links, _, _, _, err := textSvc.GetSubs(subID, directHost)
	if err != nil {
		t.Fatalf("GetSubs: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("text link records = %d, want 1: %#v", len(links), links)
	}
	textEndpoints := strings.Split(links[0], "\n")
	if len(textEndpoints) != 2 || !strings.Contains(textEndpoints[0], "@"+edgeHost+":443") || !strings.Contains(textEndpoints[1], "@"+directHost+":443") {
		t.Fatalf("text endpoints = %#v; want Edge then direct fallback", textEndpoints)
	}

	jsonBody, _, err := NewSubJsonService("", "", "", NewSubService(false, "-ie")).GetJson(subID, directHost)
	if err != nil {
		t.Fatalf("GetJson: %v", err)
	}
	if !strings.Contains(jsonBody, edgeHost) || !strings.Contains(jsonBody, directHost) {
		t.Fatalf("JSON subscription omitted Edge or direct endpoint: %s", jsonBody)
	}

	clashBody, _, err := NewSubClashService(false, "", NewSubService(false, "-ie")).GetClash(subID, directHost)
	if err != nil {
		t.Fatalf("GetClash: %v", err)
	}
	if !strings.Contains(clashBody, edgeHost) || !strings.Contains(clashBody, directHost) {
		t.Fatalf("Clash subscription omitted Edge or direct endpoint: %s", clashBody)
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
	if len(singboxDoc.Outbounds) != 2 || singboxDoc.Outbounds[0].Server != edgeHost || singboxDoc.Outbounds[1].Server != directHost {
		t.Fatalf("sing-box endpoints = %#v; want Edge then direct fallback", singboxDoc.Outbounds)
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
