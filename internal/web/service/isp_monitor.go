package service

import (
	"sort"
	"strings"
	"sync"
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
	mu         sync.RWMutex
	maxBuckets int
	buckets    map[string]*ispBucketStats
}

// NewISPMonitor creates a bounded, thread-safe per-ISP aggregate monitor.
// DefaultISPMonitor is the shared process-wide privacy-preserving ISP aggregate monitor.
var DefaultISPMonitor = NewISPMonitor(defaultMaxISPBuckets)

func NewISPMonitor(maxBuckets int) *ISPMonitor {
	if maxBuckets <= 0 {
		maxBuckets = defaultMaxISPBuckets
	}
	return &ISPMonitor{
		maxBuckets: maxBuckets,
		buckets:    make(map[string]*ispBucketStats),
	}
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

// Reset clears all aggregated ISP buckets.
func (m *ISPMonitor) Reset() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.buckets = make(map[string]*ispBucketStats)
	m.mu.Unlock()
}
