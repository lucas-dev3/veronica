//go:build !windows

package claudecode

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// ConfineProcess makes cmd the leader of its own process group and makes a
// context cancellation kill the whole group, so a wrapper's descendants do
// not outlive a timeout.
func ConfineProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone // the group is already gone
		}
		return err
	}
}
