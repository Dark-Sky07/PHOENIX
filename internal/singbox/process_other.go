//go:build !linux && !windows

package singbox

import (
	"errors"
	"os"
	"os/exec"
)

// Managed native listeners are Linux-only. These fallbacks make static tools
// and non-Linux development builds compile while retaining the safe no-op
// process-group contract used where native listeners cannot be enabled.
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
