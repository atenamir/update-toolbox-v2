package workflow

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Terminate the entire local process group on cancellation, not only its
// leader. Remote processes started by Docker still need adapter-level checks.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
