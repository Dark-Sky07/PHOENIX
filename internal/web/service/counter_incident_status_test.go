package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestCounterIncidentStatusReportsDaemonIdentityProblems(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	inbound := model.Inbound{Tag: "daemon-identities", Protocol: model.TUIC, Enable: true,
		Settings: `{"clients":[{"email":"ok@example.test","enable":true},{"email":"missing@example.test","enable":true},{"email":"same@example.test","enable":true},{"email":"","enable":true},{"email":"disabled-missing@example.test","enable":false}]}`}
	if err := db.Create(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []xray.ClientTraffic{{Email: "ok@example.test", Enable: true}, {Email: "same@example.test", Enable: true}, {Email: "SAME@example.test", Enable: false}} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := readCounterIncidentStatus(db)
	if !got.Available || got.DaemonIdentityCount != 3 {
		t.Fatalf("missing, ambiguous, or blank identities not reported: %+v", got)
	}
	if err := db.Model(&inbound).Update("settings", "not-json").Error; err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("malformed configuration reported clear: %+v", got)
	}
}

func TestCounterIncidentStatusDoesNotTreatUnavailableAsClear(t *testing.T) {
	_, client := seedResellerRenewal(t)
	db := database.GetDB()
	got := readCounterIncidentStatus(db)
	if !got.Available || got.DatabaseCount != 0 || got.FallbackPresent || got.PendingInProcess {
		t.Fatalf("empty status: %+v", got)
	}
	incident := model.ResellerNodeCounterIncident{NodeId: 77, Email: client.Email, PreviousUp: 100, ObservedUp: 2}
	if err := db.Create(&incident).Error; err != nil {
		t.Fatal(err)
	}
	if err := storeCounterIncidentFallback(incident); err != nil {
		t.Fatal(err)
	}
	got = readCounterIncidentStatus(db)
	if !got.Available || got.DatabaseCount != 1 || !got.FallbackPresent {
		t.Fatalf("incident status: %+v", got)
	}
	if err := os.RemoveAll(counterIncidentDir()); err != nil {
		t.Fatal(err)
	}
	got = readCounterIncidentStatus(nil)
	if got.Available {
		t.Fatal("missing database was reported as clear")
	}
	xrayCoreExitPending.Store(true)
	t.Cleanup(func() { xrayCoreExitPending.Store(false) })
	got = readCounterIncidentStatus(db)
	if !got.PendingInProcess {
		t.Fatal("pending in-memory observation was hidden")
	}
}

func TestCounterIncidentStatusStorageErrorsAreUnavailable(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	// A file in place of the fallback directory makes inspection fail even when
	// the database is healthy. Do not report a clear summary in this case.
	if err := os.WriteFile(counterIncidentDir(), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("failed fallback inspection reported available: %+v", got)
	}
	if err := os.Remove(counterIncidentDir()); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&model.ResellerNodeCounterIncident{}); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("failed database query reported available: %+v", got)
	}
}

func TestCounterIncidentStatusClassifiesRecentAndPersistentXrayPollMarkers(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	if err := db.Create(&model.XrayTrafficInFlight{ID: "recent-poll", CreatedAt: time.Now().UnixMilli()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.XrayTrafficInFlight{ID: "persistent-poll", CreatedAt: time.Now().Add(-activeXrayPollWindow - time.Second).UnixMilli()}).Error; err != nil {
		t.Fatal(err)
	}
	got := readCounterIncidentStatus(db)
	if !got.Available || got.DatabaseCount != 2 || got.ActivePollCount != 1 {
		t.Fatalf("poll markers were not classified: %+v", got)
	}
	if err := db.Migrator().DropTable(&model.XrayTrafficInFlight{}); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("poll-marker query failure reported available: %+v", got)
	}
}

func TestCounterIncidentStatusShowsOrCannotInspectTuicJournal(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	if err := os.MkdirAll(TuicTrafficJournalDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(TuicTrafficJournalDir(), ".pending-incomplete"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); !got.Available || !got.FallbackPresent || got.TuicJournalCount != 1 || got.XrayJournalCount != 0 || got.NativeJournalCount != 0 {
		t.Fatalf("incomplete TUIC journal hidden or not identified: %+v", got)
	}
	if err := os.RemoveAll(TuicTrafficJournalDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(TuicTrafficJournalDir(), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("failed TUIC journal inspection reported available: %+v", got)
	}
}

func TestCounterIncidentStatusShowsNativeJournal(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	if err := os.MkdirAll(NativeTrafficJournalDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(NativeTrafficJournalDir(), ".pending-incomplete"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); !got.Available || !got.FallbackPresent || got.NativeJournalCount != 1 || got.XrayJournalCount != 0 || got.TuicJournalCount != 0 {
		t.Fatalf("native journal hidden or not identified: %+v", got)
	}
}

func TestCounterIncidentStatusShowsOrCannotInspectXrayJournal(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	if err := os.MkdirAll(XrayTrafficJournalDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(XrayTrafficJournalDir(), ".pending-incomplete"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); !got.Available || !got.FallbackPresent || got.XrayJournalCount != 1 || got.TuicJournalCount != 0 || got.NativeJournalCount != 0 {
		t.Fatalf("incomplete local journal hidden or not identified: %+v", got)
	}
	if err := os.RemoveAll(XrayTrafficJournalDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(XrayTrafficJournalDir(), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readCounterIncidentStatus(db); got.Available {
		t.Fatalf("failed journal inspection reported available: %+v", got)
	}
}
