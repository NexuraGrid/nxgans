package cli_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func noChangeFake() *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:root:juan:640\n"}).On(statParents, ports.Output{Stdout: safeParents})
}

func TestDetailedExitcodeIsTwoWhenChangesArePending(t *testing.T) {
	inv, state := files(t)

	code, out, _ := run(t, planFake(), "plan", "-i", inv, "-s", state, "--detailed-exitcode")

	if code != 2 || !strings.Contains(out, "web1: 2 change(s) pending\n") || !strings.Contains(out, "web2: 2 change(s) pending\n") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestDetailedExitcodeIsZeroWithoutChanges(t *testing.T) {
	inv, state := files(t)

	code, out, _ := run(t, noChangeFake(), "plan", "-i", inv, "-s", state, "--detailed-exitcode")

	if code != 0 || !strings.Contains(out, "web1: no changes\n") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestDetailedExitcodeIsOneWhenAHostFailsEvenWithChangesElsewhere(t *testing.T) {
	inv, state := files(t)
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if h.Name == "web2" {
			return nil, errors.New("refused")
		}
		return planFake(), nil
	}
	for _, extra := range [][]string{nil, {"--parallel", "2"}} {
		var out, errOut bytes.Buffer
		args := append([]string{"plan", "-i", inv, "-s", state, "--detailed-exitcode"}, extra...)

		code := cli.Run(context.Background(), args, &out, &errOut, dial)

		if code != 1 || !strings.Contains(out.String(), "web1: 2 change(s) pending\n") {
			t.Fatalf("%v: code=%d out=%s", extra, code, out.String())
		}
	}
}

func TestDetailedExitcodeWithParallelIsTwoWhenChangesArePending(t *testing.T) {
	inv, state := files(t)
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return planFake(), nil }
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", state, "--detailed-exitcode", "--parallel", "2"}, &out, &errOut, dial)

	if code != 2 {
		t.Fatalf("code=%d out=%s", code, out.String())
	}
}

func TestDetailedExitcodeTurnsUsageAndFileErrorsIntoOne(t *testing.T) {
	inv, state := files(t)
	missing := filepath.Join(t.TempDir(), "nope.yaml")
	for name, args := range map[string][]string{
		"missing -s":   {"plan", "-i", inv, "--detailed-exitcode"},
		"missing file": {"plan", "-i", inv, "-s", missing, "--detailed-exitcode"},
		"unknown host": {"plan", "-i", inv, "-s", state, "--host", "zzz", "--detailed-exitcode"},
		"bad flag":     {"plan", "-i", inv, "-s", state, "--detailed-exitcode", "--nope"},
		"bad parallel": {"plan", "-i", inv, "-s", state, "--detailed-exitcode", "--parallel", "0"},
		"flag with =":  {"plan", "-i", inv, "--detailed-exitcode=true"},
		"single dash":  {"plan", "-i", inv, "-detailed-exitcode"},
	} {
		code, out, dialed := run(t, planFake(), args...)
		if code != 1 || len(dialed) != 0 || !strings.Contains(out, "error") && !strings.Contains(out, "flag provided but not defined") {
			t.Fatalf("%s: code=%d dialed=%v out=%s", name, code, dialed, out)
		}
	}
}

func TestDetailedExitcodeIsOnlyForPlan(t *testing.T) {
	inv, state := files(t)
	for _, cmd := range [][]string{{"apply"}, {"run", "rebuild"}} {
		args := append(cmd, "-i", inv, "-s", state, "--detailed-exitcode")

		code, out, dialed := run(t, planFake(), args...)

		if code != 2 || len(dialed) != 0 || !strings.Contains(out, "error: --detailed-exitcode is only for plan\n") {
			t.Fatalf("%v: code=%d dialed=%v out=%s", cmd, code, dialed, out)
		}
	}
}

func TestWithoutDetailedExitcodeCodesStayAsBefore(t *testing.T) {
	inv, state := files(t)
	if code, out, _ := run(t, planFake(), "plan", "-i", inv, "-s", state); code != 0 {
		t.Fatalf("changes pending: code=%d out=%s", code, out)
	}
	if code, out, _ := run(t, planFake(), "plan", "-i", inv); code != 2 {
		t.Fatalf("usage error: code=%d out=%s", code, out)
	}
}

func TestUsageListsDetailedExitcode(t *testing.T) {
	_, out, _ := run(t, porttest.NewFake(), "plan", "-h")
	if !strings.Contains(out, "[--detailed-exitcode]") || !strings.Contains(out, "-detailed-exitcode") {
		t.Fatalf("usage = %s", out)
	}
}
