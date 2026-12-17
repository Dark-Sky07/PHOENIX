package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Dark-Sky07/phoenix/internal/config"
)

// XrayTrafficJournalDir is local to this panel's configured database folder.
// Other hosts' independent journal directories are not inspected here.
func XrayTrafficJournalDir() string {
	return filepath.Join(config.GetDBFolderPath(), "xray-traffic-journal")
}

// TuicTrafficJournalDir contains locally retained shutdown deltas; independent
// hosts' directories remain invisible to this local check.
func TuicTrafficJournalDir() string {
	return filepath.Join(config.GetDBFolderPath(), "tuic-traffic-journal")
}

// NativeTrafficJournalDir stores durable sing-box sidecar deltas separately
// from Xray batches because the runtime has an independent counter baseline.
func NativeTrafficJournalDir() string {
	return filepath.Join(config.GetDBFolderPath(), "native-traffic-journal")
}

// trafficJournalEntryCount includes unknown files and interrupted temporary
// writes. Those entries are durable evidence too and must never be silently
// ignored by either the guard or the operator status view.
func trafficJournalEntryCount(dir, label string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("cannot inspect %s traffic journal: %w", label, err)
	}
	return len(entries), nil
}

func trafficJournalPresent(dir, label string) (bool, error) {
	count, err := trafficJournalEntryCount(dir, label)
	return count != 0, err
}

func xrayJournalPresent() (bool, error) {
	return trafficJournalPresent(XrayTrafficJournalDir(), "Xray")
}

func tuicJournalPresent() (bool, error) {
	return trafficJournalPresent(TuicTrafficJournalDir(), "TUIC")
}

func pendingXrayJournalError() error {
	present, err := xrayJournalPresent()
	if err != nil {
		return err
	}
	if present {
		return errors.New("Xray traffic journal requires recovery or manual reconciliation")
	}
	present, err = tuicJournalPresent()
	if err != nil {
		return err
	}
	if present {
		return errors.New("TUIC traffic journal requires recovery or manual reconciliation")
	}
	present, err = trafficJournalPresent(NativeTrafficJournalDir(), "native sidecar")
	if err != nil {
		return err
	}
	if present {
		return errors.New("native sidecar traffic journal requires recovery or manual reconciliation")
	}
	return nil
}
