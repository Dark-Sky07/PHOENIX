package job

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/tuic"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/xray"
	"github.com/google/uuid"
)

func TestTuicShutdownWithForeignMarkerPreservesManualEvidence(t *testing.T) {
	setupIntegrationDB(t)
	mgr := tuic.GetManager()
	mgr.StopAll()
	mgr.CollectAllTraffic()
	t.Cleanup(func() { mgr.StopAll(); mgr.CollectAllTraffic() })
	mgr.RequeueClientTraffic([]tuic.ClientTrafficDelta{{Email: "shutdown-pending@example.test", TrafficID: 42, Up: 17}})
	id := uuid.NewString()
	if err := service.BeginXrayPoll(id); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().StopAndFlushTraffic(); err == nil {
		t.Fatal("shutdown accepted a foreign in-flight marker")
	}
	if err := service.VerifyXrayPollMarker(id); err != nil {
		t.Fatalf("foreign marker was lost: %v", err)
	}
	_, deltas := mgr.CollectAllTraffic()
	if len(deltas) != 0 {
		t.Fatalf("journaled traffic remains in memory: %+v", deltas)
	}
	entries, err := os.ReadDir(tuicJournalDir())
	if err != nil || len(entries) != 1 {
		t.Fatalf("manual journal missing: %+v %v", entries, err)
	}
	if filepath.Ext(entries[0].Name()) != ".manual" {
		t.Fatalf("manual evidence could be replayed by an older binary: %s", entries[0].Name())
	}
	data, err := readXrayJournal(tuicJournalDir(), entries[0].Name())
	if err != nil {
		t.Fatal(err)
	}
	var batch tuicTrafficBatch
	if err := json.Unmarshal(data, &batch); err != nil || !batch.ManualReview || len(batch.Deltas) != 1 || batch.Deltas[0].Up != 17 {
		t.Fatalf("incorrect manual evidence: %+v %v", batch, err)
	}
	if err := service.FinishXrayPoll(id); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err == nil {
		t.Fatal("manual evidence was automatically replayed")
	}
	if _, err := os.Stat(filepath.Join(tuicJournalDir(), entries[0].Name())); err != nil {
		t.Fatalf("manual evidence was removed: %v", err)
	}
}

func TestTuicShutdownEvidenceWriteFailureRequeues(t *testing.T) {
	setupIntegrationDB(t)
	mgr := tuic.GetManager()
	mgr.StopAll()
	mgr.CollectAllTraffic()
	t.Cleanup(func() { mgr.StopAll(); mgr.CollectAllTraffic() })
	mgr.RequeueClientTraffic([]tuic.ClientTrafficDelta{{Email: "write-failure@example.test", TrafficID: 42, Up: 23}})
	if err := os.WriteFile(tuicJournalDir(), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().StopAndFlushTraffic(); err == nil || !strings.Contains(err.Error(), "preserve TUIC shutdown evidence") {
		t.Fatalf("shutdown did not report evidence write failure: %v", err)
	}
	_, deltas := mgr.CollectAllTraffic()
	if len(deltas) != 1 || deltas[0].Up != 23 {
		t.Fatalf("failed journal write did not requeue traffic: %+v", deltas)
	}
}

func TestTuicReconcileDrainRunsBehindMarkerAndRetainsFailedBatch(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "reconcile-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_reconcile_tuic BEFORE UPDATE ON client_traffics BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	state := &tuicPollState{}
	t.Cleanup(func() {
		if state.unlock != nil {
			state.unlock()
		}
	})
	calls := 0
	collectAfterReconcile := func() []tuic.ClientTrafficDelta {
		calls++
		var count int64
		if err := db.Model(&model.XrayTrafficInFlight{}).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("runtime mutation ran without marker: %d %v", count, err)
		}
		// Represent bytes drained from a daemon removed during reconcile.
		return []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 91}}
	}
	if _, _, _, err := collectAndCommitTuic(state, collectAfterReconcile, &service.InboundService{}); err == nil || state.batch == nil || state.unlock != nil {
		t.Fatalf("reconcile drain not retained after failure: %v", err)
	}
	if err := service.VerifyXrayPollMarker(state.batch.ID); err != nil {
		t.Fatalf("reconcile marker missing: %v", err)
	}
	if err := db.Exec("DROP TRIGGER reject_reconcile_tuic").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := collectAndCommitTuic(state, collectAfterReconcile, &service.InboundService{}); err != nil || calls != 1 {
		t.Fatalf("reconcile repeated instead of retrying its sample: calls=%d err=%v", calls, err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 91 {
		t.Fatalf("reconcile drain misaccounted: %+v %v", row, err)
	}
}

func TestTuicPeriodicPollRetainsExactBatchAndFenceOnWriteFailure(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "periodic-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_periodic_tuic BEFORE UPDATE ON client_traffics BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	state := &tuicPollState{}
	t.Cleanup(func() {
		if state.unlock != nil {
			state.unlock()
		}
	})
	calls := 0
	poll := func() []tuic.ClientTrafficDelta {
		calls++
		return []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 120, Down: 45}}
	}
	inbound := &service.InboundService{}
	if _, _, _, err := collectAndCommitTuic(state, poll, inbound); err == nil || state.batch == nil || state.unlock != nil {
		t.Fatalf("failed poll did not retain batch and release lock: %v", err)
	}
	id := state.batch.ID
	if err := service.VerifyXrayPollMarker(id); err != nil {
		t.Fatalf("shared fence missing: %v", err)
	}
	path := filepath.Join(tuicJournalDir(), id+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("journal missing: %v", err)
	}
	data, err := readXrayJournal(tuicJournalDir(), id+".json")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := decodeTuicTrafficBatch(data)
	if err != nil || stored.PollVersion != tuicPollJournalVersion {
		t.Fatalf("new periodic journal did not persist recovery version: %+v %v", stored, err)
	}
	var receipts int64
	if err := db.Model(&model.TuicTrafficReceipt{}).Where("id = ?", id).Count(&receipts).Error; err != nil || receipts != 0 {
		t.Fatalf("failed transaction committed receipt: %d %v", receipts, err)
	}
	if err := db.Exec("DROP TRIGGER reject_periodic_tuic").Error; err != nil {
		t.Fatal(err)
	}
	got, _, _, err := collectAndCommitTuic(state, poll, inbound)
	if err != nil || calls != 1 || len(got) != 1 || got[0].Up != 120 || state.batch != nil || state.unlock != nil {
		t.Fatalf("retry lost batch or polled twice: calls=%d got=%+v err=%v", calls, got, err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 120 || row.Down != 45 {
		t.Fatalf("usage incorrect: %+v %v", row, err)
	}
	if err := service.VerifyXrayPollMarker(id); err == nil {
		t.Fatal("completed poll marker remains")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("completed journal remains: %v", err)
	}
}

func TestTuicRetryRequiresExclusiveMarkerAfterReacquiringLock(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "foreign-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_foreign_tuic BEFORE UPDATE ON client_traffics BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	state := &tuicPollState{}
	calls := 0
	poll := func() []tuic.ClientTrafficDelta {
		calls++
		return []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 9}}
	}
	if _, _, _, err := collectAndCommitTuic(state, poll, &service.InboundService{}); err == nil || state.unlock != nil {
		t.Fatalf("expected fenced failure: %v", err)
	}
	id := state.batch.ID
	if unlock, err := service.LockResellerAllocationForXrayRecovery(); err != nil {
		t.Fatalf("ordinary failure blocked independent recovery: %v", err)
	} else {
		unlock()
	}
	if unlock, err := service.LockResellerAllocation(); err == nil {
		unlock()
		t.Fatal("ordinary failure allowed allocation despite marker")
	}
	foreign := uuid.NewString()
	if err := service.BeginXrayPoll(foreign); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DROP TRIGGER reject_foreign_tuic").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := collectAndCommitTuic(state, poll, &service.InboundService{}); err == nil || calls != 1 || state.unlock != nil {
		t.Fatalf("foreign marker allowed retry or repoll: calls=%d err=%v", calls, err)
	}
	if err := service.VerifyXrayPollMarker(id); err != nil {
		t.Fatal(err)
	}
	if err := service.FinishXrayPoll(foreign); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := collectAndCommitTuic(state, poll, &service.InboundService{}); err != nil || calls != 1 {
		t.Fatalf("retry after recovery failed: calls=%d err=%v", calls, err)
	}
}

func TestTuicPeriodicMarkerDeleteFailureRestoresFenceOnRetry(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	if err := db.Exec("CREATE TRIGGER reject_tuic_marker_delete BEFORE DELETE ON xray_traffic_in_flights BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	state := &tuicPollState{}
	t.Cleanup(func() {
		if state.unlock != nil {
			state.unlock()
		}
	})
	calls := 0
	poll := func() []tuic.ClientTrafficDelta { calls++; return nil }
	if _, _, _, err := collectAndCommitTuic(state, poll, &service.InboundService{}); err == nil || !state.deleteUncertain || state.unlock == nil {
		t.Fatalf("failed marker deletion did not retain lock: %+v %v", state, err)
	}
	id := state.batch.ID
	// Simulate a deletion that committed despite returning an error; restore is
	// performed while continuously holding the original allocation lock.
	if err := db.Exec("DROP TRIGGER reject_tuic_marker_delete").Error; err != nil {
		t.Fatal(err)
	}
	if err := service.FinishXrayPoll(id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := collectAndCommitTuic(state, poll, &service.InboundService{}); err != nil || calls != 1 || state.batch != nil {
		t.Fatalf("marker restoration retry failed: calls=%d err=%v", calls, err)
	}
	if err := service.VerifyXrayPollMarker(id); err == nil {
		t.Fatal("completed marker remains")
	}
}

func TestTuicCommittedPeriodicJournalRecoversAfterCrash(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "committed-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, Deltas: []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 33}}}
	if err := service.BeginXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	path, err := storeTuicBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&service.InboundService{}).AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err != nil {
		t.Fatalf("committed journal recovery: %v", err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 33 {
		t.Fatalf("committed sample charged twice: %+v %v", row, err)
	}
	if err := service.VerifyXrayPollMarker(batch.ID); err == nil {
		t.Fatal("committed marker not cleared")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("committed journal not cleared: %v", err)
	}
}

func TestTuicUncommittedPeriodicJournalCommitsAfterCrash(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "uncommitted-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, PollVersion: tuicPollJournalVersion, Deltas: []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 61, Down: 8}}}
	if err := service.BeginXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	path, err := storeTuicBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	// Model a process death after the journal was synced but before the atomic
	// receipt transaction began. The marker pins this exact retained batch.
	if err := NewTuicJob().replayTuicJournal(); err != nil {
		t.Fatalf("uncommitted journal recovery: %v", err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 61 || row.Down != 8 {
		t.Fatalf("uncommitted sample was not committed exactly once: %+v %v", row, err)
	}
	if err := (&service.InboundService{}).AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
		t.Fatalf("exact retry was not idempotent: %v", err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 61 || row.Down != 8 {
		t.Fatalf("recovery batch charged twice: %+v %v", row, err)
	}
	if err := service.VerifyXrayPollMarker(batch.ID); err == nil {
		t.Fatal("recovered uncommitted marker remains")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("recovered uncommitted journal remains: %v", err)
	}
}

func TestTuicCommittedPeriodicJournalRecoversAfterMarkerCleanup(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "marker-cleaned-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, Deltas: []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 47, Down: 9}}}
	if err := service.BeginXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	path, err := storeTuicBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&service.InboundService{}).AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
		t.Fatal(err)
	}
	// Model a crash after successful accounting and marker cleanup, but before
	// the durable journal was removed (or after a restored filesystem snapshot
	// reintroduced it). This is the production sequence that must not block all
	// traffic-sensitive workers indefinitely.
	if err := service.FinishXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err != nil {
		t.Fatalf("committed marker-cleaned journal recovery: %v", err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 47 || row.Down != 9 {
		t.Fatalf("committed sample charged twice: %+v %v", row, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("recovered journal not cleared: %v", err)
	}
	if unlock, err := service.LockResellerAllocation(); err != nil {
		t.Fatalf("recovered journal still blocked allocations: %v", err)
	} else {
		unlock()
	}
}

func TestTuicCurrentPeriodicRecoveryMissingMarkerWithoutReceiptRetainsEvidence(t *testing.T) {
	setupIntegrationDB(t)
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, PollVersion: tuicPollJournalVersion, Deltas: []tuic.ClientTrafficDelta{{Email: "missing-receipt@example.test", TrafficID: 1, Up: 47}}}
	path, err := storeTuicBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err == nil {
		t.Fatal("current-format missing marker without a matching receipt was accepted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("ambiguous journal evidence was removed: %v", err)
	}
}

func TestTuicHistoricalPeriodicRecoveryCommitsMissingReceiptAfterMarkerCleanup(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "historical-missing-receipt@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	// PollVersion is deliberately absent: this is the exact journal shape from
	// the marker-only historical writer deployed before the current protocol.
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, Deltas: []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 47, Down: 9}}}
	path, err := storeTuicBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err != nil {
		t.Fatalf("historical receipt-absent recovery: %v", err)
	}
	if err := db.First(&row, row.Id).Error; err != nil || row.Up != 47 || row.Down != 9 {
		t.Fatalf("historical sample was not committed exactly once: %+v %v", row, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("historical journal was not cleared: %v", err)
	}
	if committed, err := service.InspectTuicTrafficBatchReceipt(batch.ID, batch.Deltas); err != nil || !committed {
		t.Fatalf("historical recovery has no exact receipt: committed=%v err=%v", committed, err)
	}
	if unlock, err := service.LockResellerAllocation(); err != nil {
		t.Fatalf("historical recovery still blocked allocations: %v", err)
	} else {
		unlock()
	}
}

func TestTuicPeriodicRecoveryRetainsLockOnUncertainMarkerDeletion(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true}
	if err := service.BeginXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storeTuicBatch(batch); err != nil {
		t.Fatal(err)
	}
	if err := (&service.InboundService{}).AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_recovery_tuic_marker BEFORE DELETE ON xray_traffic_in_flights BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sharedTuicPoll.unlock != nil {
			sharedTuicPoll.unlock()
		}
		sharedTuicPoll = tuicPollState{}
	})
	if err := NewTuicJob().replayTuicJournal(); err == nil || sharedTuicPoll.unlock == nil || !sharedTuicPoll.deleteUncertain {
		t.Fatalf("recovery released uncertain lock: %+v %v", sharedTuicPoll, err)
	}
	if err := db.Exec("DROP TRIGGER reject_recovery_tuic_marker").Error; err != nil {
		t.Fatal(err)
	}
	if err := service.FinishXrayPoll(batch.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := collectAndCommitTuic(&sharedTuicPoll, nil, &service.InboundService{}); err != nil || sharedTuicPoll.unlock != nil {
		t.Fatalf("recovery retry failed: %v", err)
	}
}

func TestTuicPeriodicRecoveryRequiresExclusiveMarkerAndMatchingReceipt(t *testing.T) {
	for _, mode := range []string{"foreign-marker", "mismatched-receipt", "legacy-receipt", "unsupported-version"} {
		t.Run(mode, func(t *testing.T) {
			setupIntegrationDB(t)
			db := database.GetDB()
			row := xray.ClientTraffic{Email: "recovery-tuic@example.test", Enable: true}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			batch := tuicTrafficBatch{ID: uuid.NewString(), PollMarker: true, Deltas: []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 25}}}
			if mode == "unsupported-version" {
				batch.PollVersion = tuicPollJournalVersion + 1
			}
			if err := service.BeginXrayPoll(batch.ID); err != nil {
				t.Fatal(err)
			}
			if mode == "foreign-marker" {
				if err := service.BeginXrayPoll(uuid.NewString()); err != nil {
					t.Fatal(err)
				}
			}
			path, err := storeTuicBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "legacy-receipt" {
				if err := db.Create(&model.TuicTrafficReceipt{ID: batch.ID}).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				committed := append([]tuic.ClientTrafficDelta(nil), batch.Deltas...)
				if mode == "mismatched-receipt" {
					committed[0].Up = 26
				}
				if err := (&service.InboundService{}).AddTuicTrafficBatch(batch.ID, committed); err != nil {
					t.Fatal(err)
				}
			}
			if err := NewTuicJob().replayTuicJournal(); err == nil {
				t.Fatal("unsafe periodic recovery accepted")
			}
			if sharedTuicPoll.unlock != nil || sharedTuicPoll.batch != nil {
				t.Fatalf("invalid recovery kept process lock: %+v", sharedTuicPoll)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("journal evidence removed: %v", err)
			}
			if err := service.VerifyXrayPollMarker(batch.ID); err != nil {
				t.Fatalf("marker removed: %v", err)
			}
		})
	}
}

func TestTuicPeriodicJournalRejectsUnknownFields(t *testing.T) {
	setupIntegrationDB(t)
	id := uuid.NewString()
	if err := os.MkdirAll(tuicJournalDir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(tuicJournalDir(), id+".json")
	data := []byte(`{"id":"` + id + `","deltas":[],"pollMarker":true,"foreign":true}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := NewTuicJob().replayTuicJournal(); err == nil {
		t.Fatal("foreign periodic journal fields were accepted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("foreign journal evidence was removed: %v", err)
	}
}

func TestTuicPeriodicJournalAfterCrashRequiresReview(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	row := xray.ClientTraffic{Email: "crash-tuic@example.test", Enable: true}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_crash_tuic BEFORE UPDATE ON client_traffics BEGIN SELECT RAISE(ABORT, 'injected'); END").Error; err != nil {
		t.Fatal(err)
	}
	state := &tuicPollState{}
	if _, _, _, err := collectAndCommitTuic(state, func() []tuic.ClientTrafficDelta {
		return []tuic.ClientTrafficDelta{{Email: row.Email, TrafficID: row.Id, Up: 12}}
	}, &service.InboundService{}); err == nil {
		t.Fatal("expected injected failure")
	}
	id := state.batch.ID
	path := filepath.Join(tuicJournalDir(), id+".json")
	// Simulate process death after the failed write released its lock; the
	// marker and journal must survive independently of this in-memory state.
	if state.unlock != nil {
		t.Fatal("ordinary failure retained allocation lock")
	}
	if err := NewTuicJob().replayTuicJournal(); err == nil {
		t.Fatal("periodic journal automatically replayed without recovery coordination")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("periodic evidence lost: %v", err)
	}
	if err := service.VerifyXrayPollMarker(id); err != nil {
		t.Fatalf("periodic marker lost: %v", err)
	}
	if unlock, err := service.LockResellerAllocation(); err == nil {
		unlock()
		t.Fatal("orphan periodic marker allowed allocation")
	}
}
