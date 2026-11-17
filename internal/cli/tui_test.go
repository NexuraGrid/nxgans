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
		s, err := cfg.Load(cfg.Inventory)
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
		if _, err := cfg.Load(cfg.Inventory); err != nil {
			return err
		}
		if err := os.WriteFile(inv, []byte("hosts:\n  - name: web3\n    address: 10.0.0.9\n"), 0o600); err != nil {
			return err
		}
		s, err := cfg.Load(cfg.Inventory)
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

func TestTUIReloadGivesTheSudoPasswordToBecomeHostsAddedByAnEdit(t *testing.T) {
	inv, state := files(t) // no host uses become yet
	prompts := []string{}
	defer cli.SetPasswordPrompt(func(p string) (string, error) { prompts = append(prompts, p); return "sudo-pw", nil })()
	var reloaded []string
	defer cli.SetTUI(func(_ context.Context, cfg tui.Config) error {
		if _, err := cfg.Load(cfg.Inventory); err != nil {
			return err
		}
		edit := "hosts:\n  - name: web1\n    address: 10.0.0.5\n  - name: db1\n    address: 10.0.0.7\n    become: true\n"
		if err := os.WriteFile(inv, []byte(edit), 0o600); err != nil {
			return err
		}
		s, err := cfg.Load(cfg.Inventory)
		if err != nil {
			return err
		}
		for _, h := range s.Hosts {
			reloaded = append(reloaded, h.Name+":"+h.BecomePassword)
		}
		return nil
	})()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state, "--ask-become-pass")

	if code != cli.ExitOK || len(prompts) != 1 || strings.Join(reloaded, ",") != "web1:,db1:sudo-pw" {
		t.Fatalf("code=%d prompts=%v reloaded=%v out=%s", code, prompts, reloaded, out)
	}
}

func TestTUIReloadUsesTheSudoPasswordFromTheEnvironment(t *testing.T) {
	inv, state := files(t)
	t.Setenv("NXGANS_BECOME_PASS", "env-pw")
	var reloaded []string
	defer cli.SetTUI(func(_ context.Context, cfg tui.Config) error {
		if _, err := cfg.Load(cfg.Inventory); err != nil { // the TUI's first load
			return err
		}
		if err := os.WriteFile(inv, []byte("hosts:\n  - name: db1\n    address: 10.0.0.7\n    become: true\n"), 0o600); err != nil {
			return err
		}
		s, err := cfg.Load(cfg.Inventory)
		if err != nil {
			return err
		}
		for _, h := range s.Hosts {
			reloaded = append(reloaded, h.Name+":"+h.BecomePassword)
		}
		return nil
	})()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitOK || strings.Join(reloaded, ",") != "db1:env-pw" {
		t.Fatalf("code=%d reloaded=%v out=%s", code, reloaded, out)
	}
}
