package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
)

// updateMaintenanceMarker is written by update.sh before it stops x-ui and is
// removed only after the replacement service has passed stable Xray API
// verification. It lives beside the database rather than beneath the panel
// installation so an atomic directory replacement cannot hide it from either
// generation of the process.
const updateMaintenanceMarker = "panel-update-in-progress"

// recoveredUpdateMaintenanceDir retains a marker that was safely settled by
// the first successful post-replacement traffic poll. Markers are evidence of
// an update boundary, so recovery archives rather than silently deletes them.
const recoveredUpdateMaintenanceDir = "recovered-update-maintenance"

type updateMaintenanceOwner struct {
	pid     int
	started time.Time
}

func updateMaintenanceMarkerPath() string {
	return filepath.Join(config.GetDBFolderPath(), updateMaintenanceMarker)
}

func recoveredUpdateMaintenancePath(owner updateMaintenanceOwner) string {
	stamp := owner.started.UTC().Format("20060102T150405.000000000Z")
	return filepath.Join(config.GetDBFolderPath(), recoveredUpdateMaintenanceDir, fmt.Sprintf("%s-pid-%d", stamp, owner.pid))
}

// readUpdateMaintenanceOwner accepts only the marker shape written by the
// transactional updater. An arbitrary, incomplete, or hand-written marker is
// deliberately not eligible for automatic recovery and remains fail-closed.
func readUpdateMaintenanceOwner() (updateMaintenanceOwner, bool) {
	path := updateMaintenanceMarkerPath()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return updateMaintenanceOwner{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 || len(data) > 1024 {
		return updateMaintenanceOwner{}, false
	}

	var owner updateMaintenanceOwner
	var havePID, haveStarted bool
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || value == "" {
			return updateMaintenanceOwner{}, false
		}
		switch key {
		case "pid":
			if havePID {
				return updateMaintenanceOwner{}, false
			}
			pid, err := strconv.Atoi(value)
			if err != nil || pid <= 1 {
				return updateMaintenanceOwner{}, false
			}
			owner.pid = pid
			havePID = true
		case "started":
			if haveStarted {
				return updateMaintenanceOwner{}, false
			}
			started, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return updateMaintenanceOwner{}, false
			}
			owner.started = started
			haveStarted = true
		default:
			// A future updater may add fields; they are not a reason to mistake
			// an otherwise valid durable hand-off for malformed evidence.
		}
	}
	return owner, havePID && haveStarted
}

// updateMaintenanceOwnerExited returns true only when Linux procfs can prove
// the updater PID is gone. If procfs is unavailable, permission is denied, or
// the PID still exists (including an unlikely PID reuse), recovery remains
// blocked. Updates are Linux-only, so other platforms never auto-settle this
// marker.
func updateMaintenanceOwnerExited(pid int) bool {
	if runtime.GOOS != "linux" || pid <= 1 {
		return false
	}
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return errors.Is(err, os.ErrNotExist)
}

// maintenanceRecoveryPossible classifies the narrow, safe hand-off state: the
// normal updater has died after starting a replacement, there is no durable or
// in-process accounting evidence, and a usable database summary is clean. The
// caller must still obtain a successful Xray traffic poll before archiving the
// marker; this predicate alone never releases accounting enforcement.
func maintenanceRecoveryPossible(status CounterIncidentStatus) bool {
	if !status.MaintenanceActive || !status.Available || status.DatabaseCount != 0 || status.FallbackPresent || status.DaemonIdentityCount != 0 || counterIncidentPendingWithoutMaintenance() {
		return false
	}
	owner, ok := readUpdateMaintenanceOwner()
	return ok && updateMaintenanceOwnerExited(owner.pid)
}

// UpdateMaintenanceRecoveryPending reports a stale-but-recognized update
// marker that may be settled by exactly one successful Xray accounting poll.
// It does not clear the marker and does not relax quota enforcement.
func UpdateMaintenanceRecoveryPending() bool {
	db := database.GetDB()
	if db == nil {
		return false
	}
	return maintenanceRecoveryPossible(readCounterIncidentStatus(db))
}

// ArchiveRecoveredUpdateMaintenance archives a stale recognized update marker
// after the caller has persisted a successful replacement-core traffic poll.
// It rechecks every safety predicate under the shared recovery lock, so a
// concurrent incident or poll marker leaves the barrier in place. The marker
// is moved beside the database for auditability rather than deleted.
func ArchiveRecoveredUpdateMaintenance() (bool, error) {
	unlock, err := LockResellerAllocationForXrayRecovery()
	if err != nil {
		return false, fmt.Errorf("lock recovered update maintenance: %w", err)
	}
	defer unlock()

	db := database.GetDB()
	if db == nil || !maintenanceRecoveryPossible(readCounterIncidentStatus(db)) {
		return false, nil
	}
	owner, ok := readUpdateMaintenanceOwner()
	if !ok || !updateMaintenanceOwnerExited(owner.pid) {
		return false, nil
	}

	archivePath := recoveredUpdateMaintenancePath(owner)
	if err := os.MkdirAll(filepath.Dir(archivePath), 0700); err != nil {
		return false, fmt.Errorf("create recovered update archive: %w", err)
	}
	if _, err := os.Lstat(archivePath); err == nil {
		return false, fmt.Errorf("recovered update archive already exists: %s", archivePath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("inspect recovered update archive: %w", err)
	}
	if err := os.Rename(updateMaintenanceMarkerPath(), archivePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("archive recovered update maintenance marker: %w", err)
	}
	if err := syncCounterIncidentDir(filepath.Dir(updateMaintenanceMarkerPath())); err != nil {
		return false, fmt.Errorf("sync recovered update marker directory: %w", err)
	}
	if err := syncCounterIncidentDir(filepath.Dir(archivePath)); err != nil {
		return false, fmt.Errorf("sync recovered update archive: %w", err)
	}
	return true, nil
}

// UpdateMaintenanceActive reports whether a transactional panel replacement is
// in progress or was interrupted. Treat an unreadable, non-regular, or stale
// marker as active: stopping traffic enforcement is safer than interpreting an
// unknown accounting interval as zero. A narrowly recognized stale hand-off
// can only be archived after a subsequent successful accounting poll.
func UpdateMaintenanceActive() bool {
	_, err := os.Lstat(updateMaintenanceMarkerPath())
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	// A marker of any filesystem type is an active barrier. In particular, a
	// malformed file or a symlink must not turn an interrupted update into a
	// green light for accounting enforcement.
	return true
}
