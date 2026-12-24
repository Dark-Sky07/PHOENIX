package database

import (
	"strings"
	"testing"
)

func TestBuildSQLiteDSN(t *testing.T) {
	dsn := buildSQLiteDSN("/etc/x-ui/x-ui.db")
	for _, want := range []string{"_journal_mode=WAL", "_busy_timeout=10000", "_synchronous=NORMAL", "_txlock=immediate"} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("expected DSN %q to contain %q", dsn, want)
		}
	}

	withExisting := buildSQLiteDSN("/tmp/test.db?_busy_timeout=5000&cache=shared")
	if strings.Count(withExisting, "?") != 1 {
		t.Fatalf("expected exactly one '?' in DSN %q", withExisting)
	}
	if !strings.Contains(withExisting, "_busy_timeout=5000") {
		t.Fatalf("expected caller _busy_timeout override to be preserved in %q", withExisting)
	}
	if !strings.Contains(withExisting, "_journal_mode=WAL") {
		t.Fatalf("expected missing _journal_mode=WAL to be added in %q", withExisting)
	}
}
