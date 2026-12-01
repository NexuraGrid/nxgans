//go:build !windows

package local

import (
	"os/exec"
	"syscall"
)

// ownGroup starts c in a process group of its own and, when its context
// ends, kills the whole group: a compound command ("sleep 600; echo x")
// leaves no child running on the host or holding the output open. attach
// and release have nothing to do: the group exists from the start.
func ownGroup(c *exec.Cmd) (attach, release func()) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	return func() {}, func() {}
}
