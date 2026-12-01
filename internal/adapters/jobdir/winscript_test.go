//go:build linux

package jobdir_test

import (
	"context"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh/pwshtest"
)

// PowerShell -EncodedCommand exits 1 when the last statement had an error,
// even one silenced with -ErrorAction SilentlyContinue: deleting a task that is
// not there failed every first launch on a real host. A script succeeds unless
// it throws or exits on its own.
func TestWinScriptExitCodes(t *testing.T) {
	p := pwshtest.New(t)
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"a silenced error last": {"Get-Item -LiteralPath '/nxgans-nope' -ErrorAction SilentlyContinue", 0},
		"an error":              {"Get-Item -LiteralPath '/nxgans-nope'", 1},
		"its own exit":          {"exit 3", 3},
		"plain success":         {"[Console]::Out.Write('ok')", 0},
	} {
		out, err := p.Run(context.Background(), jobdir.WinScript(tc.body))
		if err != nil || out.ExitCode != tc.want {
			t.Errorf("%s: exit %d (err %v, stderr %q), want %d", name, out.ExitCode, err, out.Stderr, tc.want)
		}
	}
}
