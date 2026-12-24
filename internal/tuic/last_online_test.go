package tuic

import (
	"testing"
	"time"
)

func TestLastOnlinePruneStaleEntries(t *testing.T) {
	s := &Server{}
	now := time.Now()
	s.lastOnline.Store("active@example.com", now.Add(-10*time.Second))
	s.lastOnline.Store("stale@example.com", now.Add(-48*time.Hour))
	s.lastOnline.Store("invalid@example.com", "not-a-time")

	active := s.GetActiveEmails(time.Minute)
	if len(active) != 1 || active[0] != "active@example.com" {
		t.Fatalf("expected only active@example.com, got %v", active)
	}
	if _, ok := s.lastOnline.Load("stale@example.com"); ok {
		t.Fatal("expected stale@example.com to be pruned by GetActiveEmails")
	}
	if _, ok := s.lastOnline.Load("invalid@example.com"); ok {
		t.Fatal("expected invalid@example.com to be pruned by GetActiveEmails")
	}
	if _, ok := s.lastOnline.Load("active@example.com"); !ok {
		t.Fatal("expected active@example.com to remain tracked")
	}

	s.lastOnline.Store("old@example.com", now.Add(-2*time.Minute))
	if removed := s.PruneLastOnline(time.Minute); removed != 1 {
		t.Fatalf("expected PruneLastOnline to remove 1 entry, got %d", removed)
	}
	if _, ok := s.lastOnline.Load("old@example.com"); ok {
		t.Fatal("expected old@example.com to be removed by PruneLastOnline")
	}
	if _, ok := s.lastOnline.Load("active@example.com"); !ok {
		t.Fatal("expected active@example.com to remain after PruneLastOnline")
	}
}
