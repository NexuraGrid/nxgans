//go:build linux

package launcher_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// hook runs f once, before the first command that contains marker.
type hook struct {
	ports.Transport
	marker string
	f      func()
	done   bool
}

func (h *hook) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return h.RunInput(ctx, cmd, nil)
}
func (h *hook) RunInput(ctx context.Context, cmd string, in []byte) (ports.Output, error) {
	if !h.done && strings.Contains(cmd, h.marker) {
		h.done = true
		h.f()
	}
	return h.Transport.RunInput(ctx, cmd, in)
}

// A launch slower than the launch window may lose its lock to a second
// launcher; then it must not start its unit: one job per host.
func TestASlowLaunchNeverLetsTwoJobsRun(t *testing.T) {
	h := newHost(t)
	h.write("systemd-run.active", "")
	tg := h.probe(local.New())
	var second launcher.Job
	var secondErr error
	slow := &hook{Transport: local.New(), marker: "systemd-run", f: func() {
		// A's upload took more than 120 s.
		lock := filepath.Join(h.jobs(), "lock")
		old := time.Now().Add(-130 * time.Second)
		must(t, os.Chtimes(lock, old, old))
		second, secondErr = launcher.Launch(ctx, local.New(), tg, runner, job(), start.Add(time.Minute))
	}}
	first, err := launcher.Launch(ctx, slow, tg, runner, job(), start)
	t.Logf("first=%v err=%v second=%v err=%v lock=%s", first.ID, err, second.ID, secondErr, h.lock())
	if err == nil && secondErr == nil {
		t.Fatalf("two jobs launched on one host: %s and %s (lock held by %s)", first.ID, second.ID, h.lock())
	}
	if !errors.Is(err, jobdir.ErrLockLost) || secondErr != nil || h.lock() != second.ID {
		t.Fatalf("first: %v, second: %v, lock held by %q", err, secondErr, h.lock())
	}
	// The first launch undid what it wrote; the second job is untouched.
	if ids := h.jobDirs(); len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("jobs %v", ids)
	}
}

// A context cancelled while the unit is being started still rolls back.
func TestLaunchRollsBackWhenItsContextIsCancelled(t *testing.T) {
	h := newHost(t)
	tg := h.probe(local.New())
	c, cancel := context.WithCancel(ctx)
	tr := &hook{Transport: local.New(), marker: "systemd-run", f: cancel}
	_, err := launcher.Launch(c, tr, tg, runner, job(), start)
	if err == nil {
		t.Fatal("launch succeeded with a cancelled context")
	}
	if ids := h.jobDirs(); len(ids) != 0 {
		t.Errorf("job dirs left: %v", ids)
	}
	if l := h.lock(); l != "" {
		t.Errorf("lock left: %q", l)
	}
	ents, _ := os.ReadDir(filepath.Join(h.run, "nxgans/jobs"))
	if len(ents) != 0 {
		t.Errorf("keys left: %v", ents)
	}
}

// Lock bytes never run as code inside the alive condition.
func TestALockHolderNeverRunsAsCode(t *testing.T) {
	for _, holder := range []string{`$(touch PWN)`, "`touch PWN`", `"; touch PWN; "`, `x' ; touch PWN ; '`, `$(touch PWN)/../..`} {
		h := newHost(t)
		tg := h.probe(local.New())
		must(t, os.MkdirAll(h.jobs(), 0o700))
		must(t, os.WriteFile(filepath.Join(h.jobs(), "lock"), []byte(holder+"\n"), 0o600))
		wd, _ := os.Getwd()
		_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
		for _, d := range []string{wd, h.jobs(), h.home, h.dir} {
			if _, e := os.Stat(filepath.Join(d, "PWN")); e == nil {
				t.Fatalf("holder %q ran as code in %s", holder, d)
			}
		}
		// Not a job ID: the lock is stale and taken over.
		if err != nil {
			t.Fatalf("holder %q: %v", holder, err)
		}
	}
}

// A home directory with quotes, spaces and $() reaches every script quoted.
func TestAnOddHomeStaysOneQuotedArgument(t *testing.T) {
	h := newHost(t)
	odd := filepath.Join(h.dir, "ho'me `touch PWN` \"x\" ;touch PWN")
	must(t, os.MkdirAll(odd, 0o700))
	t.Setenv("HOME", odd)
	tg := h.probe(local.New())
	j, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	must(t, err)
	if _, e := os.Stat(filepath.Join(j.Dir, "bundle.age")); e != nil {
		t.Fatalf("bundle not at %s: %v", j.Dir, e)
	}
	args, _ := os.ReadFile(filepath.Join(h.dir, "systemd-run.args"))
	if !strings.Contains(string(args), "\n"+j.Dir+"\n") {
		t.Fatalf("job dir not one argument:\n%s", args)
	}
	out, _ := exec.Command("find", h.dir, "-name", "PWN").Output()
	if len(out) != 0 {
		t.Fatalf("ran as code: %s", out)
	}
}

// A lock with a future mtime (the clock stepped back) whose job never
// started is stale, not held until the clock catches up.
func TestALockFromTheFutureIsStale(t *testing.T) {
	h := newHost(t)
	tg := h.probe(local.New())
	must(t, os.MkdirAll(h.jobs(), 0o700))
	lock := filepath.Join(h.jobs(), "lock")
	must(t, os.WriteFile(lock, []byte(other+"\n"), 0o600))
	fut := time.Now().Add(3 * time.Hour)
	must(t, os.Chtimes(lock, fut, fut))
	j, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	must(t, err)
	if h.lock() != j.ID {
		t.Fatalf("lock held by %q", h.lock())
	}
}

// systemd would expand % and $ in the unit's command: such a path is
// refused before anything is written.
func TestLaunchRefusesPathsSystemdWouldExpand(t *testing.T) {
	for _, home := range []string{"h%n", "h$USER"} {
		h := newHost(t)
		odd := filepath.Join(h.dir, home)
		must(t, os.MkdirAll(odd, 0o700))
		t.Setenv("HOME", odd)
		tg := h.probe(local.New())
		_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
		if err == nil || !strings.Contains(err.Error(), "holds % or $, which systemd would expand") {
			t.Fatalf("%s: err = %v", home, err)
		}
		if entries, _ := os.ReadDir(odd); len(entries) != 0 {
			t.Fatalf("%s: written: %v", home, entries)
		}
	}
	h := newHost(t)
	tg := h.probe(local.New())
	if _, err := launcher.Launch(ctx, local.New(), tg, "/opt/nx%i/nxgans", job(), start); err == nil {
		t.Fatal("a runner path with % was accepted")
	}
}

// Running uses the lock's own condition, without taking the lock.
func TestRunningReportsTheJobThatHoldsTheLock(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(h *fakeHost)
		want  string
	}{
		"no job ever ran": {func(*fakeHost) {}, ""},
		"a unit runs": {func(h *fakeHost) {
			holdLock(t, h, time.Hour)
			h.write("state.nxgans-job-"+other+".service", "active\n")
		}, other},
		"a job is being launched": {func(h *fakeHost) { holdLock(t, h, 5*time.Second) }, other},
		"a stale lock":            {func(h *fakeHost) { holdLock(t, h, time.Hour) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			tc.setup(h)
			got, err := launcher.Running(ctx, local.New(), false)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
			if tc.want != "" && h.lock() != other {
				t.Fatal("Running changed the lock")
			}
		})
	}
}
