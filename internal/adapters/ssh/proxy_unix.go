//go:build unix

package ssh

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup starts the command in its own process group.
func ownProcessGroup(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// killProcessGroup kills the command and every child it started.
func killProcessGroup(c *exec.Cmd) {
	if c.Process == nil {
		return
	}
	_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	_ = c.Process.Kill()
}
