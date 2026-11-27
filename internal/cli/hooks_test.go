package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// fired records the hooks fired and answers with errs.
type fired struct {
	mu     sync.Mutex
	events []hooks.Event
	hooks  [][]hooks.Hook
}

func recordHooks(t *testing.T, errs ...error) *fired {
	f := &fired{}
	t.Cleanup(cli.SetFireHooks(func(_ context.Context, hs []hooks.Hook, ev hooks.Event) []error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.events, f.hooks = append(f.events, ev), append(f.hooks, hs)
		return errs
	}))
	return f
}

// hookedFiles is files with a top-level hook in the inventory.
func hookedFiles(t *testing.T, hook string) (inv, state string) {
	inv, state = files(t)
	data, _ := os.ReadFile(inv)
	os.WriteFile(inv, append([]byte("hooks:\n"+hook), data...), 0o600)
	return inv, state
}

// A plain apply fires each host's hooks from this PC once it ends (S8c),
// with the host's counts (S8d); the URL reaches the sink.
func TestApplyFiresTheHooksOfEachHostWhenItEnds(t *testing.T) {
	var mu sync.Mutex
	var got []hooks.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var ev hooks.Event
		json.Unmarshal(body, &ev)
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	}))
	defer srv.Close()
	inv, state := hookedFiles(t, "  - on: [success, failure]\n    webhook: "+srv.URL+"/hook\n")

	code, out, _ := run(t, applyFake(), "apply", "-i", inv, "-s", state, "--host", "web1")
	if code != 0 || strings.Contains(out, "warning") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if len(got) != 1 || got[0].Outcome != "success" || got[0].Host != "web1" || got[0].State != "succeeded" || got[0].JobID != "" ||
		got[0].Changed != 1 || got[0].Unchanged != 0 || got[0].Failed != 0 || got[0].Started.IsZero() || got[0].Finished.Before(got[0].Started) {
		t.Fatalf("events %+v", got)
	}
}

// A host that fails sends a failure event with its error lines; a hook that
// is not delivered is a warning and leaves the exit code as it was (S8f).
func TestApplyHookFailuresAreWarningsOnly(t *testing.T) {
	inv, state := hookedFiles(t, "  - on: [failure]\n    slack: https://hooks.slack.com/services/T0KEN\n")
	f := recordHooks(t, errors.New("slack: HTTP 500"))
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents})
	// chown fails: one resource fails.
	code, out, _ := run(t, fake, "apply", "-i", inv, "-s", state, "--host", "web1")
	if code != 1 || !strings.Contains(out, "warning: web1: hook not delivered: slack: HTTP 500\n") || strings.Contains(out, "T0KEN") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if len(f.events) != 1 || f.events[0].Outcome != "failure" || f.events[0].State != "failed" || f.events[0].Failed == 0 || len(f.events[0].Failures) == 0 {
		t.Fatalf("events %+v", f.events)
	}
}

func TestPlanAndRunFireNoHooks(t *testing.T) {
	inv, state := hookedFiles(t, "  - on: [success, failure]\n    webhook: https://example.com/hook\n")
	f := recordHooks(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:root:root:640\n"}).On(statParents, ports.Output{Stdout: safeParents})
	if code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state); code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	os.WriteFile(state, []byte("commands:\n  - name: rebuild\n    run: make\n    manual: true\n"), 0o600)
	run(t, porttest.NewFake(), "run", "rebuild", "-i", inv, "-s", state, "--host", "web1")
	if len(f.events) != 0 {
		t.Fatalf("fired %+v", f.events)
	}
}

// A hook URL from a secret that is missing stops apply before any host is
// reached.
func TestApplyWithAHookThatCannotBeRenderedConnectsNowhere(t *testing.T) {
	inv, state := hookedFiles(t, "  - on: [failure]\n    webhook: '{{ secret \"hook.url\" }}'\n")
	code, out, dialed := run(t, porttest.NewFake(), "apply", "-i", inv, "-s", state)
	if code != 2 || !strings.Contains(out, "error: host web1: hook #1 webhook: ") || len(dialed) != 0 {
		t.Fatalf("code=%d dialed=%v\n%s", code, dialed, out)
	}
}

// apply --detach sends each host its rendered hooks inside the bundle.
func TestDetachSendsTheHooksInTheBundle(t *testing.T) {
	inv, state := hookedFiles(t, "  - on: [failure]\n    ntfy: https://ntfy.sh/topic\n")
	d := fakeDetach(t)
	if code, out, _ := run(t, applyFake(), "apply", "--detach", "-i", inv, "-s", state, "--host", "web1"); code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	want := []hooks.Hook{{On: []string{"failure"}, Sinks: []hooks.Sink{{Ntfy: "https://ntfy.sh/topic"}}}}
	if got := d.bundles["web1"].Hooks; !reflect.DeepEqual(got, want) {
		t.Fatalf("hooks %#v", got)
	}
}

func hookedJob(resources ...modules.Command) bundle.Bundle {
	b := job()
	for _, r := range resources {
		b.Resources = append(b.Resources, r)
	}
	b.Hooks = []hooks.Hook{{On: []string{"success", "failure"}, Sinks: []hooks.Sink{{Name: "phone", Ntfy: "https://ntfy.sh/topic"}}}}
	return b
}

// The runner fires the job's hooks once its end is written (S8b), with the
// job's ID; one not delivered goes to the job status and the log (S8f).
func TestRunnerFiresTheJobsHooksWhenItEnds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell script")
	}
	f := recordHooks(t, errors.New("phone (ntfy): timed out after 10s"))
	dir, _ := jobDir(t, hookedJob(modules.Command{Name: "boom", Run: "exit 4", Always: true}))

	code, out, _ := runRunner(t, dir)
	if code != cli.ExitFailed || !strings.Contains(out, "warning: hook not delivered: phone (ntfy): timed out after 10s\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if len(f.events) != 1 {
		t.Fatalf("events %+v", f.events)
	}
	ev := f.events[0]
	if ev.Outcome != "failure" || ev.JobID != filepath.Base(dir) || ev.Host != "web1" || ev.State != "failed" || ev.Failed != 1 ||
		len(ev.Failures) != 1 || ev.Failures[0].Resource != "command[boom]" || ev.Finished.IsZero() {
		t.Fatalf("event %+v", ev)
	}
	if st := status(t, dir); st.State != jobdir.Failed || len(st.HooksFailed) != 1 || st.HooksFailed[0] != "phone (ntfy): timed out after 10s" {
		t.Fatalf("status %+v", st)
	}
	log, _ := os.ReadFile(filepath.Join(dir, jobdir.LogFile))
	if !strings.Contains(string(log), "warning: hook not delivered: phone (ntfy)") {
		t.Fatalf("log %q", log)
	}
}

// A cancelled job fires the failure hooks (S7d).
func TestACancelledJobFiresTheFailureHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM")
	}
	f := recordHooks(t)
	dir, _ := jobDir(t, hookedJob(modules.Command{Name: "term", Run: "kill -TERM " + strconv.Itoa(os.Getpid()) + "; sleep 10", Always: true}))
	if code, _, _ := runRunner(t, dir); code != cli.ExitFailed {
		t.Fatalf("code=%d", code)
	}
	if len(f.events) != 1 || f.events[0].Outcome != "failure" || f.events[0].Reason != jobdir.ReasonCancelled {
		t.Fatalf("events %+v", f.events)
	}
}

// A job that cannot open its bundle has no hooks to fire.
func TestARunnerWithoutItsBundleFiresNothing(t *testing.T) {
	f := recordHooks(t)
	dir, _ := jobDir(t, hookedJob())
	os.Remove(filepath.Join(dir, bundle.SealedFile))
	runRunner(t, dir)
	if len(f.events) != 0 {
		t.Fatalf("events %+v", f.events)
	}
}
