// Package pwshtest lets tests run and parse the PowerShell scripts nxgans
// sends to Windows hosts with a local pwsh (PowerShell 7), where one is
// installed. Windows-only parts (Scheduled Tasks, DPAPI, ACLs) still need a
// Windows host; these tests cover the syntax and the plain file logic.
package pwshtest

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Binary returns the local pwsh, or skips t when there is none.
func Binary(t testing.TB) string {
	t.Helper()
	p, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	return p
}

// Transport runs each command with the local pwsh, as the SSH transport
// runs it on a Windows host.
type Transport struct {
	Bin string
	// Scripts records every script run, in order.
	Scripts []string
}

var _ ports.Transport = (*Transport)(nil)

// New returns a Transport, or skips t when pwsh is not installed.
func New(t testing.TB) *Transport { return &Transport{Bin: Binary(t)} }

func (p *Transport) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return p.RunInput(ctx, cmd, nil)
}

func (p *Transport) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	p.Scripts = append(p.Scripts, cmd)
	c := exec.CommandContext(ctx, p.Bin, pwsh.Args(cmd)...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	err := c.Run()
	out := ports.Output{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.ExitCode = exit.ExitCode()
		err = nil
	}
	return out, err
}

func (*Transport) Close() error { return nil }

// Parse fails t when script is not valid PowerShell.
func Parse(t testing.TB, script string) {
	t.Helper()
	bin := Binary(t)
	check := `$errs = $null
[void][System.Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(), [ref]$null, [ref]$errs)
foreach ($e in $errs) { [Console]::Out.WriteLine(('line {0}: {1}' -f $e.Extent.StartLineNumber, $e.Message)) }`
	c := exec.Command(bin, "-NoProfile", "-NonInteractive", "-Command", check)
	c.Stdin = strings.NewReader(script)
	out, err := c.CombinedOutput()
	if err != nil || len(bytes.TrimSpace(out)) > 0 {
		t.Fatalf("invalid PowerShell (%v):\n%s\n--- script ---\n%s", err, out, script)
	}
}

// Recorder records the scripts it is given without running them and
// answers each with Answer (exit code 0 when Answer is nil).
type Recorder struct {
	Scripts []string
	Stdins  [][]byte
	Answer  func(cmd string) ports.Output
}

var _ ports.Transport = (*Recorder)(nil)

func (r *Recorder) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return r.RunInput(ctx, cmd, nil)
}

func (r *Recorder) RunInput(_ context.Context, cmd string, stdin []byte) (ports.Output, error) {
	r.Scripts = append(r.Scripts, cmd)
	r.Stdins = append(r.Stdins, stdin)
	if r.Answer == nil {
		return ports.Output{}, nil
	}
	return r.Answer(cmd), nil
}

func (*Recorder) Close() error { return nil }

// StdinScripts returns the recorded scripts that were sent content over stdin.
func (r *Recorder) StdinScripts() []string {
	var s []string
	for i, cmd := range r.Scripts {
		if r.Stdins[i] != nil {
			s = append(s, cmd)
		}
	}
	return s
}
