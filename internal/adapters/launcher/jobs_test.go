//go:build linux

package launcher_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
)

const (
	older = "20261126T100000Z-aaaaaa"
	newer = "20261127T100000Z-bbbbbb"
)

// addJob writes the directory of job id with status (none when nil) and log.
func (h *fakeHost) addJob(id string, status *jobdir.Status, log string) {
	h.t.Helper()
	dir := filepath.Join(h.jobs(), id)
	must(h.t, os.MkdirAll(dir, 0o700))
	if status != nil {
		data, err := json.Marshal(status)
		must(h.t, err)
		must(h.t, os.WriteFile(filepath.Join(dir, jobdir.StatusFile), data, 0o600))
	}
	if log != "" {
		must(h.t, os.WriteFile(filepath.Join(dir, jobdir.LogFile), []byte(log), 0o600))
	}
}

// active marks the unit of job id as running.
func (h *fakeHost) active(id string) { h.write("state."+launcher.Unit(id), "active\n") }

func TestJobsListsTheHostsJobsNewestFirst(t *testing.T) {
	h := newHost(t)
	end := start.Add(3 * time.Minute)
	h.addJob(older, &jobdir.Status{ID: older, State: jobdir.Succeeded, Started: start, Finished: &end, Changed: 2, Same: 3}, "")
	h.addJob(newer, &jobdir.Status{ID: newer, State: jobdir.Running, Started: start}, "")
	h.active(newer)
	must(t, os.MkdirAll(filepath.Join(h.jobs(), "not-a-job"), 0o700))

	jobs, err := launcher.Jobs(ctx, local.New(), false)
	must(t, err)
	if len(jobs) != 2 || jobs[0].ID != newer || jobs[1].ID != older {
		t.Fatalf("jobs = %+v", jobs)
	}
	if jobs[0].State != jobdir.Running || jobs[1].State != jobdir.Succeeded || jobs[1].Status.Changed != 2 || jobs[1].Status.Same != 3 ||
		jobs[1].Status.Finished == nil || !jobs[1].Status.Finished.Equal(end) {
		t.Fatalf("jobs = %+v", jobs)
	}
}

// A job marked running whose unit is gone was interrupted; one that never
// wrote its status was too, unless its unit runs.
func TestJobsReportsAJobWhoseRunnerIsGoneAsInterrupted(t *testing.T) {
	h := newHost(t)
	h.addJob(older, &jobdir.Status{ID: older, State: jobdir.Running, Started: start}, "")
	h.addJob(newer, nil, "")

	jobs, err := launcher.Jobs(ctx, local.New(), false)
	must(t, err)
	if len(jobs) != 2 || jobs[0].State != jobdir.Interrupted || jobs[1].State != jobdir.Interrupted {
		t.Fatalf("jobs = %+v", jobs)
	}
	// Without a status, the start comes from the ID.
	if want := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC); !jobs[0].Status.Started.Equal(want) {
		t.Fatalf("started = %v", jobs[0].Status.Started)
	}

	h.active(newer)
	jobs, err = launcher.Jobs(ctx, local.New(), false)
	must(t, err)
	if jobs[0].State != jobdir.Running {
		t.Fatalf("jobs = %+v", jobs)
	}
}

func TestJobsOfAHostWithoutJobsIsEmpty(t *testing.T) {
	newHost(t)
	jobs, err := launcher.Jobs(ctx, local.New(), false)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("jobs = %+v, err = %v", jobs, err)
	}
}

func TestLogPrintsTheJobsLog(t *testing.T) {
	h := newHost(t)
	h.addJob(older, &jobdir.Status{ID: older, State: jobdir.Succeeded}, "+ command[deploy]\n1 change(s) applied\n")
	log, err := launcher.Log(ctx, local.New(), false, older)
	must(t, err)
	if log != "+ command[deploy]\n1 change(s) applied\n" {
		t.Fatalf("log = %q", log)
	}
	if _, err := launcher.Log(ctx, local.New(), false, newer); !errors.Is(err, launcher.ErrUnknownJob) {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelStopsTheJobsUnit(t *testing.T) {
	h := newHost(t)
	h.addJob(newer, &jobdir.Status{ID: newer, State: jobdir.Running}, "")
	h.active(newer)
	h.script("systemctl", `printf '%s\n' "$*" >> "$FAKE/systemctl.calls"
for a; do u=$a; done
case " $* " in *" stop "*) rm -f "$FAKE/state.$u"; exit 0 ;; esac
if [ -f "$FAKE/state.$u" ]; then cat "$FAKE/state.$u"; else echo inactive; fi`)

	must(t, launcher.Cancel(ctx, local.New(), false, newer))
	calls, _ := os.ReadFile(filepath.Join(h.dir, "systemctl.calls"))
	if !slices.Contains(strings.Split(strings.TrimSpace(string(calls)), "\n"), "--user stop -- "+launcher.Unit(newer)) {
		t.Fatalf("systemctl calls:\n%s", calls)
	}
	// Stopped now: a second cancel has nothing to stop.
	if err := launcher.Cancel(ctx, local.New(), false, newer); !errors.Is(err, launcher.ErrNotRunning) {
		t.Fatalf("err = %v", err)
	}
	if err := launcher.Cancel(ctx, local.New(), false, older); !errors.Is(err, launcher.ErrUnknownJob) {
		t.Fatalf("err = %v", err)
	}
}
