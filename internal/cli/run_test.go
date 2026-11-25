package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const runState = `files:
  - path: /var/www/app/.env
    owner: root
    mode: "0640"
commands:
  - name: rebuild
    run: docker compose -p web up -d --build
    manual: true
  - name: restart
    run: docker restart api
    manual: true
  - name: warm
    run: curl -fsS http://127.0.0.1/
    always: true
`

func runFiles(t *testing.T) (inv, state string) {
	inv, state = files(t)
	os.WriteFile(state, []byte(runState), 0o600)
	return inv, state
}

func TestRunRunsOnlyTheNamedManualCommand(t *testing.T) {
	inv, state := runFiles(t)
	fake := porttest.NewFake().On("sh -c 'docker compose -p web up -d --build'", ports.Output{})

	code, out, dialed := run(t, fake, "run", "rebuild", "-i", inv, "-s", state, "--host", "web1")

	if code != 0 || !strings.Contains(out, "~ command[rebuild]: run (manual)") || !strings.Contains(out, "web1: 1 change(s) applied") {
		t.Fatalf("code=%d out=%s", code, out)
	}
	if len(fake.Ran) != 1 || len(dialed) != 1 {
		t.Fatalf("ran %v on %v", fake.Ran, dialed)
	}
}

func TestRunAcceptsNamesAfterTheFlagsAndSeveralNames(t *testing.T) {
	inv, state := runFiles(t)
	fake := porttest.NewFake().On("sh -c 'docker compose -p web up -d --build'", ports.Output{}).On("sh -c 'docker restart api'", ports.Output{})

	code, out, _ := run(t, fake, "run", "-i", inv, "-s", state, "--host", "web1", "restart", "rebuild")

	// State order, not argument order.
	if code != 0 || strings.Index(out, "command[rebuild]") > strings.Index(out, "command[restart]") || !strings.Contains(out, "2 change(s) applied") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestPlanAndApplyNeverShowManualCommands(t *testing.T) {
	inv, state := runFiles(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:root:root:640\n"}).On(statParents, ports.Output{Stdout: safeParents})

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--host", "web1")

	if code != 0 || strings.Contains(out, "rebuild") || strings.Contains(out, "restart") || !strings.Contains(out, "~ command[warm]: run (always)") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestRunErrors(t *testing.T) {
	inv, state := runFiles(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"run", "-i", inv, "-s", state}, "error: nxgans run needs the name of a manual command"},
		{[]string{"run", "nope", "-i", inv, "-s", state}, `error: no command "nope" in the state`},
		{[]string{"run", "warm", "-i", inv, "-s", state}, `error: command "warm" is not manual (it runs with plan and apply; set manual: true to run it with nxgans run)`},
	} {
		code, out, dialed := run(t, porttest.NewFake(), c.args...)
		if code != 2 || !strings.Contains(out, c.want) || len(dialed) != 0 {
			t.Errorf("%v: code=%d dialed=%v out=%s", c.args, code, dialed, out)
		}
	}
}

func TestUsageListsRun(t *testing.T) {
	code, out, _ := run(t, porttest.NewFake())
	if code != 2 || !strings.Contains(out, "nxgans run <command>... -i <inventory.yaml> -s <state.yaml>") || !strings.Contains(out, "  run      ") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

var _ = filepath.Join
