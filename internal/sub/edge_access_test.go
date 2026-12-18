package sub

import (
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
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
