package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
)

func TestTelegramNotificationClientUsesDirectBoundedTransport(t *testing.T) {
	client := newTelegramNotificationHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("Telegram notification client must not honor ambient proxy settings")
	}
	if transport.MaxResponseHeaderBytes != 64<<10 {
		t.Fatalf("MaxResponseHeaderBytes = %d, want %d", transport.MaxResponseHeaderBytes, 64<<10)
	}
	if client.CheckRedirect == nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("Telegram notification client must refuse redirects")
	}
}

func TestExtractWatchdogCandidatesAndPromote(t *testing.T) {
	tpl := `{
  "outbounds": [
    {"tag": "windscribe-wg-1", "protocol": "wireguard"},
    {"tag": "windscribe-wg-2", "protocol": "wireguard"},
    {"tag": "direct", "protocol": "freedom"},
    {"tag": "blocked", "protocol": "blackhole"}
  ],
  "routing": {
    "rules": [
      {"type": "field", "inboundTag": ["inbound-443"], "outboundTag": "windscribe-wg-1"}
    ]
  }
}`

	cands, active := extractWatchdogCandidates(tpl, "")
	if len(cands) != 2 || cands[0] != "windscribe-wg-1" || cands[1] != "windscribe-wg-2" {
		t.Fatalf("unexpected candidates: %v", cands)
	}
	if active != "windscribe-wg-1" {
		t.Fatalf("expected active=windscribe-wg-1, got %q", active)
	}

	updated, changed, err := promoteOutboundInTemplate(tpl, "windscribe-wg-1", "windscribe-wg-2")
	if err != nil || !changed {
		t.Fatalf("promoteOutboundInTemplate failed: changed=%v err=%v", changed, err)
	}

	candsAfter, activeAfter := extractWatchdogCandidates(updated, "windscribe-wg-1,windscribe-wg-2")
	if len(candsAfter) != 2 || activeAfter != "windscribe-wg-2" {
		t.Fatalf("expected activeAfter=windscribe-wg-2, got %q (cands=%v)", activeAfter, candsAfter)
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(updated), &parsed); err != nil {
		t.Fatalf("unmarshal updated: %v", err)
	}
	routing := parsed["routing"].(map[string]any)
	rules := routing["rules"].([]any)
	rule0 := rules[0].(map[string]any)
	if rule0["outboundTag"] != "windscribe-wg-2" {
		t.Fatalf("expected routing rule outboundTag updated to windscribe-wg-2, got %v", rule0["outboundTag"])
	}
}

func TestCheckAndFailoverRejectsConcurrentOverlap(t *testing.T) {
	if !watchdogInFlight.CompareAndSwap(false, true) {
		t.Fatalf("expected watchdogInFlight to start false")
	}
	defer watchdogInFlight.Store(false)

	var svc OutboundWatchdogService
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := svc.CheckAndFailover(true)
			if st != nil {
				errs <- errors.New("expected nil status on in-flight rejection")
				return
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if !errors.Is(err, ErrWatchdogCheckInProgress) {
			t.Fatalf("expected ErrWatchdogCheckInProgress, got %v", err)
		}
	}
}
