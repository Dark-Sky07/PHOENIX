package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/util/json_util"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestNormalizeCleanEgressConfig(t *testing.T) {
	cfg, err := NormalizeCleanEgressConfig(CleanEgressConfig{
		Enabled:           true,
		DomainStrategy:    "UseIPv4",
		TargetOutboundTag: " warp ",
		Categories:        []string{"Google", "google", "openai"},
		CustomDomains:     []string{"https://Example.COM/path", "domain:example.com", "foo.bar."},
		ProbeIntervalMin:  10, // clamped to 60
		CooldownMin:       5,  // clamped to 15
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.TargetOutboundTag != "warp" {
		t.Fatalf("TargetOutboundTag = %q, want warp", cfg.TargetOutboundTag)
	}
	if cfg.ProbeIntervalMin != cleanEgressMinIntervalMin {
		t.Fatalf("ProbeIntervalMin = %d, want %d", cfg.ProbeIntervalMin, cleanEgressMinIntervalMin)
	}
	if cfg.CooldownMin != cleanEgressMinCooldownMin {
		t.Fatalf("CooldownMin = %d, want %d", cfg.CooldownMin, cleanEgressMinCooldownMin)
	}
	if !slices.Equal(cfg.Categories, []string{"google", "openai"}) {
		t.Fatalf("Categories = %v", cfg.Categories)
	}
	if !slices.Equal(cfg.CustomDomains, []string{"example.com", "foo.bar"}) {
		t.Fatalf("CustomDomains = %v", cfg.CustomDomains)
	}

	if _, err := NormalizeCleanEgressConfig(CleanEgressConfig{DomainStrategy: "Invalid"}); err == nil {
		t.Fatal("expected error for invalid domainStrategy")
	}
	if _, err := NormalizeCleanEgressConfig(CleanEgressConfig{Categories: []string{"unknown"}}); err == nil {
		t.Fatal("expected error for unknown category")
	}
	if _, err := NormalizeCleanEgressConfig(CleanEgressConfig{CustomDomains: []string{"not a domain"}}); err == nil {
		t.Fatal("expected error for invalid custom domain")
	}
}

func TestApplyCleanEgressToXrayConfig_DisabledIsNoop(t *testing.T) {
	cfg := &xray.Config{
		OutboundConfigs: json_util.RawMessage(`[{"tag":"direct","protocol":"freedom"}]`),
		RouterConfig:    json_util.RawMessage(`{"rules":[]}`),
		DNSConfig:       json_util.RawMessage(`{"servers":["1.1.1.1"]}`),
	}
	if ApplyCleanEgressToXrayConfig(cfg, DefaultCleanEgressConfig()) {
		t.Fatal("expected disabled clean egress to be a no-op")
	}
}

func TestApplyCleanEgressToXrayConfig_InjectsStrategyDNSAndRule(t *testing.T) {
	cfg := &xray.Config{
		OutboundConfigs: json_util.RawMessage(`[{"tag":"direct","protocol":"freedom","settings":{"noises":[]}},{"tag":"warp","protocol":"wireguard"}]`),
		RouterConfig:    json_util.RawMessage(`{"rules":[{"type":"field","outboundTag":"direct","domain":["domain:keep.me"]}]}`),
		DNSConfig:       json_util.RawMessage(`{"servers":["https+local://1.1.1.1/dns-query"]}`),
	}
	cleanCfg := CleanEgressConfig{
		Enabled:               true,
		DomainStrategy:        CleanEgressStrategyUseIPv4,
		AlignDnsQueryStrategy: true,
		TargetOutboundTag:     "warp",
		Categories:            []string{"google"},
		CustomDomains:         []string{"example.org"},
	}

	if !ApplyCleanEgressToXrayConfig(cfg, cleanCfg) {
		t.Fatal("expected config to be modified")
	}

	var outbounds []map[string]any
	if err := json.Unmarshal(cfg.OutboundConfigs, &outbounds); err != nil {
		t.Fatalf("unmarshal outbounds: %v", err)
	}
	directSettings := outbounds[0]["settings"].(map[string]any)
	if directSettings["domainStrategy"] != "UseIPv4" {
		t.Fatalf("direct domainStrategy = %v, want UseIPv4", directSettings["domainStrategy"])
	}
	if _, ok := directSettings["noises"]; !ok {
		t.Fatal("expected existing direct settings to be preserved")
	}

	var dnsObj map[string]any
	if err := json.Unmarshal(cfg.DNSConfig, &dnsObj); err != nil {
		t.Fatalf("unmarshal dns: %v", err)
	}
	if dnsObj["queryStrategy"] != "UseIPv4" {
		t.Fatalf("dns queryStrategy = %v, want UseIPv4", dnsObj["queryStrategy"])
	}

	var routing map[string]any
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatalf("unmarshal routing: %v", err)
	}
	rules := routing["rules"].([]any)
	if len(rules) != 2 {
		t.Fatalf("len(rules) = %d, want 2", len(rules))
	}
	first := rules[0].(map[string]any)
	if first["ruleTag"] != cleanEgressRuleTag || first["outboundTag"] != "warp" {
		t.Fatalf("unexpected injected rule: %#v", first)
	}

	// Re-applying must be idempotent (no duplicate rule).
	if ApplyCleanEgressToXrayConfig(cfg, cleanCfg) {
		// removing old + re-injecting marks modified, but rule count must stay 2
		var r2 map[string]any
		_ = json.Unmarshal(cfg.RouterConfig, &r2)
		if got := len(r2["rules"].([]any)); got != 2 {
			t.Fatalf("expected idempotent rule count 2, got %d", got)
		}
	}
}

func TestApplyCleanEgressToXrayConfig_MissingOutboundSkipsRule(t *testing.T) {
	cfg := &xray.Config{
		OutboundConfigs: json_util.RawMessage(`[{"tag":"direct","protocol":"freedom"}]`),
		RouterConfig:    json_util.RawMessage(`{"rules":[{"type":"field","ruleTag":"phoenix-clean-egress","outboundTag":"missing"},{"type":"field","outboundTag":"direct","domain":["domain:keep.me"]}]}`),
	}
	cleanCfg := CleanEgressConfig{
		Enabled:           true,
		DomainStrategy:    CleanEgressStrategyUseIPv6,
		TargetOutboundTag: "deleted-warp",
		Categories:        []string{"cloudflare"},
	}

	ApplyCleanEgressToXrayConfig(cfg, cleanCfg)

	var routing map[string]any
	if err := json.Unmarshal(cfg.RouterConfig, &routing); err != nil {
		t.Fatalf("unmarshal routing: %v", err)
	}
	rules := routing["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("expected stale rule to be removed and missing target skipped, got %d rules", len(rules))
	}
}

func TestClassifyProbeResponse(t *testing.T) {
	ok204 := func(code int) bool { return code == http.StatusNoContent }
	ok401 := func(code int) bool { return code == http.StatusUnauthorized }

	if got := ClassifyProbeResponse(204, "", "", "", ok204, nil); got != CleanEgressStatusClean {
		t.Fatalf("204 = %q, want clean", got)
	}
	if got := ClassifyProbeResponse(401, "", "", "", ok401, nil); got != CleanEgressStatusClean {
		t.Fatalf("401 = %q, want clean", got)
	}
	if got := ClassifyProbeResponse(302, "https://www.google.com/sorry/index", "", "", ok204, nil); got != CleanEgressStatusCaptcha {
		t.Fatalf("sorry redirect = %q, want captcha", got)
	}
	if got := ClassifyProbeResponse(403, "", "challenge", "", ok204, nil); got != CleanEgressStatusCaptcha {
		t.Fatalf("cf-mitigated challenge = %q, want captcha", got)
	}
	if got := ClassifyProbeResponse(429, "", "", "", ok204, nil); got != CleanEgressStatusRateLimited {
		t.Fatalf("429 = %q, want rate_limited", got)
	}
	if got := ClassifyProbeResponse(403, "", "", "forbidden", ok204, nil); got != CleanEgressStatusBlocked {
		t.Fatalf("403 = %q, want blocked", got)
	}
	if got := ClassifyProbeResponse(0, "", "", "", ok204, errors.New("context deadline exceeded")); got != CleanEgressStatusTimeout {
		t.Fatalf("timeout = %q, want timeout", got)
	}
}

func TestComputeBackoffDuration(t *testing.T) {
	if got := ComputeBackoffDuration(240, 0); got != 4*time.Hour {
		t.Fatalf("base backoff = %v, want 4h", got)
	}
	if got := ComputeBackoffDuration(240, 1); got != 8*time.Hour {
		t.Fatalf("1st flag backoff = %v, want 8h", got)
	}
	if got := ComputeBackoffDuration(240, 2); got != 16*time.Hour {
		t.Fatalf("2nd flag backoff = %v, want 16h", got)
	}
	if got := ComputeBackoffDuration(1440, 2); got != 24*time.Hour {
		t.Fatalf("capped backoff = %v, want 24h", got)
	}
}

func TestShouldSendCleanEgressAlert_TransitionsAndCooldown(t *testing.T) {
	cfg := CleanEgressConfig{NotifyTelegram: true, CooldownMin: 60}
	now := int64(1_000_000_000)

	// clean -> captcha fires
	if !shouldSendCleanEgressAlert(cfg, CleanEgressState{OverallStatus: CleanEgressStatusClean}, CleanEgressState{OverallStatus: CleanEgressStatusCaptcha}, now) {
		t.Fatal("expected alert on clean -> captcha")
	}
	// same captcha within cooldown suppressed
	if shouldSendCleanEgressAlert(cfg, CleanEgressState{OverallStatus: CleanEgressStatusCaptcha, LastNotifiedAt: now - 10_000, LastNotifiedStatus: CleanEgressStatusCaptcha}, CleanEgressState{OverallStatus: CleanEgressStatusCaptcha}, now) {
		t.Fatal("expected alert suppression during cooldown")
	}
	// captcha -> clean recovery fires after cooldown
	if !shouldSendCleanEgressAlert(cfg, CleanEgressState{OverallStatus: CleanEgressStatusCaptcha, LastNotifiedAt: now - int64(61*time.Minute/time.Millisecond), LastNotifiedStatus: CleanEgressStatusCaptcha}, CleanEgressState{OverallStatus: CleanEgressStatusClean}, now) {
		t.Fatal("expected recovery alert after cooldown")
	}
	// disabled alerts never fire
	cfg.NotifyTelegram = false
	if shouldSendCleanEgressAlert(cfg, CleanEgressState{OverallStatus: CleanEgressStatusClean}, CleanEgressState{OverallStatus: CleanEgressStatusCaptcha}, now) {
		t.Fatal("expected no alert when NotifyTelegram is false")
	}
}
