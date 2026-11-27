//go:build windows

package local

import "os/exec"

// ownGroup keeps the default cancellation on Windows (the process is
// killed); WaitDelay stops waiting for output a child still holds open.
func ownGroup(*exec.Cmd) {}
