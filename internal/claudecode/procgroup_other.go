//go:build windows

package claudecode

import "os/exec"

// ConfineProcess is a no-op here: the default cancellation kills the child.
func ConfineProcess(cmd *exec.Cmd) {}
