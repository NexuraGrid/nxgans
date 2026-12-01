// Package local runs the commands of the engine on the machine nxgans runs
// on. A detached job uses it on the target, so the modules run unchanged: a
// command gets the same shell and environment it gets over SSH.
package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// maxCmdLine is the longest command line CreateProcess accepts on Windows.
const maxCmdLine = 32767

// waitDelay bounds how long a cancelled command may keep its output open.
const waitDelay = 5 * time.Second

// Transport runs each command in a new process: POSIX sh on Linux,
// PowerShell on Windows.
type Transport struct {
	windows bool
}

var _ ports.Transport = Transport{}

// New returns the transport for the operating system nxgans runs on.
func New() Transport { return Transport{windows: runtime.GOOS == "windows"} }

func (t Transport) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return t.RunInput(ctx, cmd, nil)
}

func (t Transport) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	name, args := t.argv(cmd)
	if t.windows {
		if n := len(name) + 1 + len(strings.Join(args, " ")); n > maxCmdLine {
			return ports.Output{}, fmt.Errorf("run command: the PowerShell script is too long for a command line (%d characters encoded, limit %d); send large content through stdin", n, maxCmdLine)
		}
	}
	c := exec.CommandContext(ctx, name, args...)
	attach, release := ownGroup(c)
	defer release()
	c.WaitDelay = waitDelay
	if !t.windows {
		// The same locale the SSH transport sets, so modules parse the same output.
		c.Env = append(os.Environ(), "LC_ALL=C")
	}
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	err := c.Start()
	if err == nil {
		attach()
		err = c.Wait()
	}
	if ctx.Err() != nil {
		return ports.Output{}, ctx.Err()
	}
	out := ports.Output{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitCode()
	default:
		return out, fmt.Errorf("run command: %w", err)
	}
	return out, nil
}

// argv is the program and arguments that run cmd.
func (t Transport) argv(cmd string) (string, []string) {
	if t.windows {
		return "powershell", pwsh.Args(cmd)
	}
	return "sh", []string{"-c", cmd}
}

func (Transport) Close() error { return nil }
