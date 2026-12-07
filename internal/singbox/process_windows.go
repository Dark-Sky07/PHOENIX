//go:build windows

package singbox

import (
	"errors"
	"os"
	"os/exec"
)

// Native listeners are rejected on Windows before a Manager is constructed.
// Keep the package buildable for the Windows panel release without importing
// Unix-only process-group and signal APIs.
func configureManagedProcess(_ *exec.Cmd) {}

func terminateManagedProcess(process *os.Process) error {
	return process.Kill()
}

func killManagedProcess(process *os.Process) error {
	return process.Kill()
}

func expectedManagedStopError(err error) bool {
	if err == nil {
		return true
	}
	var exited *exec.ExitError
	return errors.As(err, &exited) && exited.ProcessState != nil && exited.ProcessState.Exited()
}
