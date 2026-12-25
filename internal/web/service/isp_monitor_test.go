package service

import (
	"strings"
	"testing"
	"time"
)

func TestISPMonitorNormalizationAndClamp(t *testing.T) {
	m := NewISPMonitor(10)
	m.RecordSample("   ", -50, false)
	m.RecordSample("  AS1234-Test  ", 100, false)
	m.RecordSample("as1234-test", 200, true)

	longLabel := strings.Repeat("a", 80)
	m.RecordSample(longLabel, 40, false)

	snaps := m.Snapshot()
	if len(snaps) != 3 {
		t.Fatalf("expected 3 buckets, got %d", len(snaps))
	}

	var foundUnknown, foundAS, foundLong bool
	for _, s := range snaps {
		switch s.ISP {
		case "unknown":
			foundUnknown = true
			if s.AvgLatencyMs != 0 || s.MaxLatencyMs != 0 {
				t.Errorf("expected negative latency clamped to 0, got avg=%v max=%v", s.AvgLatencyMs, s.MaxLatencyMs)
			}
		case "as1234-test":
			foundAS = true
			if s.Requests != 2 || s.Errors != 1 {
				t.Errorf("unexpected counts for as1234-test: requests=%d errors=%d", s.Requests, s.Errors)
			}
			if s.ErrorRatePct != 50 {
				t.Errorf("expected error rate 50%%, got %v", s.ErrorRatePct)
			}
			if s.AvgLatencyMs != 150 || s.MaxLatencyMs != 200 {
				t.Errorf("unexpected latency stats: avg=%v max=%v", s.AvgLatencyMs, s.MaxLatencyMs)
			}
		case strings.Repeat("a", maxISPLabelLength):
			foundLong = true
			if s.Requests != 1 {
				t.Errorf("expected 1 request for truncated label, got %d", s.Requests)
			}
		}
	}
	if !foundUnknown || !foundAS || !foundLong {
		t.Fatalf("missing expected buckets: unknown=%v as=%v long=%v", foundUnknown, foundAS, foundLong)
	}
}

func TestISPMonitorMaxBucketsOverflow(t *testing.T) {
	m := NewISPMonitor(2)
	m.RecordSample("isp-a", 10, false)
	m.RecordSample("isp-b", 20, false)
	m.RecordSample("isp-c", 30, false)
	m.RecordSample("isp-d", 40, true)

	snaps := m.Snapshot()
	if len(snaps) != 3 {
		t.Fatalf("expected 3 buckets (isp-a, isp-b, other), got %d", len(snaps))
	}

	var foundOther bool
	for _, s := range snaps {
		if s.ISP == "other" {
			foundOther = true
			if s.Requests != 2 || s.Errors != 1 {
				t.Errorf("expected other bucket requests=2 errors=1, got requests=%d errors=%d", s.Requests, s.Errors)
			}
			if s.AvgLatencyMs != 35 || s.MaxLatencyMs != 40 {
				t.Errorf("unexpected other latency stats: avg=%v max=%v", s.AvgLatencyMs, s.MaxLatencyMs)
			}
		}
	}
	if !foundOther {
		t.Fatal("expected overflow samples to roll into other bucket")
	}
}

func TestISPMonitorEvaluateAlertsAndReset(t *testing.T) {
	m := NewISPMonitor(0)
	m.RecordSample("low-samples", 900, true)
	m.RecordSample("high-err", 50, true)
	m.RecordSample("high-err", 50, false)
	m.RecordSample("high-lat", 300, false)
	m.RecordSample("high-lat", 500, false)
	m.RecordSample("healthy", 20, false)
	m.RecordSample("healthy", 30, false)

	alerts := m.EvaluateAlerts(ISPAlertConfig{
		MinSamples:      2,
		MaxErrorRatePct: 40,
		MaxAvgLatencyMs: 250,
	})
	if len(alerts) != 2 {
		t.Fatalf("expected 2 alerts, got %d: %+v", len(alerts), alerts)
	}
	if alerts[0].ISP != "high-err" || alerts[0].Reason != "error_rate_exceeded" {
		t.Errorf("unexpected first alert: %+v", alerts[0])
	}
	if alerts[1].ISP != "high-lat" || alerts[1].Reason != "latency_exceeded" {
		t.Errorf("unexpected second alert: %+v", alerts[1])
	}

	m.Reset()
	if got := m.Snapshot(); len(got) != 0 {
		t.Fatalf("expected empty snapshot after Reset, got %d buckets", len(got))
	}
}

func TestISPMonitorClassifyAndEnabled(t *testing.T) {
	if got := ClassifyISPBucket("  Irancell ", "IR", "/panel/api/server/status"); got != "irancell" {
		t.Fatalf("expected irancell, got %q", got)
	}
	if got := ClassifyISPBucket("", "DE", "/sub/abc"); got != "cf-de" {
		t.Fatalf("expected cf-de, got %q", got)
	}
	if got := ClassifyISPBucket("", "", "/sub/abc"); got != "sub-endpoint" {
		t.Fatalf("expected sub-endpoint, got %q", got)
	}
	if got := ClassifyISPBucket("", "", "/panel/api/inbounds/list"); got != "panel-api" {
		t.Fatalf("expected panel-api, got %q", got)
	}
	m := NewISPMonitor(10)
	if !m.IsEnabled() {
		t.Fatal("expected new monitor enabled by default")
	}
	m.SetEnabled(false)
	if m.IsEnabled() {
		t.Fatal("expected monitor disabled after SetEnabled(false)")
	}
}

func TestISPMonitorCooldownAndFormat(t *testing.T) {
	m := NewISPMonitor(10)
	alerts := []ISPAlert{{
		ISP:          "panel-api",
		Reason:       "latency_exceeded",
		Requests:     10,
		ErrorRatePct: 0,
		AvgLatencyMs: 950,
	}}
	t0 := time.Now()
	if due := m.FilterAlertsWithCooldown(alerts, 30, t0); len(due) != 1 {
		t.Fatalf("expected first alert due, got %d", len(due))
	}
	if due := m.FilterAlertsWithCooldown(alerts, 30, t0.Add(10*time.Minute)); len(due) != 0 {
		t.Fatalf("expected alert suppressed during cooldown, got %d", len(due))
	}
	if due := m.FilterAlertsWithCooldown(alerts, 30, t0.Add(31*time.Minute)); len(due) != 1 {
		t.Fatalf("expected alert due after cooldown, got %d", len(due))
	}
	msg := FormatISPAlertMessage(alerts)
	if msg == "" {
		t.Fatal("expected non-empty formatted message")
	}
}
