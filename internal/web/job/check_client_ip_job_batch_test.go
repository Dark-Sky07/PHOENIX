package job

import (
	"testing"
	"time"
)

func TestProcessObservedWithSnapshotUpdatesMultipleClientsAndDropsOrphans(t *testing.T) {
	setupIntegrationDB(t)

	const (
		firstEmail  = "batch-first"
		secondEmail = "batch-second"
		staleEmail  = "batch-stale"
	)
	seedInboundWithClient(t, "batch-first-inbound", firstEmail, 0)
	seedInboundWithClient(t, "batch-second-inbound", secondEmail, 2)
	seedClientIps(t, firstEmail, []IPWithTimestamp{{IP: "198.51.100.1", Timestamp: 1}})
	seedClientIps(t, secondEmail, []IPWithTimestamp{{IP: "198.51.100.2", Timestamp: 1}})
	seedClientIps(t, staleEmail, []IPWithTimestamp{{IP: "198.51.100.3", Timestamp: 1}})

	j := NewCheckClientIpJob()
	snapshot, err := j.loadIPLimitInboundSnapshot()
	if err != nil {
		t.Fatalf("loadIPLimitInboundSnapshot: %v", err)
	}
	if !snapshot.hasLimit {
		t.Fatal("snapshot should find the configured positive IP limit")
	}

	now := time.Now().Unix()
	j.processObservedWithSnapshot(map[string]map[string]int64{
		firstEmail:  {"203.0.113.10": now},
		secondEmail: {"203.0.113.20": now},
		staleEmail:  {"203.0.113.30": now},
	}, false, false, snapshot)

	for email, wantIP := range map[string]string{
		firstEmail:  "203.0.113.10",
		secondEmail: "203.0.113.20",
	} {
		got := readClientIps(t, email)
		if len(got) != 1 || got[0].IP != wantIP {
			t.Fatalf("%s history = %v, want only %s", email, got, wantIP)
		}
	}

	if _, err := j.getInboundClientIps(staleEmail); err == nil {
		t.Fatal("stale observed email should have its orphan tracking row removed")
	}
}

func TestIPLimitInboundSnapshotKeepsFirstInboundResolution(t *testing.T) {
	setupIntegrationDB(t)

	const email = "duplicate-email"
	seedInboundWithClient(t, "first-inbound", email, 1)
	seedInboundWithClient(t, "second-inbound", email, 5)

	snapshot, err := (&CheckClientIpJob{}).loadIPLimitInboundSnapshot()
	if err != nil {
		t.Fatalf("loadIPLimitInboundSnapshot: %v", err)
	}
	resolved, ok := snapshot.resolve(email)
	if !ok {
		t.Fatal("snapshot did not resolve known client email")
	}
	if resolved.inbound.Tag != "first-inbound" || resolved.limitIP != 1 || !resolved.clientFound {
		t.Fatalf("resolved client = %+v on inbound %+v, want first inbound limit 1", resolved, resolved.inbound)
	}
}
