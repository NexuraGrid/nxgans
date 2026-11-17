package cli_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
	"github.com/NexuraGrid/nxgans/internal/tui"
)

func TestTUIRequiresInventoryAndState(t *testing.T) {
	code, out, _ := run(t, porttest.NewFake(), "tui")
	if code != cli.ExitUsage || !strings.Contains(out, "error: -i and -s are required") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestTUIReportsInvalidFilesBeforeStarting(t *testing.T) {
	_, state := files(t)
	started := false
	defer cli.SetTUI(func(context.Context, tui.Config) error { started = true; return nil })()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", "/nonexistent/inventory.yaml", "-s", state)

	if code != cli.ExitUsage || started || !strings.HasPrefix(out, "error: ") {
		t.Fatalf("code=%d started=%v out=%s", code, started, out)
	}
}

func TestTUIGetsEveryHostWithPasswordsAndConnectsToNone(t *testing.T) {
	inv, state := files(t)
	t.Setenv("NXGANS_SSH_PASS", "pw")
	var got []string
	var gotInventory string
	defer cli.SetTUI(func(_ context.Context, cfg tui.Config) error {
		gotInventory = cfg.Inventory
		s, err := cfg.Load()
		if err != nil {
			return err
		}
		for _, h := range s.Hosts {
			got = append(got, h.Name+":"+h.SSHPassword)
		}
		return nil
	})()

	code, out, dialed := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitOK || strings.Join(got, ",") != "web1:pw,web2:pw" || gotInventory != inv || len(dialed) != 0 {
		t.Fatalf("code=%d hosts=%v inventory=%s dialed=%v out=%s", code, got, gotInventory, dialed, out)
	}
}

func TestTUIReloadKeepsPasswordsWithoutPromptingAgain(t *testing.T) {
	inv, state := files(t)
	prompts := 0
	defer cli.SetPasswordPrompt(func(string) (string, error) { prompts++; return "pw", nil })()
	var reloaded []string
	defer cli.SetTUI(func(_ context.Context, cfg tui.Config) error {
		if _, err := cfg.Load(); err != nil {
			return err
		}
		os.WriteFile(inv, []byte("hosts:\n  - name: web3\n    address: 10.0.0.9\n"), 0o600)
		s, err := cfg.Load()
		if err != nil {
			return err
		}
		for _, h := range s.Hosts {
			reloaded = append(reloaded, h.Name+":"+h.SSHPassword)
		}
		return nil
	})()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state, "--ask-ssh-pass")

	if code != cli.ExitOK || prompts != 1 || strings.Join(reloaded, ",") != "web3:pw" {
		t.Fatalf("code=%d prompts=%d reloaded=%v out=%s", code, prompts, reloaded, out)
	}
}

func TestTUIErrorExitsWithFailure(t *testing.T) {
	inv, state := files(t)
	defer cli.SetTUI(func(context.Context, tui.Config) error { return errors.New("no terminal") })()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitFailed || !strings.Contains(out, "error: no terminal") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestTUIFailedApplyExitsWithFailure(t *testing.T) {
	inv, state := files(t)
	defer cli.SetTUI(func(context.Context, tui.Config) error { return tui.ErrApplyFailed })()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitFailed || !strings.Contains(out, "error: an apply failed or was interrupted") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}
