package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const jobsUsage = `Usage: nxgans jobs <list|status|wait|logs|cancel> -i <inventory.yaml> [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [<job-id>]

Reads the detached jobs (apply --detach) of the selected hosts, connecting
to them as plan does. Without a job ID, a command uses the host's latest job;
a job ID belongs to one host, so it needs a single host selected.

  list    the host's jobs, newest first: ID, state, started, finished
  status  one job's state and counts
  wait    wait until the job is no longer running, reconnecting when the
          connection drops, then print its status
  logs    the job's log: what apply printed for that host
  cancel  stop a running job; its runner ends it as failed (cancelled)

Exit codes: 0 succeeded (or still running, for status; or nothing failed,
for list, logs and cancel), 1 the job failed, timed out or was interrupted,
or a host could not be reached, 2 a usage error or an unknown job ID.
`

// jobsWait paces "nxgans jobs wait": how often it reads a running job, the
// first delay before reconnecting (doubled up to maxRetry each time), and
// how long a host may stay unreachable before it gives up.
var jobsWait = struct{ poll, retry, maxRetry, giveUp time.Duration }{
	poll: 10 * time.Second, retry: 2 * time.Second, maxRetry: 30 * time.Second, giveUp: 15 * time.Minute,
}

// runJobs is "nxgans jobs".
func runJobs(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) int {
	if len(args) == 0 || !strings.Contains(" list status wait logs cancel ", " "+args[0]+" ") {
		fmt.Fprint(stderr, jobsUsage)
		return ExitUsage
	}
	cmd := args[0]
	fs := flag.NewFlagSet("nxgans jobs "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, jobsUsage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	only := fs.String("host", "", "only the jobs of this inventory host")
	group := fs.String("group", "", "only the jobs of the hosts of this inventory group")
	askSSHPass := fs.Bool("ask-ssh-pass", false, "prompt once for the SSH login password used for every host, for hosts without an installed key yet (or set NXGANS_SSH_PASS)")
	askBecomePass := fs.Bool("ask-become-pass", false, "prompt once for the sudo password used by hosts with become (or set NXGANS_BECOME_PASS)")
	// The job ID may come before, between or after the flags.
	var ids []string
	for rest := args[1:]; ; {
		if err := fs.Parse(rest); err != nil {
			return ExitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		ids, rest = append(ids, fs.Arg(0)), fs.Args()[1:]
	}
	var id string
	switch {
	case len(ids) > 1:
		fmt.Fprintln(stderr, "error: one job ID at most")
		return ExitUsage
	case len(ids) == 1 && cmd == "list":
		fmt.Fprintln(stderr, "error: nxgans jobs list takes no job ID")
		return ExitUsage
	case len(ids) == 1:
		if id = ids[0]; !jobdir.IsID(id) {
			fmt.Fprintf(stderr, "error: %q is not a job ID\n", id)
			return ExitUsage
		}
	}
	if *inv == "" {
		fmt.Fprintln(stderr, "error: -i is required")
		fs.Usage()
		return ExitUsage
	}
	all, err := nxyaml.LoadInventory(*inv)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	hosts, err := app.SelectHosts(all, *only, *group)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	if id != "" && len(hosts) != 1 {
		fmt.Fprintln(stderr, "error: a job ID belongs to one host: select it with --host")
		return ExitUsage
	}
	if code := setSSHPassword(hosts, *askSSHPass, stderr); code != ExitOK {
		return code
	}
	if code := setBecomePassword(hosts, *askBecomePass, stderr); code != ExitOK {
		return code
	}
	code := ExitOK
	for _, h := range hosts {
		fmt.Fprintf(stdout, "== %s (%s)\n", h.Name, h.Address)
		code = max(code, jobsHost(ctx, cmd, h, id, dial, stdout, stderr))
	}
	return code
}

// jobsHost runs one jobs command against h and returns its exit code.
func jobsHost(ctx context.Context, cmd string, h nxyaml.Host, id string, dial Dialer, stdout, stderr io.Writer) int {
	at := jobsOf(h)
	if cmd == "wait" {
		return waitJob(ctx, h, at, id, dial, stdout, stderr)
	}
	t, err := dial(ctx, h)
	if err != nil {
		fmt.Fprintf(stdout, "  ! connection failed: %v\n", err)
		return ExitFailed
	}
	defer t.Close()
	jobs, err := at.list(ctx, t)
	if err != nil {
		fmt.Fprintf(stdout, "  ! %v\n", err)
		return ExitFailed
	}
	if cmd == "list" {
		printJobs(stdout, jobs)
		return ExitOK
	}
	j, code := findJob(stdout, h.Name, jobs, id)
	if code != ExitOK {
		return code
	}
	switch cmd {
	case "logs":
		log, err := at.log(ctx, t, j.ID)
		if err != nil {
			fmt.Fprintf(stdout, "  ! %v\n", err)
			return ExitFailed
		}
		if log != "" && !strings.HasSuffix(log, "\n") {
			log += "\n"
		}
		fmt.Fprint(stdout, log)
		return ExitOK
	case "cancel":
		return cancelJob(ctx, t, at, h.Name, j, stdout)
	}
	printStatus(stdout, j)
	return stateCode(j.State)
}

// findJob is job id among jobs, or the latest one without an ID.
func findJob(stdout io.Writer, host string, jobs []launcher.Info, id string) (launcher.Info, int) {
	for _, j := range jobs {
		if id == "" || j.ID == id {
			return j, ExitOK
		}
	}
	if id == "" {
		fmt.Fprintf(stdout, "  ! no jobs on %s\n", host)
	} else {
		fmt.Fprintf(stdout, "  ! no job %s on %s\n", id, host)
	}
	return launcher.Info{}, ExitUsage
}

// cancelJob stops j and prints how its runner ended it.
func cancelJob(ctx context.Context, t ports.Transport, at hostJobs, host string, j launcher.Info, stdout io.Writer) int {
	if j.State != jobdir.Running {
		fmt.Fprintf(stdout, "  ! job %s is not running: %s\n", j.ID, j.State)
		return ExitFailed
	}
	if err := at.cancel(ctx, t, j.ID); err != nil {
		if errors.Is(err, launcher.ErrNotRunning) {
			err = fmt.Errorf("job %s is not running: it ended meanwhile", j.ID)
		}
		fmt.Fprintf(stdout, "  ! %v\n", err)
		return ExitFailed
	}
	jobs, err := at.list(ctx, t)
	if err != nil {
		fmt.Fprintf(stdout, "  ! job %s stopped, but reading its status failed: %v\n", j.ID, err)
		return ExitFailed
	}
	j, code := findJob(stdout, host, jobs, j.ID)
	if code == ExitOK {
		printStatus(stdout, j)
	}
	return code
}

// waitJob reads job id (the latest without one) on h until it is no longer
// running, reconnecting with backoff when the host cannot be reached, and
// gives up once it was unreachable for jobsWait.giveUp.
func waitJob(ctx context.Context, h nxyaml.Host, at hostJobs, id string, dial Dialer, stdout, stderr io.Writer) int {
	var t ports.Transport
	defer func() {
		if t != nil {
			t.Close()
		}
	}()
	reached, retry, told := now(), jobsWait.retry, false
	for {
		var jobs []launcher.Info
		var err error
		if t == nil {
			if t, err = dial(ctx, h); err != nil {
				// A rejected password stays rejected: each retry would only
				// add a failed login (pam_faillock locks after three).
				if errors.Is(err, become.ErrAuth) || errors.Is(err, nxssh.ErrPasswordRejected) {
					fmt.Fprintf(stdout, "  ! connection failed: %v\n", err)
					return ExitFailed
				}
				t, err = nil, fmt.Errorf("connection failed: %w", err)
			}
		}
		if t != nil {
			if jobs, err = at.list(ctx, t); err != nil {
				t.Close()
				t = nil
			}
		}
		delay := jobsWait.poll
		if err == nil {
			j, code := findJob(stdout, h.Name, jobs, id)
			if code != ExitOK {
				return code
			}
			if j.State != jobdir.Running {
				printStatus(stdout, j)
				return stateCode(j.State)
			}
			// Stay on this job, even if a newer one shows up.
			id = j.ID
			if !told {
				fmt.Fprintf(stderr, "%s: waiting for job %s\n", h.Name, id)
				told = true
			}
			reached, retry = now(), jobsWait.retry
		} else {
			if ctx.Err() == nil && now().Sub(reached) >= jobsWait.giveUp {
				fmt.Fprintf(stdout, "  ! %s unreachable for %s, gave up: %v\n", h.Name, jobsWait.giveUp, err)
				return ExitFailed
			}
			if ctx.Err() == nil {
				fmt.Fprintf(stderr, "%s: %v; retrying in %s\n", h.Name, err, retry)
			}
			delay, retry = retry, min(retry*2, jobsWait.maxRetry)
		}
		select {
		case <-ctx.Done():
			what := "the job"
			if id != "" {
				what = "job " + id
			}
			fmt.Fprintf(stdout, "  ! stopped waiting for %s on %s\n", what, h.Name)
			return ExitFailed
		case <-time.After(delay):
		}
	}
}

func printJobs(w io.Writer, jobs []launcher.Info) {
	if len(jobs) == 0 {
		fmt.Fprintln(w, "  no jobs")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  ID\tSTATE\tSTARTED\tFINISHED")
	for _, j := range jobs {
		end := "-"
		if j.Status.Finished != nil {
			end = stamp(*j.Status.Finished)
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", j.ID, j.State, stamp(j.Status.Started), end)
	}
	tw.Flush()
}

func printStatus(w io.Writer, j launcher.Info) {
	reason := j.Status.Reason
	if j.State == jobdir.Interrupted && j.Status.State == jobdir.Running {
		reason = "the runner stopped without writing its end"
	}
	if reason != "" {
		reason = " (" + reason + ")"
	}
	fmt.Fprintf(w, "  job %s: %s%s\n", j.ID, j.State, reason)
	if j.Status.Finished == nil {
		fmt.Fprintf(w, "  started %s\n", stamp(j.Status.Started))
		return
	}
	fmt.Fprintf(w, "  started %s, finished %s\n", stamp(j.Status.Started), stamp(*j.Status.Finished))
	fmt.Fprintf(w, "  %d changed, %d unchanged, %d failed\n", j.Status.Changed, j.Status.Same, j.Status.Failures)
	for _, f := range j.Status.HooksFailed {
		fmt.Fprintf(w, "  hook not delivered: %s\n", f)
	}
}

// stateCode is the exit code of a job in state, like apply's.
func stateCode(state string) int {
	if state == jobdir.Succeeded || state == jobdir.Running {
		return ExitOK
	}
	return ExitFailed
}

func stamp(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05 -0700") }

// hostJobs reads and cancels the jobs of one host, Linux or Windows.
type hostJobs struct{ root, windows bool }

// jobsOf is where h keeps its jobs. On Linux nxgans runs as root there
// with user root or become: root jobs. On Windows jobs always run as SYSTEM.
func jobsOf(h nxyaml.Host) hostJobs {
	return hostJobs{root: h.User == "root" || h.Become, windows: h.OS == nxyaml.OSWindows}
}

func (a hostJobs) list(ctx context.Context, t ports.Transport) ([]launcher.Info, error) {
	if a.windows {
		return launcher.WinJobs(ctx, t)
	}
	return launcher.Jobs(ctx, t, a.root)
}

func (a hostJobs) log(ctx context.Context, t ports.Transport, id string) (string, error) {
	if a.windows {
		return launcher.WinLog(ctx, t, id)
	}
	return launcher.Log(ctx, t, a.root, id)
}

func (a hostJobs) cancel(ctx context.Context, t ports.Transport, id string) error {
	if a.windows {
		return launcher.WinCancel(ctx, t, id)
	}
	return launcher.Cancel(ctx, t, a.root, id)
}

func (a hostJobs) running(ctx context.Context, t ports.Transport) (string, error) {
	if a.windows {
		return launcher.WinRunning(ctx, t)
	}
	return launcher.Running(ctx, t, a.root)
}
