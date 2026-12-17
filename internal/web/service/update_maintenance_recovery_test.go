package service

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

const definitelyDeadUpdatePID = 999999999

func writeRecoverableUpdateMarker(t *testing.T, pid int) updateMaintenanceOwner {
	t.Helper()
	owner := updateMaintenanceOwner{pid: pid, started: time.Date(2026, time.December, 17, 14, 9, 0, 0, time.UTC)}
	data := []byte("pid=" + strconv.Itoa(owner.pid) + "\nstarted=" + owner.started.Format(time.RFC3339) + "\n")
	if err := os.WriteFile(updateMaintenanceMarkerPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestRecoveredUpdateMaintenanceArchivesOnlyAfterCleanReplacementPoll(t *testing.T) {
	setupConflictDB(t)
	owner := writeRecoverableUpdateMarker(t, definitelyDeadUpdatePID)

	status := readCounterIncidentStatus(database.GetDB())
	if !status.MaintenanceActive || !status.MaintenanceRecoveryPending || !status.PendingInProcess {
		t.Fatalf("clean stale update marker was not classified as recoverable: %+v", status)
	}
	settled, err := ArchiveRecoveredUpdateMaintenance()
	if err != nil {
		t.Fatal(err)
	}
	if !settled || UpdateMaintenanceActive() {
		t.Fatalf("clean stale update marker was not archived: settled=%v active=%v", settled, UpdateMaintenanceActive())
	}
	if _, err := os.Stat(recoveredUpdateMaintenancePath(owner)); err != nil {
		t.Fatalf("recovered marker was not retained for audit: %v", err)
	}
}

func TestRecoveredUpdateMaintenanceDoesNotRaiseReconciliationReview(t *testing.T) {
	setupConflictDB(t)
	writeRecoverableUpdateMarker(t, definitelyDeadUpdatePID)
	originalHealth := reconciliationXrayAPIHealth
	reconciliationXrayAPIHealth = func() XrayAPIHealth { return XrayAPIHealth{Port: 62789, Reachable: true} }
	t.Cleanup(func() { reconciliationXrayAPIHealth = originalHealth })

	report := ReadReconciliationReport(database.GetDB())
	if !report.CounterIncident.MaintenanceRecoveryPending {
		t.Fatalf("recognized stale marker was not exposed as bounded recovery: %+v", report.CounterIncident)
	}
	if ReconciliationNeeded(report) {
		t.Fatalf("bounded recovery incorrectly requested administrator review: %+v", report)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("bounded recovery emitted reconciliation warnings: %+v", report.Warnings)
	}
}

func TestRecoveredUpdateMaintenanceRetainsRealEvidence(t *testing.T) {
	cases := []struct {
		name string
		seed func(t *testing.T)
	}{
		{
			name: "database incident",
			seed: func(t *testing.T) {
				if err := database.GetDB().Create(&model.ResellerNodeCounterIncident{NodeId: 3, Email: "alice@example.test", Direction: "uplink"}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "inflight poll",
			seed: func(t *testing.T) {
				if err := database.GetDB().Create(&model.XrayTrafficInFlight{ID: "unsettled-update-poll"}).Error; err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "fallback file",
			seed: func(t *testing.T) {
				if err := os.MkdirAll(counterIncidentDir(), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(counterIncidentDir(), "incident.json"), []byte("evidence"), 0600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupConflictDB(t)
			writeRecoverableUpdateMarker(t, definitelyDeadUpdatePID)
			tc.seed(t)
			if status := readCounterIncidentStatus(database.GetDB()); status.MaintenanceRecoveryPending {
				t.Fatalf("real evidence was misclassified as a recoverable hand-off: %+v", status)
			}
			settled, err := ArchiveRecoveredUpdateMaintenance()
			if err != nil {
				t.Fatal(err)
			}
			if settled || !UpdateMaintenanceActive() {
				t.Fatalf("real evidence released update barrier: settled=%v active=%v", settled, UpdateMaintenanceActive())
			}
		})
	}
}

func TestRecoveredUpdateMaintenanceNeverSettlesLiveOrMalformedMarker(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "live updater",
			data: []byte("pid=" + strconv.Itoa(os.Getpid()) + "\nstarted=2026-12-17T14:09:00Z\n"),
		},
		{
			name: "malformed marker",
			data: []byte("transactional update\n"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupConflictDB(t)
			if err := os.WriteFile(updateMaintenanceMarkerPath(), tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			if status := readCounterIncidentStatus(database.GetDB()); status.MaintenanceRecoveryPending {
				t.Fatalf("unsafe marker was classified as recoverable: %+v", status)
			}
			settled, err := ArchiveRecoveredUpdateMaintenance()
			if err != nil {
				t.Fatal(err)
			}
			if settled || !UpdateMaintenanceActive() {
				t.Fatalf("unsafe marker was released: settled=%v active=%v", settled, UpdateMaintenanceActive())
			}
		})
	}
}
