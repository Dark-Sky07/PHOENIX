//go:build linux

package singbox

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureManagedProcess gives the sidecar its own process group. Reconcile
// can then stop the core and any descendants it created without signalling the
// panel process group.
func configureManagedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateManagedProcess(process *os.Process) error {
	return syscall.Kill(-process.Pid, syscall.SIGTERM)
}

func killManagedProcess(process *os.Process) error {
	return syscall.Kill(-process.Pid, syscall.SIGKILL)
}

func expectedManagedStopError(err error) bool {
	if err == nil {
		return true
	}
	var exited *exec.ExitError
	if !errors.As(err, &exited) {
		return false
	}
	status, ok := exited.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && (status.Signal() == syscall.SIGTERM || status.Signal() == syscall.SIGKILL)
}
