package service

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"gorm.io/gorm"
)

// activeXrayPollWindow is deliberately much longer than the scheduler's
// five-second cadence. A marker in this window can belong to a slow but still
// live poll, journal fsync, or database transaction; presenting it as a
// completed accounting incident creates needless operator alarms. Markers are
// never discarded merely because they age past this window — they become
// persistent evidence for review instead.
const activeXrayPollWindow = time.Minute

// CounterIncidentStatus is a panel-wide operational summary, not proof that
// traffic is complete. It contains no client identities or counter values.
type CounterIncidentStatus struct {
	Available     bool  `json:"available"`
	DatabaseCount int64 `json:"databaseCount"`
	// ActivePollCount is the subset of DatabaseCount that consists of recent
	// in-flight Xray polls. It lets clients distinguish normal short-lived work
	// from an orphaned poll marker without treating either as proof of complete
	// traffic accounting.
	ActivePollCount int64 `json:"activePollCount"`
	// Journal counts expose local fail-closed evidence separately from database
	// markers. In particular, a completed TUIC receipt can leave a journal to
	// replay after a crash even when DatabaseCount is zero.
	XrayJournalCount   int64 `json:"xrayJournalCount"`
	TuicJournalCount   int64 `json:"tuicJournalCount"`
	NativeJournalCount int64 `json:"nativeJournalCount"`
	FallbackPresent    bool  `json:"fallbackPresent"`
	// MaintenanceActive identifies the updater's fail-closed barrier. It is
	// kept separate from other in-process evidence so the reconciliation view
	// can expose and archive a stale post-update marker explicitly.
	MaintenanceActive bool `json:"maintenanceActive"`
	// MaintenanceRecoveryPending is a recognized updater hand-off whose owner
	// exited after the replacement came up cleanly. The next successful Xray
	// accounting poll settles it; it is not an administrator-review incident.
	// Enforcement remains paused until that poll archives the marker.
	MaintenanceRecoveryPending bool  `json:"maintenanceRecoveryPending"`
	PendingInProcess           bool  `json:"pendingInProcess"`
	DaemonIdentityCount        int64 `json:"daemonIdentityCount"`
}

func counterIncidentPendingWithoutMaintenance() bool {
	return xrayCounterIncidentPending.Load() || xrayCoreExitPending.Load() || xrayAPIOutagePending.Load() || hasPendingXrayExitObservation() || hasPendingNodeCounterIncidents() || hasPendingGlobalCounterIncident()
}

func readCounterIncidentStatus(db *gorm.DB) CounterIncidentStatus {
	status := CounterIncidentStatus{MaintenanceActive: UpdateMaintenanceActive()}
	status.PendingInProcess = status.MaintenanceActive || counterIncidentPendingWithoutMaintenance()
	entries, err := os.ReadDir(counterIncidentDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return status
	}
	status.FallbackPresent = len(entries) > 0
	xrayJournalCount, err := trafficJournalEntryCount(XrayTrafficJournalDir(), "Xray")
	if err != nil {
		return status
	}
	status.XrayJournalCount = int64(xrayJournalCount)
	tuicJournalCount, err := trafficJournalEntryCount(TuicTrafficJournalDir(), "TUIC")
	if err != nil {
		return status
	}
	status.TuicJournalCount = int64(tuicJournalCount)
	nativeJournalCount, err := trafficJournalEntryCount(NativeTrafficJournalDir(), "native sidecar")
	if err != nil {
		return status
	}
	status.NativeJournalCount = int64(nativeJournalCount)
	status.FallbackPresent = status.FallbackPresent || status.XrayJournalCount > 0 || status.TuicJournalCount > 0 || status.NativeJournalCount > 0
	if err := ObserveL2TPAccountingIncident(); err != nil {
		status.FallbackPresent = true
	}
	if err := localPPPAccountingIncident(); err != nil {
		status.FallbackPresent = true
	}
	if db == nil {
		return status
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := db.WithContext(ctx).Model(&model.ResellerNodeCounterIncident{}).Count(&status.DatabaseCount).Error; err != nil {
		return status
	}
	// Fetch marker timestamps in the same bounded read rather than counting
	// them in two independent queries. A new poll beginning between those
	// queries must not make the short-lived subset larger than the total shown
	// to the dashboard.
	var polls []model.XrayTrafficInFlight
	if err := db.WithContext(ctx).Select("id", "created_at").Find(&polls).Error; err != nil {
		return status
	}
	status.DatabaseCount += int64(len(polls))
	activeAfter := time.Now().Add(-activeXrayPollWindow).UnixMilli()
	for _, poll := range polls {
		if poll.CreatedAt >= activeAfter {
			status.ActivePollCount++
		}
	}
	status.DaemonIdentityCount, err = countDaemonIdentityProblems(db.WithContext(ctx))
	if err != nil {
		return status
	}
	status.Available = true
	status.MaintenanceRecoveryPending = maintenanceRecoveryPossible(status)
	return status
}
