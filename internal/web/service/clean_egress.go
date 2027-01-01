package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/util/json_util"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

const (
	cleanEgressConfigSettingKey = "cleanEgressConfig"
	cleanEgressStateSettingKey  = "cleanEgressState"
	cleanEgressRuleTag          = "phoenix-clean-egress"

	CleanEgressStrategyAsIs    = "AsIs"
	CleanEgressStrategyUseIPv4 = "UseIPv4"
	CleanEgressStrategyUseIPv6 = "UseIPv6"

	CleanEgressStatusClean       = "clean"
	CleanEgressStatusCaptcha     = "captcha"
	CleanEgressStatusBlocked     = "blocked"
	CleanEgressStatusRateLimited = "rate_limited"
	CleanEgressStatusTimeout     = "timeout"
	CleanEgressStatusUnknown     = "unknown"

	cleanEgressDefaultIntervalMin = 240
	cleanEgressMinIntervalMin     = 60
	cleanEgressMaxIntervalMin     = 1440
	cleanEgressDefaultCooldownMin = 60
	cleanEgressMinCooldownMin     = 15
	cleanEgressMaxCooldownMin     = 1440
	cleanEgressProbeTimeout       = 8 * time.Second
	cleanEgressMaxBodySampleBytes = 4096
)

var (
	// ErrCleanEgressProbeInProgress is returned when a reputation probe is already running.
	ErrCleanEgressProbeInProgress = errors.New("clean egress reputation probe already in progress")

	cleanEgressDomainRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

	cleanEgressMu       sync.Mutex
	cleanEgressInFlight atomic.Bool

	cleanEgressCategoryDomains = map[string][]string{
		"google": {
			"domain:google.com",
			"domain:gstatic.com",
			"domain:recaptcha.net",
			"domain:googleusercontent.com",
		},
		"cloudflare": {
			"domain:cloudflare.com",
			"domain:challenges.cloudflare.com",
			"domain:turnstile.cloudflare.com",
		},
		"openai": {
			"domain:openai.com",
			"domain:chatgpt.com",
			"domain:oaistatic.com",
			"domain:oaiusercontent.com",
		},
	}

	cleanEgressCategoryOrder = []string{"google", "cloudflare", "openai"}
)

type cleanEgressProbeSpec struct {
	Category string
	URL      string
	Method   string
	AcceptOK func(code int) bool
}

var cleanEgressProbeSpecs = []cleanEgressProbeSpec{
	{
		Category: "google",
		URL:      "https://www.google.com/generate_204",
		Method:   http.MethodGet,
		AcceptOK: func(code int) bool { return code == http.StatusNoContent || code == http.StatusOK },
	},
	{
		Category: "cloudflare",
		URL:      "https://www.cloudflare.com/cdn-cgi/trace",
		Method:   http.MethodGet,
		AcceptOK: func(code int) bool { return code == http.StatusOK },
	},
	{
		Category: "openai",
		URL:      "https://api.openai.com/v1/models",
		Method:   http.MethodGet,
		// api.openai.com returns 401 when unauthenticated on a clean IP; 403/429/challenge indicates restriction.
		AcceptOK: func(code int) bool { return code == http.StatusUnauthorized || code == http.StatusOK },
	},
}

// CleanEgressConfig controls Xray-native anti-CAPTCHA routing, dual-stack preference,
// and conservative egress reputation probing.
type CleanEgressConfig struct {
	Enabled               bool     `json:"enabled"`
	DomainStrategy        string   `json:"domainStrategy"`
	AlignDnsQueryStrategy bool     `json:"alignDnsQueryStrategy"`
	TargetOutboundTag     string   `json:"targetOutboundTag"`
	Categories            []string `json:"categories"`
	CustomDomains         []string `json:"customDomains"`
	ProbeIntervalMin      int      `json:"probeIntervalMin"`
	NotifyTelegram        bool     `json:"notifyTelegram"`
	CooldownMin           int      `json:"cooldownMin"`
}

// CleanEgressTargetResult captures the outcome of probing a single target over one IP stack.
type CleanEgressTargetResult struct {
	Target     string `json:"target"`
	Stack      string `json:"stack"`
	Status     string `json:"status"`
	StatusCode int    `json:"statusCode,omitempty"`
	LatencyMs  int64  `json:"latencyMs,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// CleanEgressState holds the last recorded probe results and backoff/notification state.
type CleanEgressState struct {
	OverallStatus      string                    `json:"overallStatus"`
	IPv4Status         string                    `json:"ipv4Status"`
	IPv6Status         string                    `json:"ipv6Status"`
	LastCheckedAt      int64                     `json:"lastCheckedAt"`
	LastNotifiedAt     int64                     `json:"lastNotifiedAt"`
	LastNotifiedStatus string                    `json:"lastNotifiedStatus,omitempty"`
	ConsecutiveFlagged int                       `json:"consecutiveFlagged"`
	NextCheckAfter     int64                     `json:"nextCheckAfter"`
	Recommendation     string                    `json:"recommendation,omitempty"`
	Results            []CleanEgressTargetResult `json:"results"`
}

// CleanEgressResponse is returned by the panel API.
type CleanEgressResponse struct {
	Config        CleanEgressConfig `json:"config"`
	State         CleanEgressState  `json:"state"`
	OutboundTags  []string          `json:"outboundTags"`
	TelegramReady bool              `json:"telegramReady"`
}

// CleanEgressService manages Anti-CAPTCHA / Clean Egress configuration,
// Xray-native config injection, conservative reputation probing, and alerts.
type CleanEgressService struct {
	settingService SettingService
}

// DefaultCleanEgressConfig returns the safe disabled-by-default configuration.
func DefaultCleanEgressConfig() CleanEgressConfig {
	return CleanEgressConfig{
		Enabled:               false,
		DomainStrategy:        CleanEgressStrategyAsIs,
		AlignDnsQueryStrategy: true,
		TargetOutboundTag:     "",
		Categories:            []string{"google", "cloudflare", "openai"},
		CustomDomains:         []string{},
		ProbeIntervalMin:      cleanEgressDefaultIntervalMin,
		NotifyTelegram:        false,
		CooldownMin:           cleanEgressDefaultCooldownMin,
	}
}

func defaultCleanEgressState() CleanEgressState {
	return CleanEgressState{
		OverallStatus: CleanEgressStatusUnknown,
		IPv4Status:    CleanEgressStatusUnknown,
		IPv6Status:    CleanEgressStatusUnknown,
		Results:       []CleanEgressTargetResult{},
	}
}

// NormalizeCleanEgressConfig validates and normalizes user-supplied config.
func NormalizeCleanEgressConfig(cfg CleanEgressConfig) (CleanEgressConfig, error) {
	out := cfg
	out.DomainStrategy = strings.TrimSpace(out.DomainStrategy)
	switch out.DomainStrategy {
	case "", CleanEgressStrategyAsIs:
		out.DomainStrategy = CleanEgressStrategyAsIs
	case CleanEgressStrategyUseIPv4, CleanEgressStrategyUseIPv6:
		// valid
	default:
		return CleanEgressConfig{}, fmt.Errorf("invalid domainStrategy %q (expected AsIs, UseIPv4, or UseIPv6)", out.DomainStrategy)
	}

	out.TargetOutboundTag = strings.TrimSpace(out.TargetOutboundTag)

	seenCats := make(map[string]struct{}, len(out.Categories))
	cats := make([]string, 0, len(out.Categories))
	for _, raw := range out.Categories {
		cat := strings.ToLower(strings.TrimSpace(raw))
		if cat == "" {
			continue
		}
		if _, ok := cleanEgressCategoryDomains[cat]; !ok {
			return CleanEgressConfig{}, fmt.Errorf("unknown category %q", raw)
		}
		if _, dup := seenCats[cat]; !dup {
			seenCats[cat] = struct{}{}
			cats = append(cats, cat)
		}
	}
	out.Categories = cats

	seenDomains := make(map[string]struct{}, len(out.CustomDomains))
	domains := make([]string, 0, len(out.CustomDomains))
	for _, raw := range out.CustomDomains {
		d := normalizeCleanEgressDomain(raw)
		if d == "" {
			continue
		}
		if !cleanEgressDomainRE.MatchString(d) {
			return CleanEgressConfig{}, fmt.Errorf("invalid custom domain %q", raw)
		}
		if _, dup := seenDomains[d]; !dup {
			seenDomains[d] = struct{}{}
			domains = append(domains, d)
		}
	}
	out.CustomDomains = domains

	if out.ProbeIntervalMin <= 0 {
		out.ProbeIntervalMin = cleanEgressDefaultIntervalMin
	} else if out.ProbeIntervalMin < cleanEgressMinIntervalMin {
		out.ProbeIntervalMin = cleanEgressMinIntervalMin
	} else if out.ProbeIntervalMin > cleanEgressMaxIntervalMin {
		out.ProbeIntervalMin = cleanEgressMaxIntervalMin
	}

	if out.CooldownMin <= 0 {
		out.CooldownMin = cleanEgressDefaultCooldownMin
	} else if out.CooldownMin < cleanEgressMinCooldownMin {
		out.CooldownMin = cleanEgressMinCooldownMin
	} else if out.CooldownMin > cleanEgressMaxCooldownMin {
		out.CooldownMin = cleanEgressMaxCooldownMin
	}

	return out, nil
}

func normalizeCleanEgressDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "domain:")
	d = strings.TrimPrefix(d, "full:")
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	d = strings.TrimPrefix(d, "*.")
	d = strings.TrimRight(d, ".")
	if idx := strings.IndexByte(d, '/'); idx >= 0 {
		d = d[:idx]
	}
	return strings.TrimSpace(d)
}

// CollectCleanEgressDomains builds the deduplicated Xray routing domain list.
func CollectCleanEgressDomains(cfg CleanEgressConfig) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	add := func(entry string) {
		if entry == "" {
			return
		}
		if _, ok := seen[entry]; ok {
			return
		}
		seen[entry] = struct{}{}
		out = append(out, entry)
	}
	for _, cat := range cleanEgressCategoryOrder {
		if slices.Contains(cfg.Categories, cat) {
			for _, d := range cleanEgressCategoryDomains[cat] {
				add(d)
			}
		}
	}
	for _, d := range cfg.CustomDomains {
		norm := normalizeCleanEgressDomain(d)
		if norm != "" && cleanEgressDomainRE.MatchString(norm) {
			add("domain:" + norm)
		}
	}
	return out
}

// GetConfig loads the persisted Clean Egress configuration (defaults if unset).
func (s *CleanEgressService) GetConfig() CleanEgressConfig {
	raw, err := s.settingService.getString(cleanEgressConfigSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return DefaultCleanEgressConfig()
	}
	var cfg CleanEgressConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return DefaultCleanEgressConfig()
	}
	norm, err := NormalizeCleanEgressConfig(cfg)
	if err != nil {
		return DefaultCleanEgressConfig()
	}
	return norm
}

// SaveConfig validates and persists the Clean Egress configuration.
func (s *CleanEgressService) SaveConfig(cfg CleanEgressConfig) (CleanEgressConfig, error) {
	norm, err := NormalizeCleanEgressConfig(cfg)
	if err != nil {
		return CleanEgressConfig{}, err
	}
	data, err := json.Marshal(norm)
	if err != nil {
		return CleanEgressConfig{}, err
	}
	if err := s.settingService.saveSetting(cleanEgressConfigSettingKey, string(data)); err != nil {
		return CleanEgressConfig{}, err
	}
	return norm, nil
}

// GetState loads the persisted probe state.
func (s *CleanEgressService) GetState() CleanEgressState {
	cleanEgressMu.Lock()
	defer cleanEgressMu.Unlock()
	return s.getStateLocked()
}

func (s *CleanEgressService) getStateLocked() CleanEgressState {
	raw, err := s.settingService.getString(cleanEgressStateSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return defaultCleanEgressState()
	}
	var st CleanEgressState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return defaultCleanEgressState()
	}
	if st.OverallStatus == "" {
		st.OverallStatus = CleanEgressStatusUnknown
	}
	if st.IPv4Status == "" {
		st.IPv4Status = CleanEgressStatusUnknown
	}
	if st.IPv6Status == "" {
		st.IPv6Status = CleanEgressStatusUnknown
	}
	if st.Results == nil {
		st.Results = []CleanEgressTargetResult{}
	}
	return st
}

func (s *CleanEgressService) saveStateLocked(st CleanEgressState) {
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	if err := s.settingService.saveSetting(cleanEgressStateSettingKey, string(data)); err != nil {
		logger.Warningf("clean egress: failed to persist state: %v", err)
	}
}

// Status returns config, state, available outbound tags, and Telegram readiness.
func (s *CleanEgressService) Status() *CleanEgressResponse {
	cfg := s.GetConfig()
	st := s.GetState()
	tags := s.availableOutboundTags()
	tgEnabled, _ := s.settingService.GetTgbotEnabled()
	tgToken, _ := s.settingService.GetTgBotToken()
	tgChats, _ := s.settingService.GetTgBotChatId()
	tgReady := tgEnabled && strings.TrimSpace(tgToken) != "" && strings.TrimSpace(tgChats) != ""
	return &CleanEgressResponse{
		Config:        cfg,
		State:         st,
		OutboundTags:  tags,
		TelegramReady: tgReady,
	}
}

func (s *CleanEgressService) availableOutboundTags() []string {
	tpl, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return []string{}
	}
	tpl = UnwrapXrayTemplateConfig(tpl)
	var parsed struct {
		Outbounds []struct {
			Tag string `json:"tag"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(tpl), &parsed); err != nil {
		return []string{}
	}
	seen := make(map[string]struct{}, len(parsed.Outbounds))
	tags := make([]string, 0, len(parsed.Outbounds))
	for _, ob := range parsed.Outbounds {
		tag := strings.TrimSpace(ob.Tag)
		if tag == "" || tag == "blocked" {
			continue
		}
		if _, dup := seen[tag]; !dup {
			seen[tag] = struct{}{}
			tags = append(tags, tag)
		}
	}
	return tags
}

// ApplyCleanEgressToXrayConfig applies Clean Egress domainStrategy, DNS queryStrategy,
// and targeted routing rules to the runtime Xray config without mutating the admin template.
// It returns true if the config was modified.
func ApplyCleanEgressToXrayConfig(cfg *xray.Config, cleanCfg CleanEgressConfig) bool {
	if cfg == nil || !cleanCfg.Enabled {
		return false
	}
	modified := false

	// 1. Apply domainStrategy on the "direct" freedom outbound (preserving existing settings).
	var outbounds []map[string]any
	outboundTagSet := make(map[string]struct{})
	if len(cfg.OutboundConfigs) > 0 && json.Unmarshal(cfg.OutboundConfigs, &outbounds) == nil {
		directUpdated := false
		for _, ob := range outbounds {
			tag, _ := ob["tag"].(string)
			tag = strings.TrimSpace(tag)
			if tag != "" {
				outboundTagSet[tag] = struct{}{}
			}
			if tag == "direct" && cleanCfg.DomainStrategy != "" {
				proto, _ := ob["protocol"].(string)
				if proto == "" || proto == "freedom" {
					settingsMap, _ := ob["settings"].(map[string]any)
					if settingsMap == nil {
						settingsMap = make(map[string]any)
					}
					if prev, _ := settingsMap["domainStrategy"].(string); prev != cleanCfg.DomainStrategy {
						settingsMap["domainStrategy"] = cleanCfg.DomainStrategy
						ob["settings"] = settingsMap
						directUpdated = true
					}
				}
			}
		}
		if directUpdated {
			if raw, err := json.Marshal(outbounds); err == nil {
				cfg.OutboundConfigs = json_util.RawMessage(raw)
				modified = true
			}
		}
	}

	// 2. Align Xray-native DNS queryStrategy without touching host /etc/systemd/resolved.conf.
	if cleanCfg.AlignDnsQueryStrategy && cleanCfg.DomainStrategy != "" && len(cfg.DNSConfig) > 0 {
		var dnsObj map[string]any
		if err := json.Unmarshal(cfg.DNSConfig, &dnsObj); err == nil && dnsObj != nil {
			if prev, _ := dnsObj["queryStrategy"].(string); prev != cleanCfg.DomainStrategy {
				dnsObj["queryStrategy"] = cleanCfg.DomainStrategy
				if raw, err := json.Marshal(dnsObj); err == nil {
					cfg.DNSConfig = json_util.RawMessage(raw)
					modified = true
				}
			}
		}
	}

	// 3. Inject (or safely skip) the clean-egress routing rule.
	targetTag := strings.TrimSpace(cleanCfg.TargetOutboundTag)
	if len(cfg.RouterConfig) > 0 {
		var routing map[string]any
		if err := json.Unmarshal(cfg.RouterConfig, &routing); err == nil && routing != nil {
			var existingRules []any
			if rawRules, ok := routing["rules"].([]any); ok {
				existingRules = rawRules
			}
			filtered := make([]any, 0, len(existingRules))
			removedOld := false
			for _, r := range existingRules {
				rm, ok := r.(map[string]any)
				if ok {
					if rt, _ := rm["ruleTag"].(string); rt == cleanEgressRuleTag {
						removedOld = true
						continue
					}
				}
				filtered = append(filtered, r)
			}

			domains := CollectCleanEgressDomains(cleanCfg)
			injected := false
			if targetTag != "" && len(domains) > 0 {
				if _, exists := outboundTagSet[targetTag]; exists {
					rule := map[string]any{
						"type":        "field",
						"ruleTag":     cleanEgressRuleTag,
						"domain":      domains,
						"outboundTag": targetTag,
					}
					filtered = append([]any{rule}, filtered...)
					injected = true
				} else {
					logger.Warningf("clean egress: target outbound %q not found in Xray config; skipping routing rule to avoid invalid config", targetTag)
				}
			}

			if removedOld || injected {
				routing["rules"] = filtered
				if raw, err := json.Marshal(routing); err == nil {
					cfg.RouterConfig = json_util.RawMessage(raw)
					modified = true
				}
			}
		}
	}

	return modified
}

// ClassifyProbeResponse maps an HTTP probe outcome to a clean reputation status.
func ClassifyProbeResponse(statusCode int, location string, cfMitigated string, bodySample string, acceptOK func(int) bool, probeErr error) string {
	if probeErr != nil {
		if ne, ok := probeErr.(net.Error); ok && ne.Timeout() {
			return CleanEgressStatusTimeout
		}
		lower := strings.ToLower(probeErr.Error())
		if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") {
			return CleanEgressStatusTimeout
		}
		return CleanEgressStatusUnknown
	}

	cf := strings.ToLower(strings.TrimSpace(cfMitigated))
	loc := strings.ToLower(strings.TrimSpace(location))
	body := strings.ToLower(bodySample)

	if strings.Contains(cf, "challenge") ||
		strings.Contains(loc, "/sorry/") ||
		strings.Contains(body, "just a moment") ||
		strings.Contains(body, "challenges.cloudflare.com") ||
		strings.Contains(body, "recaptcha") ||
		strings.Contains(body, "hcaptcha") ||
		strings.Contains(body, "turnstile") ||
		strings.Contains(body, "unusual traffic") {
		return CleanEgressStatusCaptcha
	}

	if statusCode == http.StatusTooManyRequests {
		return CleanEgressStatusRateLimited
	}
	if statusCode == http.StatusForbidden || statusCode == http.StatusUnavailableForLegalReasons {
		return CleanEgressStatusBlocked
	}
	if acceptOK != nil && acceptOK(statusCode) {
		return CleanEgressStatusClean
	}
	if statusCode >= 200 && statusCode < 400 {
		return CleanEgressStatusClean
	}
	return CleanEgressStatusUnknown
}

func worstEgressStatus(statuses []string) string {
	if len(statuses) == 0 {
		return CleanEgressStatusUnknown
	}
	priority := func(s string) int {
		switch s {
		case CleanEgressStatusCaptcha:
			return 5
		case CleanEgressStatusBlocked:
			return 4
		case CleanEgressStatusRateLimited:
			return 3
		case CleanEgressStatusTimeout:
			return 2
		case CleanEgressStatusClean:
			return 1
		default:
			return 0
		}
	}
	best := statuses[0]
	for _, s := range statuses[1:] {
		if priority(s) > priority(best) {
			best = s
		}
	}
	return best
}

func isFlaggedEgressStatus(status string) bool {
	return status == CleanEgressStatusCaptcha ||
		status == CleanEgressStatusBlocked ||
		status == CleanEgressStatusRateLimited
}

// ComputeBackoffDuration scales probe interval conservatively when flagged.
func ComputeBackoffDuration(baseIntervalMin int, consecutiveFlagged int) time.Duration {
	if baseIntervalMin < cleanEgressMinIntervalMin {
		baseIntervalMin = cleanEgressDefaultIntervalMin
	}
	base := time.Duration(baseIntervalMin) * time.Minute
	if consecutiveFlagged <= 0 {
		return base
	}
	mult := 1 << min(consecutiveFlagged, 2) // 2x, 4x
	dur := base * time.Duration(mult)
	maxDur := 24 * time.Hour
	if dur > maxDur {
		return maxDur
	}
	return dur
}

func buildCleanEgressRecommendation(ipv4Status, ipv6Status string) string {
	v4Bad := isFlaggedEgressStatus(ipv4Status)
	v6Bad := isFlaggedEgressStatus(ipv6Status)
	if v6Bad && ipv4Status == CleanEgressStatusClean {
		return "IPv6 egress appears flagged while IPv4 is clean. Consider setting Domain Strategy to UseIPv4."
	}
	if v4Bad && ipv6Status == CleanEgressStatusClean {
		return "IPv4 egress appears flagged while IPv6 is clean. Consider setting Domain Strategy to UseIPv6."
	}
	if v4Bad || v6Bad {
		return "Direct egress appears flagged for CAPTCHA or rate limits. Route affected categories through a clean outbound (e.g., WARP or secondary VPS)."
	}
	return ""
}

func newStackHTTPClient(network string, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: timeout,
		DisableKeepAlives:   true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func probeSingleTarget(ctx context.Context, client *http.Client, stack string, spec cleanEgressProbeSpec) CleanEgressTargetResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, spec.Method, spec.URL, nil)
	if err != nil {
		return CleanEgressTargetResult{Target: spec.Category, Stack: stack, Status: CleanEgressStatusUnknown, Detail: err.Error()}
	}
	req.Header.Set("User-Agent", "PHOENIX-EgressProbe/1.0")
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return CleanEgressTargetResult{
			Target:    spec.Category,
			Stack:     stack,
			Status:    ClassifyProbeResponse(0, "", "", "", spec.AcceptOK, err),
			LatencyMs: latency,
			Detail:    err.Error(),
		}
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, cleanEgressMaxBodySampleBytes))
	status := ClassifyProbeResponse(
		resp.StatusCode,
		resp.Header.Get("Location"),
		resp.Header.Get("cf-mitigated"),
		string(bodyBytes),
		spec.AcceptOK,
		nil,
	)
	return CleanEgressTargetResult{
		Target:     spec.Category,
		Stack:      stack,
		Status:     status,
		StatusCode: resp.StatusCode,
		LatencyMs:  latency,
	}
}

// RunScheduledIfDue executes a reputation probe only when enabled and past NextCheckAfter.
func (s *CleanEgressService) RunScheduledIfDue() {
	cfg := s.GetConfig()
	if !cfg.Enabled {
		return
	}
	st := s.GetState()
	now := time.Now().UnixMilli()
	if st.NextCheckAfter > 0 && now < st.NextCheckAfter {
		return
	}
	if _, err := s.ProbeNow(false); err != nil && !errors.Is(err, ErrCleanEgressProbeInProgress) {
		logger.Warningf("clean egress probe warning: %v", err)
	}
}

// ProbeNow probes both IPv4 and IPv6 direct egress stacks against lightweight targets,
// updates persisted status with backoff, and emits Telegram alerts on transitions only.
func (s *CleanEgressService) ProbeNow(force bool) (*CleanEgressResponse, error) {
	if !cleanEgressInFlight.CompareAndSwap(false, true) {
		return nil, ErrCleanEgressProbeInProgress
	}
	defer cleanEgressInFlight.Store(false)

	cfg := s.GetConfig()
	ctx, cancel := context.WithTimeout(context.Background(), cleanEgressProbeTimeout*3)
	defer cancel()

	v4Client := newStackHTTPClient("tcp4", cleanEgressProbeTimeout)
	v6Client := newStackHTTPClient("tcp6", cleanEgressProbeTimeout)

	results := make([]CleanEgressTargetResult, 0, len(cleanEgressProbeSpecs)*2)
	v4Statuses := make([]string, 0, len(cleanEgressProbeSpecs))
	v6Statuses := make([]string, 0, len(cleanEgressProbeSpecs))

	for _, spec := range cleanEgressProbeSpecs {
		r4 := probeSingleTarget(ctx, v4Client, "ipv4", spec)
		results = append(results, r4)
		v4Statuses = append(v4Statuses, r4.Status)

		r6 := probeSingleTarget(ctx, v6Client, "ipv6", spec)
		results = append(results, r6)
		v6Statuses = append(v6Statuses, r6.Status)
	}

	v4Overall := worstEgressStatus(v4Statuses)
	v6Overall := worstEgressStatus(v6Statuses)
	overall := worstEgressStatus([]string{v4Overall, v6Overall})
	nowMs := time.Now().UnixMilli()

	cleanEgressMu.Lock()
	prev := s.getStateLocked()
	consecutiveFlagged := 0
	if isFlaggedEgressStatus(overall) {
		consecutiveFlagged = prev.ConsecutiveFlagged + 1
	}
	nextDelay := ComputeBackoffDuration(cfg.ProbeIntervalMin, consecutiveFlagged)
	nextState := CleanEgressState{
		OverallStatus:      overall,
		IPv4Status:         v4Overall,
		IPv6Status:         v6Overall,
		LastCheckedAt:      nowMs,
		LastNotifiedAt:     prev.LastNotifiedAt,
		LastNotifiedStatus: prev.LastNotifiedStatus,
		ConsecutiveFlagged: consecutiveFlagged,
		NextCheckAfter:     nowMs + nextDelay.Milliseconds(),
		Recommendation:     buildCleanEgressRecommendation(v4Overall, v6Overall),
		Results:            results,
	}

	shouldNotify := shouldSendCleanEgressAlert(cfg, prev, nextState, nowMs)
	if shouldNotify {
		nextState.LastNotifiedAt = nowMs
		nextState.LastNotifiedStatus = overall
	}
	s.saveStateLocked(nextState)
	cleanEgressMu.Unlock()

	if shouldNotify {
		s.sendTelegramAlert(nextState)
	}

	return s.Status(), nil
}

func shouldSendCleanEgressAlert(cfg CleanEgressConfig, prev CleanEgressState, next CleanEgressState, nowMs int64) bool {
	if !cfg.NotifyTelegram {
		return false
	}
	cooldownMs := time.Duration(cfg.CooldownMin) * time.Minute
	if prev.LastNotifiedAt > 0 && nowMs-prev.LastNotifiedAt < cooldownMs.Milliseconds() {
		return false
	}
	prevFlagged := isFlaggedEgressStatus(prev.OverallStatus)
	nextFlagged := isFlaggedEgressStatus(next.OverallStatus)
	if nextFlagged && (!prevFlagged || prev.LastNotifiedStatus != next.OverallStatus) {
		return true
	}
	if prevFlagged && next.OverallStatus == CleanEgressStatusClean {
		return true
	}
	return false
}

func (s *CleanEgressService) sendTelegramAlert(st CleanEgressState) {
	tgEnabled, _ := s.settingService.GetTgbotEnabled()
	tgToken, _ := s.settingService.GetTgBotToken()
	tgChats, _ := s.settingService.GetTgBotChatId()
	if !tgEnabled || strings.TrimSpace(tgToken) == "" || strings.TrimSpace(tgChats) == "" {
		return
	}

	msg := fmt.Sprintf(
		"PHOENIX Clean Egress Alert\nOverall: %s\nIPv4: %s | IPv6: %s",
		st.OverallStatus, st.IPv4Status, st.IPv6Status,
	)
	if st.Recommendation != "" {
		msg += "\n" + st.Recommendation
	}

	client := newTelegramNotificationHTTPClient()
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", strings.TrimSpace(tgToken))
	for _, rawChat := range strings.Split(tgChats, ",") {
		chatID := strings.TrimSpace(rawChat)
		if chatID == "" {
			continue
		}
		if _, err := strconv.ParseInt(chatID, 10, 64); err != nil {
			logger.Warningf("clean egress: ignoring invalid Telegram chat ID: %v", err)
			continue
		}
		body, err := json.Marshal(map[string]any{
			"chat_id": chatID,
			"text":    msg,
		})
		if err != nil {
			continue
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			logger.Warningf("clean egress: Telegram alert send error: %v", err)
			continue
		}
		_ = resp.Body.Close()
	}
}
