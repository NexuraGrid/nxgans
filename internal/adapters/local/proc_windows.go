//go:build windows

package local

import (
	"os/exec"
	"sync/atomic"

	"golang.org/x/sys/windows"
)

// ownGroup puts c, once started, in a job object of its own and, when its
// context ends, terminates the whole job: a process the command started (the
// installer winget runs) stops with it, even when the command itself already
// ended. Without a job object only the command's own process is killed.
// The process runs for a moment before it joins (Go cannot start it
// suspended); PowerShell starts nothing that early.
func ownGroup(c *exec.Cmd) (attach, release func()) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return func() {}, func() {}
	}
	var joined atomic.Bool // Cancel may run while attach does
	c.Cancel = func() error {
		// An empty job terminates without error: kill the process when it
		// never joined.
		if !joined.Load() || windows.TerminateJobObject(job, 1) != nil {
			return c.Process.Kill()
		}
		return nil
	}
	attach = func() {
		h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid))
		if err != nil {
			return
		}
		defer windows.CloseHandle(h)
		joined.Store(windows.AssignProcessToJobObject(job, h) == nil)
	}
	// Closing the handle stops nothing: the job only ends processes on cancel.
	return attach, func() { windows.CloseHandle(job) }
}
