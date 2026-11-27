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

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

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
	c := exec.CommandContext(ctx, name, args...)
	if !t.windows {
		// The same locale the SSH transport sets, so modules parse the same output.
		c.Env = append(os.Environ(), "LC_ALL=C")
	}
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	err := c.Run()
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
