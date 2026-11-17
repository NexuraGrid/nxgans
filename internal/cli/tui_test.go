package cli_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/app"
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

func TestTUIGetsEveryHostWithPasswordsAndConnectsToNone(t *testing.T) {
	inv, state := files(t)
	t.Setenv("NXGANS_SSH_PASS", "pw")
	var got []string
	defer cli.SetTUI(func(_ context.Context, s *app.Session, _ cli.Dialer) error {
		for _, h := range s.Hosts {
			got = append(got, h.Name+":"+h.SSHPassword)
		}
		return nil
	})()

	code, out, dialed := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitOK || strings.Join(got, ",") != "web1:pw,web2:pw" || len(dialed) != 0 {
		t.Fatalf("code=%d hosts=%v dialed=%v out=%s", code, got, dialed, out)
	}
}

func TestTUIErrorExitsWithFailure(t *testing.T) {
	inv, state := files(t)
	defer cli.SetTUI(func(context.Context, *app.Session, cli.Dialer) error { return errors.New("no terminal") })()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitFailed || !strings.Contains(out, "error: no terminal") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestTUIFailedApplyExitsWithFailure(t *testing.T) {
	inv, state := files(t)
	defer cli.SetTUI(func(context.Context, *app.Session, cli.Dialer) error { return tui.ErrApplyFailed })()

	code, out, _ := run(t, porttest.NewFake(), "tui", "-i", inv, "-s", state)

	if code != cli.ExitFailed || !strings.Contains(out, "error: an apply failed or was interrupted") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}
