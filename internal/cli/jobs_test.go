//go:build linux

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh/pwshtest"
	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const (
	oldJob = "20261126T100000Z-aaaaaa"
	newJob = "20261127T100000Z-bbbbbb"
)

var jobStart = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

// jobsHost is this machine as a rootless host with jobs: HOME is a
// temporary directory, and a fake systemctl answers from state files and
// records what it is asked.
type jobsHost struct {
	t        *testing.T
	dir, inv string
}

func newJobsHost(t *testing.T, inventory string) *jobsHost {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("runs as root: the jobs would be the root jobs")
	}
	d := t.TempDir()
	bin := filepath.Join(d, "bin")
	os.MkdirAll(bin, 0o700)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$FAKE/systemctl.calls"
for a; do u=$a; done
case " $* " in *" stop "*) [ -f "$FAKE/on-stop" ] && . "$FAKE/on-stop"; rm -f "$FAKE/state.$u"; exit 0 ;; esac
if [ -f "$FAKE/state.$u" ]; then cat "$FAKE/state.$u"; else echo inactive; fi
`), 0o755)
	t.Setenv("FAKE", d)
	t.Setenv("HOME", filepath.Join(d, "home"))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	h := &jobsHost{t: t, dir: d, inv: filepath.Join(d, "inventory.yaml")}
	os.WriteFile(h.inv, []byte(inventory), 0o600)
	return h
}

const oneHost = "hosts:\n  - name: web1\n    address: 10.0.0.5\n    user: deploy\n"

func (h *jobsHost) jobDir(id string) string {
	return filepath.Join(h.dir, "home/.local/state/nxgans/jobs", id)
}

func (h *jobsHost) addJob(s jobdir.Status, log string) {
	h.t.Helper()
	dir := h.jobDir(s.ID)
	os.MkdirAll(dir, 0o700)
	data, _ := json.Marshal(s)
	if err := os.WriteFile(filepath.Join(dir, jobdir.StatusFile), data, 0o600); err != nil {
		h.t.Fatal(err)
	}
	if log != "" {
		os.WriteFile(filepath.Join(dir, jobdir.LogFile), []byte(log), 0o600)
	}
}

func (h *jobsHost) setActive(id string, on bool) {
	p := filepath.Join(h.dir, "state."+launcher.Unit(id))
	if on {
		os.WriteFile(p, []byte("active\n"), 0o600)
	} else {
		os.Remove(p)
	}
}

func finished(s jobdir.Status, state, reason string, after time.Duration, changed, same, failed int) jobdir.Status {
	end := s.Started.Add(after)
	s.State, s.Reason, s.Finished, s.Changed, s.Same, s.Failures = state, reason, &end, changed, same, failed
	return s
}

func (h *jobsHost) jobs(dial cli.Dialer, args ...string) (int, string) {
	var out, errOut bytes.Buffer
	if dial == nil {
		dial = func(context.Context, nxyaml.Host) (ports.Transport, error) { return local.New(), nil }
	}
	code := cli.Run(context.Background(), append([]string{"jobs"}, append(args, "-i", h.inv)...), &out, &errOut, dial)
	return code, out.String() + errOut.String()
}

func ts(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05 -0700") }

func TestJobsListPrintsTheHostsJobsNewestFirst(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(finished(jobdir.Status{ID: oldJob, State: jobdir.Running, Started: jobStart.Add(-24 * time.Hour)}, jobdir.Succeeded, "", 3*time.Minute, 2, 3, 0), "")
	h.addJob(jobdir.Status{ID: newJob, State: jobdir.Running, Started: jobStart}, "")
	h.setActive(newJob, true)

	code, out := h.jobs(nil, "list")
	want := "== web1 (10.0.0.5)\n" +
		"  ID                       STATE      STARTED                    FINISHED\n" +
		"  " + newJob + "  running    " + ts(jobStart) + "  -\n" +
		"  " + oldJob + "  succeeded  " + ts(jobStart.Add(-24*time.Hour)) + "  " + ts(jobStart.Add(-24*time.Hour+3*time.Minute)) + "\n"
	if code != 0 || out != want {
		t.Fatalf("code=%d\n%s\nwant\n%s", code, out, want)
	}
}

func TestJobsListOfAHostWithoutJobs(t *testing.T) {
	h := newJobsHost(t, oneHost)
	if code, out := h.jobs(nil, "list"); code != 0 || out != "== web1 (10.0.0.5)\n  no jobs\n" {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

// Without an ID, status reads the latest job; its exit code is the job's.
func TestJobsStatusPrintsTheLatestJobsStateAndCounts(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(finished(jobdir.Status{ID: oldJob, Started: jobStart.Add(-time.Hour)}, jobdir.Succeeded, "", time.Minute, 1, 0, 0), "")
	h.addJob(finished(jobdir.Status{ID: newJob, Started: jobStart}, jobdir.Failed, "", 2*time.Minute, 2, 3, 1), "")

	code, out := h.jobs(nil, "status")
	want := "== web1 (10.0.0.5)\n  job " + newJob + ": failed\n  started " + ts(jobStart) + ", finished " + ts(jobStart.Add(2*time.Minute)) +
		"\n  2 changed, 3 unchanged, 1 failed\n"
	if code != 1 || out != want {
		t.Fatalf("code=%d\n%s\nwant\n%s", code, out, want)
	}
	if code, out := h.jobs(nil, "status", "--host", "web1", oldJob); code != 0 || !strings.Contains(out, "  job "+oldJob+": succeeded\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestJobsStatusOfARunningAndOfAnInterruptedJob(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(jobdir.Status{ID: newJob, State: jobdir.Running, Started: jobStart}, "")
	h.setActive(newJob, true)
	if code, out := h.jobs(nil, "status", newJob); code != 0 || out != "== web1 (10.0.0.5)\n  job "+newJob+": running\n  started "+ts(jobStart)+"\n" {
		t.Fatalf("code=%d\n%s", code, out)
	}
	h.setActive(newJob, false)
	if code, out := h.jobs(nil, "status", newJob); code != 1 || !strings.Contains(out, "  job "+newJob+": interrupted (the runner stopped without writing its end)\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestJobsStatusOfAnUnknownJobIsAUsageError(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(jobdir.Status{ID: oldJob, State: jobdir.Succeeded, Started: jobStart}, "")
	if code, out := h.jobs(nil, "status", newJob); code != 2 || out != "== web1 (10.0.0.5)\n  ! no job "+newJob+" on web1\n" {
		t.Fatalf("code=%d\n%s", code, out)
	}
	h2 := newJobsHost(t, oneHost)
	if code, out := h2.jobs(nil, "logs"); code != 2 || out != "== web1 (10.0.0.5)\n  ! no jobs on web1\n" {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

func TestJobsRefusesBadArgumentsBeforeConnecting(t *testing.T) {
	h := newJobsHost(t, "hosts:\n  - name: web1\n    address: 10.0.0.5\n  - name: web2\n    address: 10.0.0.6\n")
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		t.Fatal("dialed")
		return nil, nil
	}
	for args, want := range map[string]string{
		"":                              "Usage: nxgans jobs",
		"stop":                          "Usage: nxgans jobs",
		"status not-an-id":              `error: "not-an-id" is not a job ID`,
		"status " + newJob:              "error: a job ID belongs to one host: select it with --host",
		"list " + newJob:                "error: nxgans jobs list takes no job ID",
		"logs " + newJob + " " + oldJob: "error: one job ID at most",
	} {
		code, out := h.jobs(dial, strings.Fields(args)...)
		if code != 2 || !strings.Contains(out, want) {
			t.Errorf("jobs %s: code=%d\n%s", args, code, out)
		}
	}
	var out bytes.Buffer
	if code := cli.Run(context.Background(), []string{"jobs", "list"}, &out, &out, dial); code != 2 || !strings.Contains(out.String(), "error: -i is required") {
		t.Errorf("no -i: code=%d\n%s", code, out.String())
	}
}

func TestJobsLogsPrintsTheJobsLog(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(jobdir.Status{ID: newJob, State: jobdir.Succeeded, Started: jobStart}, "+ command[deploy]: run\nweb1: 1 change(s) applied")
	if code, out := h.jobs(nil, "logs", newJob); code != 0 || out != "== web1 (10.0.0.5)\n+ command[deploy]: run\nweb1: 1 change(s) applied\n" {
		t.Fatalf("code=%d\n%q", code, out)
	}
}

func TestJobsOnAnUnreachableHostFail(t *testing.T) {
	h := newJobsHost(t, oneHost+"  - name: win1\n    address: 10.0.0.9\n    os: windows\n")
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		return nil, errors.New("dial tcp: no route to host")
	}
	code, out := h.jobs(dial, "list")
	want := "== web1 (10.0.0.5)\n  ! connection failed: dial tcp: no route to host\n" +
		"== win1 (10.0.0.9)\n  ! connection failed: dial tcp: no route to host\n"
	if code != 1 || out != want {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

// A Windows host answers the PowerShell scripts of launcher.WinJobs and
// WinLog; the records are what those scripts print.
func TestJobsReadsAWindowsHost(t *testing.T) {
	h := newJobsHost(t, "hosts:\n  - name: win1\n    address: 10.0.0.9\n    os: windows\n")
	rec := &pwshtest.Recorder{Answer: func(cmd string) ports.Output {
		if strings.Contains(cmd, "Get-ChildItem") {
			return ports.Output{Stdout: "\x1e" + newJob + " active\r\n" +
				`{"id":"` + newJob + `","state":"running","host":"win1","started":"2026-11-27T13:00:00Z"}`}
		}
		return ports.Output{Stdout: "+ command[deploy]: run\r\n"}
	}}
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return rec, nil }

	code, out := h.jobs(dial, "status")
	if code != 0 || !strings.Contains(out, newJob) || !strings.Contains(out, "running") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if code, out = h.jobs(dial, "logs"); code != 0 || !strings.HasSuffix(out, "+ command[deploy]: run\r\n") {
		t.Fatalf("code=%d\n%q", code, out)
	}
	for _, s := range rec.Scripts {
		if !strings.Contains(s, `C:\ProgramData\nxgans\jobs`) && !strings.Contains(s, "FromBase64String") {
			t.Fatalf("not a Windows script:\n%s", s)
		}
	}
}

// afterRuns calls then once its transport ran n commands.
type afterRuns struct {
	ports.Transport
	n    int
	then func()
}

func (a *afterRuns) Run(ctx context.Context, cmd string) (ports.Output, error) {
	out, err := a.Transport.Run(ctx, cmd)
	if a.n--; a.n == 0 {
		a.then()
	}
	return out, err
}

// wait survives a lost connection and returns once the job ends, with the
// job's exit code.
func TestJobsWaitReconnectsUntilTheJobEnds(t *testing.T) {
	h := newJobsHost(t, oneHost)
	t.Cleanup(cli.SetJobsWait(time.Millisecond, time.Millisecond, time.Minute))
	running := jobdir.Status{ID: newJob, State: jobdir.Running, Started: jobStart}
	h.addJob(running, "")
	h.setActive(newJob, true)
	dials := 0
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		dials++
		if dials == 1 {
			return nil, errors.New("connection reset by peer")
		}
		// It ends after the first read (two commands) of this connection.
		return &afterRuns{Transport: local.New(), n: 2, then: func() {
			h.addJob(finished(running, jobdir.Timeout, "the time limit of 45m0s ran out", time.Hour, 1, 0, 1), "")
			h.setActive(newJob, false)
		}}, nil
	}
	code, out := h.jobs(dial, "wait")
	if code != 1 || dials != 2 ||
		!strings.Contains(out, "web1: connection failed: connection reset by peer; retrying in 1ms\n") ||
		!strings.Contains(out, "web1: waiting for job "+newJob+"\n") ||
		!strings.Contains(out, "== web1 (10.0.0.5)\n  job "+newJob+": timeout (the time limit of 45m0s ran out)\n  started "+ts(jobStart)+", finished "+ts(jobStart.Add(time.Hour))+
			"\n  1 changed, 0 unchanged, 1 failed\n") {
		t.Fatalf("code=%d dials=%d\n%s", code, dials, out)
	}
}

func TestJobsWaitGivesUpOnAHostUnreachableTooLong(t *testing.T) {
	h := newJobsHost(t, oneHost)
	t.Cleanup(cli.SetJobsWait(time.Millisecond, time.Millisecond, 20*time.Millisecond))
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		return nil, errors.New("no route to host")
	}
	code, out := h.jobs(dial, "wait")
	if code != 1 || !strings.Contains(out, "  ! web1 unreachable for 20ms, gave up: connection failed: no route to host\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

// A rejected password is not a host that cannot be reached: trying it again
// only adds failed logins (pam_faillock locks an account after three).
func TestJobsWaitStopsAtARejectedPassword(t *testing.T) {
	for _, rejected := range []error{
		fmt.Errorf("%w: the sudo password was rejected", become.ErrAuth),
		fmt.Errorf("ssh: handshake failed: %w", nxssh.ErrPasswordRejected),
	} {
		h := newJobsHost(t, oneHost)
		t.Cleanup(cli.SetJobsWait(time.Millisecond, time.Millisecond, time.Minute))
		dials := 0
		dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
			dials++
			return nil, rejected
		}
		code, out := h.jobs(dial, "wait")
		if want := "  ! connection failed: " + rejected.Error() + "\n"; code != 1 || dials != 1 || !strings.HasSuffix(out, want) {
			t.Fatalf("code=%d dials=%d, want 1 and 1 ending with %q\n%s", code, dials, want, out)
		}
	}
}

// cancel stops the unit; the runner ends the job as failed, cancelled.
func TestJobsCancelStopsARunningJob(t *testing.T) {
	h := newJobsHost(t, oneHost)
	h.addJob(jobdir.Status{ID: newJob, State: jobdir.Running, Started: jobStart}, "")
	h.setActive(newJob, true)
	end := jobStart.Add(time.Minute).Format(time.RFC3339)
	os.WriteFile(filepath.Join(h.dir, "on-stop"), []byte(`printf '{"id":"`+newJob+`","state":"failed","reason":"cancelled","started":"`+jobStart.Format(time.RFC3339)+
		`","finished":"`+end+`","changed":1,"unchanged":0,"failed":1}' > "$HOME/.local/state/nxgans/jobs/`+newJob+`/status.json"`), 0o600)

	code, out := h.jobs(nil, "cancel")
	if code != 0 || !strings.HasSuffix(out, "  job "+newJob+": failed (cancelled)\n  started "+ts(jobStart)+", finished "+ts(jobStart.Add(time.Minute))+"\n  1 changed, 0 unchanged, 1 failed\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	calls, _ := os.ReadFile(filepath.Join(h.dir, "systemctl.calls"))
	if !strings.Contains(string(calls), "--user stop -- "+launcher.Unit(newJob)+"\n") {
		t.Fatalf("systemctl calls:\n%s", calls)
	}
	// It ended: there is nothing left to cancel.
	if code, out := h.jobs(nil, "cancel"); code != 1 || !strings.Contains(out, "  ! job "+newJob+" is not running: failed\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}

// A hook that could not be delivered is part of the job's status (S8f).
func TestJobsStatusShowsTheHooksNotDelivered(t *testing.T) {
	h := newJobsHost(t, oneHost)
	s := finished(jobdir.Status{ID: newJob, Started: jobStart}, jobdir.Succeeded, "", time.Minute, 1, 0, 0)
	s.HooksFailed = []string{"phone (ntfy): HTTP 500"}
	h.addJob(s, "")
	if code, out := h.jobs(nil, "status"); code != 0 || !strings.HasSuffix(out, "  1 changed, 0 unchanged, 0 failed\n  hook not delivered: phone (ntfy): HTTP 500\n") {
		t.Fatalf("code=%d\n%s", code, out)
	}
}
