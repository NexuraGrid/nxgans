package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const runningJob = "20261127T120000Z-cccccc"

// busyOn makes the job check refuse host.
func busyOn(t *testing.T, host string) {
	t.Cleanup(cli.SetJobGuard(func(_ context.Context, h nxyaml.Host, _ ports.Transport) error {
		if h.Name == host {
			return errors.New(h.Name + ": job " + runningJob + " is running (nxgans jobs status)")
		}
		return nil
	}))
}

func applyFake() *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents}).
		On("chown -h 'root' -- '/var/www/app/.env'", ports.Output{}).
		On("chmod 0640 -- '/var/www/app/.env'", ports.Output{})
}

// A plain apply leaves a host whose detached job runs to that job.
func TestApplyRefusesAHostWhoseJobRuns(t *testing.T) {
	inv, state := files(t)
	busyOn(t, "web1")
	fake := applyFake()
	code, out, _ := run(t, fake, "apply", "-i", inv, "-s", state)
	if code != 1 || !strings.Contains(out, "== web1 (10.0.0.5)\n  ! web1: job "+runningJob+" is running (nxgans jobs status)\n== web2") ||
		!strings.Contains(out, "web2: 2 change(s) applied") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	// web1 was not touched: only web2 inspected and applied (4 commands).
	if len(fake.Ran) != 4 {
		t.Fatalf("ran %v", fake.Ran)
	}
}

func TestApplyInParallelListsTheRefusedHostInTheSummary(t *testing.T) {
	inv, state := files(t)
	busyOn(t, "web1")
	// One fake per host: the hosts run at the same time.
	fakes := map[string]*porttest.FakeTransport{"web1": applyFake(), "web2": applyFake()}
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) { return fakes[h.Name], nil }
	var b strings.Builder
	code := cli.Run(context.Background(), []string{"apply", "-i", inv, "-s", state, "--parallel", "2"}, &b, &b, dial)
	out := b.String()
	if code != 1 || !strings.Contains(out, "== summary\nweb1: job "+runningJob+" is running (nxgans jobs status)\nweb2: 2 change(s) applied") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestRunRefusesAHostWhoseJobRuns(t *testing.T) {
	inv, state := files(t)
	os.WriteFile(state, []byte("commands:\n  - name: rebuild\n    run: make\n    manual: true\n"), 0o600)
	busyOn(t, "web1")
	fake := porttest.NewFake()
	code, out, _ := run(t, fake, "run", "rebuild", "-i", inv, "-s", state, "--host", "web1")
	if code != 1 || !strings.Contains(out, "  ! web1: job "+runningJob+" is running (nxgans jobs status)") || len(fake.Ran) != 0 {
		t.Fatalf("code=%d ran=%v\n%s", code, fake.Ran, out)
	}
}

// plan only reads, so it never asks.
func TestPlanDoesNotCheckForRunningJobs(t *testing.T) {
	inv, state := files(t)
	t.Cleanup(cli.SetJobGuard(func(context.Context, nxyaml.Host, ports.Transport) error {
		t.Fatal("plan checked for a running job")
		return nil
	}))
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:root:root:640\n"}).On(statParents, ports.Output{Stdout: safeParents})
	if code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state); code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

// The real check, on this machine as a rootless host: a lock just taken by
// a job is held, so apply refuses; without it apply goes on.
func TestTheJobCheckReadsTheHostsLock(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as root: the check looks at the root jobs root")
	}
	if _, err := os.Stat("/run/user"); err != nil {
		t.Skip("no /run/user")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	h := nxyaml.Host{Name: "web1", User: "deploy"}
	if err := cli.JobGuard(context.Background(), h, local.New()); err != nil {
		t.Fatalf("no lock: %v", err)
	}
	root := filepath.Join(home, ".local/state/nxgans/jobs")
	os.MkdirAll(root, 0o700)
	os.WriteFile(filepath.Join(root, "lock"), []byte(runningJob+"\n"), 0o600)
	err := cli.JobGuard(context.Background(), h, local.New())
	var busy *jobdir.BusyError
	if !errors.As(err, &busy) || err.Error() != "web1: job "+runningJob+" is running (nxgans jobs status)" {
		t.Fatalf("err = %v", err)
	}
}

// A host left to its running job fires its failure hooks with the refusal
// as the reason and its end time.
func TestApplyFiresTheHooksOfARefusedHost(t *testing.T) {
	inv, state := hookedFiles(t, "  - on: [failure]\n    ntfy: https://ntfy.sh/topic\n")
	busyOn(t, "web1")
	f := recordHooks(t)
	run(t, applyFake(), "apply", "-i", inv, "-s", state, "--host", "web1")
	if len(f.events) != 1 || f.events[0].State != "failed" || !strings.Contains(f.events[0].Reason, "is running") || f.events[0].Finished.IsZero() {
		t.Fatalf("events %+v", f.events)
	}
}
