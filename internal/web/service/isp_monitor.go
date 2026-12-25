package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxISPBuckets = 256
	maxISPLabelLength    = 64
)

type ispBucketStats struct {
	requests       int64
	errors         int64
	totalLatencyMs int64
	maxLatencyMs   int64
	lastSeenUnix   int64
}

// ISPSnapshot is a privacy-preserving aggregate view for one ISP/ASN bucket.
// It contains no individual user IPs, emails, or browsing destinations.
type ISPSnapshot struct {
	ISP          string  `json:"isp"`
	Requests     int64   `json:"requests"`
	Errors       int64   `json:"errors"`
	ErrorRatePct float64 `json:"errorRatePct"`
	AvgLatencyMs float64 `json:"avgLatencyMs"`
	MaxLatencyMs int64   `json:"maxLatencyMs"`
	LastSeenUnix int64   `json:"lastSeenUnix"`
}

// ISPAlertConfig defines optional thresholds for ISP health alerting.
type ISPAlertConfig struct {
	MinSamples      int64
	MaxErrorRatePct float64
	MaxAvgLatencyMs float64
}

// ISPHealthSettings holds user-configurable, backward-compatible ISP Health settings.
type ISPHealthSettings struct {
	Enabled          bool    `json:"enabled"`
	MinSamples       int64   `json:"minSamples"`
	MaxErrorRatePct  float64 `json:"maxErrorRatePct"`
	MaxAvgLatencyMs  float64 `json:"maxAvgLatencyMs"`
	AlertCooldownMin int     `json:"alertCooldownMin"`
	NotifyEnabled    bool    `json:"notifyEnabled"`
}

// DefaultISPHealthSettings returns safe, non-spamming defaults.
func DefaultISPHealthSettings() ISPHealthSettings {
	return ISPHealthSettings{
		Enabled:          true,
		MinSamples:       5,
		MaxErrorRatePct:  20,
		MaxAvgLatencyMs:  800,
		AlertCooldownMin: 30,
		NotifyEnabled:    false,
	}
}

// ISPAlert represents a threshold breach for a single aggregated ISP bucket.
type ISPAlert struct {
	ISP          string  `json:"isp"`
	Reason       string  `json:"reason"`
	Requests     int64   `json:"requests"`
	ErrorRatePct float64 `json:"errorRatePct"`
	AvgLatencyMs float64 `json:"avgLatencyMs"`
}

// ISPMonitor aggregates per-ISP/ASN health metrics without storing PII.
type ISPMonitor struct {
	mu          sync.RWMutex
	maxBuckets  int
	enabled     atomic.Bool
	buckets     map[string]*ispBucketStats
	lastAlerted map[string]time.Time
}

// DefaultISPMonitor is the shared process-wide privacy-preserving ISP aggregate monitor.
var DefaultISPMonitor = NewISPMonitor(defaultMaxISPBuckets)

func NewISPMonitor(maxBuckets int) *ISPMonitor {
	if maxBuckets <= 0 {
		maxBuckets = defaultMaxISPBuckets
	}
	m := &ISPMonitor{
		maxBuckets:  maxBuckets,
		buckets:     make(map[string]*ispBucketStats),
		lastAlerted: make(map[string]time.Time),
	}
	m.enabled.Store(true)
	return m
}

// SetEnabled enables or disables live request sampling without clearing existing buckets.
func (m *ISPMonitor) SetEnabled(enabled bool) {
	if m == nil {
		return
	}
	m.enabled.Store(enabled)
}

// IsEnabled reports whether live request sampling is currently enabled.
func (m *ISPMonitor) IsEnabled() bool {
	if m == nil {
		return false
	}
	return m.enabled.Load()
}

func normalizeISPLabel(raw string) string {
	label := strings.ToLower(strings.TrimSpace(raw))
	if label == "" {
		return "unknown"
	}
	if len(label) > maxISPLabelLength {
		label = label[:maxISPLabelLength]
	}
	return label
}

// ClassifyISPBucket derives a privacy-preserving bucket label from non-PII headers or route group.
func ClassifyISPBucket(ispHeader, cfCountry, reqPath string) string {
	if v := strings.TrimSpace(ispHeader); v != "" {
		return normalizeISPLabel(v)
	}
	if v := strings.TrimSpace(cfCountry); v != "" && len(v) <= 8 {
		return normalizeISPLabel("cf-" + v)
	}
	p := strings.ToLower(strings.TrimSpace(reqPath))
	switch {
	case strings.Contains(p, "/sub/"):
		return "sub-endpoint"
	case strings.Contains(p, "/panel/api/"):
		return "panel-api"
	case strings.Contains(p, "/assets/"):
		return "static-assets"
	default:
		return "web-ui"
	}
}

// RecordSample records one aggregate latency/error observation for an ISP bucket.
// Negative latencies are clamped to 0. If the monitor is at bucket capacity,
// unknown new labels roll into the "other" bucket to keep memory bounded.
func (m *ISPMonitor) RecordSample(isp string, latencyMs int64, isError bool) {
	if m == nil {
		return
	}
	label := normalizeISPLabel(isp)
	if latencyMs < 0 {
		latencyMs = 0
	}
	now := time.Now().Unix()

	m.mu.Lock()
	defer m.mu.Unlock()

	b, ok := m.buckets[label]
	if !ok {
		if len(m.buckets) >= m.maxBuckets {
			label = "other"
			b, ok = m.buckets[label]
		}
		if !ok {
			b = &ispBucketStats{}
			m.buckets[label] = b
		}
	}
	b.requests++
	if isError {
		b.errors++
	}
	b.totalLatencyMs += latencyMs
	if latencyMs > b.maxLatencyMs {
		b.maxLatencyMs = latencyMs
	}
	b.lastSeenUnix = now
}

// Snapshot returns sorted aggregate metrics across all tracked ISP buckets.
func (m *ISPMonitor) Snapshot() []ISPSnapshot {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	out := make([]ISPSnapshot, 0, len(m.buckets))
	for isp, b := range m.buckets {
		var errRate, avgLat float64
		if b.requests > 0 {
			errRate = (float64(b.errors) / float64(b.requests)) * 100
			avgLat = float64(b.totalLatencyMs) / float64(b.requests)
		}
		out = append(out, ISPSnapshot{
			ISP:          isp,
			Requests:     b.requests,
			Errors:       b.errors,
			ErrorRatePct: errRate,
			AvgLatencyMs: avgLat,
			MaxLatencyMs: b.maxLatencyMs,
			LastSeenUnix: b.lastSeenUnix,
		})
	}
	m.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		return out[i].ISP < out[j].ISP
	})
	return out
}

// EvaluateAlerts checks current ISP snapshots against configured thresholds.
func (m *ISPMonitor) EvaluateAlerts(cfg ISPAlertConfig) []ISPAlert {
	if m == nil {
		return nil
	}
	minSamples := cfg.MinSamples
	if minSamples <= 0 {
		minSamples = 1
	}
	var alerts []ISPAlert
	for _, snap := range m.Snapshot() {
		if snap.Requests < minSamples {
			continue
		}
		if cfg.MaxErrorRatePct > 0 && snap.ErrorRatePct >= cfg.MaxErrorRatePct {
			alerts = append(alerts, ISPAlert{
				ISP:          snap.ISP,
				Reason:       "error_rate_exceeded",
				Requests:     snap.Requests,
				ErrorRatePct: snap.ErrorRatePct,
				AvgLatencyMs: snap.AvgLatencyMs,
			})
		} else if cfg.MaxAvgLatencyMs > 0 && snap.AvgLatencyMs >= cfg.MaxAvgLatencyMs {
			alerts = append(alerts, ISPAlert{
				ISP:          snap.ISP,
				Reason:       "latency_exceeded",
				Requests:     snap.Requests,
				ErrorRatePct: snap.ErrorRatePct,
				AvgLatencyMs: snap.AvgLatencyMs,
			})
		}
	}
	return alerts
}

// FilterAlertsWithCooldown returns only alerts whose (isp, reason) cooldown has elapsed.
func (m *ISPMonitor) FilterAlertsWithCooldown(alerts []ISPAlert, cooldownMin int, now time.Time) []ISPAlert {
	if m == nil || len(alerts) == 0 {
		return nil
	}
	if cooldownMin < 0 {
		cooldownMin = 0
	}
	cooldown := time.Duration(cooldownMin) * time.Minute

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastAlerted == nil {
		m.lastAlerted = make(map[string]time.Time)
	}

	var due []ISPAlert
	for _, a := range alerts {
		key := a.ISP + "|" + a.Reason
		if prev, ok := m.lastAlerted[key]; ok && cooldown > 0 && now.Sub(prev) < cooldown {
			continue
		}
		m.lastAlerted[key] = now
		due = append(due, a)
	}
	return due
}

// FormatISPAlertMessage builds a concise English alert body for Telegram/Bale delivery.
func FormatISPAlertMessage(alerts []ISPAlert) string {
	if len(alerts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("PHOENIX ISP Health Alert\n")
	for _, a := range alerts {
		fmt.Fprintf(&b, "- %s (%s): req=%d err=%.1f%% avg=%.0fms\n",
			a.ISP, a.Reason, a.Requests, a.ErrorRatePct, a.AvgLatencyMs)
	}
	return strings.TrimSpace(b.String())
}

// DispatchISPAlerts sends cooldown-filtered breach alerts asynchronously to Telegram when configured.
func (m *ISPMonitor) DispatchISPAlerts(settings *SettingService, alerts []ISPAlert, cooldownMin int) {
	if m == nil || settings == nil || len(alerts) == 0 {
		return
	}
	due := m.FilterAlertsWithCooldown(alerts, cooldownMin, time.Now())
	if len(due) == 0 {
		return
	}
	text := FormatISPAlertMessage(due)
	if text == "" {
		return
	}
	go func() {
		enabled, err := settings.GetTgbotEnabled()
		if err != nil || !enabled {
			return
		}
		token, err := settings.GetTgBotToken()
		if err != nil || strings.TrimSpace(token) == "" {
			return
		}
		chatID, err := settings.GetTgBotChatId()
		if err != nil || strings.TrimSpace(chatID) == "" {
			return
		}
		apiBase := "https://api.telegram.org"
		if custom, err := settings.GetTgBotAPIServer(); err == nil && strings.TrimSpace(custom) != "" {
			if u, parseErr := url.Parse(strings.TrimSpace(custom)); parseErr == nil && (u.Scheme == "https" || u.Scheme == "http") {
				apiBase = strings.TrimRight(u.String(), "/")
			}
		}
		payload, err := json.Marshal(map[string]string{
			"chat_id": strings.TrimSpace(chatID),
			"text":    text,
		})
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		endpoint := fmt.Sprintf("%s/bot%s/sendMessage", apiBase, strings.TrimSpace(token))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			return
		}
		_ = resp.Body.Close()
	}()
}

// Reset clears all aggregated ISP buckets and alert cooldown markers.
func (m *ISPMonitor) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.buckets = make(map[string]*ispBucketStats)
	m.lastAlerted = make(map[string]time.Time)
	m.mu.Unlock()
}
