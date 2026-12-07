package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestResellerMetadataLockBypassesOnlyInFlightPollMarker(t *testing.T) {
	setupBulkDB(t)
	if err := database.GetDB().Create(&model.XrayTrafficInFlight{ID: "moved-panel-poll"}).Error; err != nil {
		t.Fatal(err)
	}

	unlock, err := LockResellerMetadataMutation()
	if err != nil {
		t.Fatalf("metadata mutation should not be blocked by an in-flight poll marker: %v", err)
	}
	unlock()

	if err := os.MkdirAll(XrayTrafficJournalDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(XrayTrafficJournalDir(), ".pending"), []byte("traffic evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	if unlock, err := LockResellerMetadataMutation(); err == nil {
		unlock()
		t.Fatal("metadata mutation bypassed the local traffic journal fence")
	}
}
