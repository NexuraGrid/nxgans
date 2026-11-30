package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// localTransport runs the job's commands on this machine; tests replace it.
var localTransport = func() ports.Transport { return local.New() }

// now is the clock of the job's times; tests may replace it.
var now = time.Now

// runRunner is "nxgans runner <job-dir>": the hidden command a detached job
// starts on the target. It takes the job's key (deleting it before anything
// else), opens the sealed bundle, applies it on this machine with the engine
// apply uses, and keeps the job's state in its directory: status.json, the
// log (what apply prints for that host) and report.json. Whatever the
// outcome, the sealed bundle is deleted and the jobs lock released when it
// ends; the files the state manages stay. SIGTERM (systemd stopping the
// job, nxgans jobs cancel) stops it as cancelled, its time limit as timeout.
// On Windows a file named jobdir.CancelFile in the job directory cancels it
// the same way (nxgans jobs cancel writes it). It is not a user command and
// is not listed in the usage.
func runRunner(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(stderr, "usage: nxgans runner <job-dir>")
		return ExitUsage
	}
	dir := args[0]
	id, err := jobkey.ID(dir)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	// From here on, a SIGTERM cancels the job instead of killing the runner,
	// so the cleanup below always runs.
	stopped, stop := signal.NotifyContext(ctx, syscall.SIGTERM)
	defer stop()
	if cancelWatch.on {
		// Windows has no SIGTERM to send: nxgans jobs cancel leaves a file.
		var cancelJob context.CancelFunc
		stopped, cancelJob = context.WithCancel(stopped)
		defer cancelJob()
		cancelFile := filepath.Join(dir, jobdir.CancelFile)
		defer os.Remove(cancelFile)
		go watchCancel(stopped, cancelFile, cancelJob)
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		root := filepath.Dir(filepath.Clean(dir))
		var err error
		switch runtime.GOOS {
		case "linux": // the lock needs flock (util-linux)
			err = jobdir.Release(releaseCtx, local.New(), root, id)
		case "windows":
			err = jobdir.WinRelease(releaseCtx, local.New(), root, id)
		}
		if err != nil {
			fmt.Fprintln(stderr, "warning:", err)
		}
		if runtime.GOOS == "windows" {
			// Last: the task of this job is deleted while it still runs.
			if err := launcher.WinForget(releaseCtx, local.New(), id); err != nil {
				fmt.Fprintln(stderr, "warning:", err)
			}
		}
	}()
	sealedPath := filepath.Join(dir, bundle.SealedFile)
	defer os.Remove(sealedPath)
	// The key first, before anything else can fail.
	key, keyErr := jobkey.Take(dir)

	job, err := jobdir.Open(dir)
	if err != nil {
		// An unreadable status (cut by a power loss, edited by hand) is
		// replaced: the runner writes the job's state from now on.
		fmt.Fprintln(stderr, "warning:", err)
		job = jobdir.New(dir)
	}
	// The job's hooks, once its bundle is open; before that it has none to
	// fire (and an interrupted job never fires them).
	var hs []hooks.Hook
	// refuse ends a job that cannot start: its bundle is deleted and its
	// state written, so nxgans jobs can tell why.
	refuse := func(state string, code int, err error) int {
		os.Remove(sealedPath)
		fmt.Fprintln(stderr, "error:", err)
		if job.Status.Version == "" {
			job.Status.Version = versionNumber()
		}
		if werr := job.Finish(state, err.Error(), nil, now()); werr != nil {
			fmt.Fprintln(stderr, "error:", werr)
		}
		jobHooks(hs, job, nil, stderr)
		return code
	}
	if errors.Is(keyErr, jobkey.ErrGone) {
		return refuse(jobdir.Interrupted, ExitFailed, keyErr)
	}
	if keyErr != nil {
		return refuse(jobdir.Failed, ExitUsage, keyErr)
	}
	sealed, err := os.ReadFile(sealedPath)
	if err != nil {
		return refuse(jobdir.Failed, ExitUsage, err)
	}
	b, err := bundle.Open(sealed, key, versionNumber())
	if err != nil {
		return refuse(jobdir.Failed, ExitUsage, err)
	}
	hs = b.Hooks
	if b.OS != runtime.GOOS {
		return refuse(jobdir.Failed, ExitUsage, fmt.Errorf("the job of %s is for %s, this runner runs on %s", b.Host, b.OS, runtime.GOOS))
	}
	// Nothing in the bundle is needed on disk any more.
	if err := os.Remove(sealedPath); err != nil {
		fmt.Fprintln(stderr, "warning:", err)
	}

	if err := job.Start(b.Host, versionNumber(), now()); err != nil {
		return refuse(jobdir.Failed, ExitFailed, err)
	}
	logFile, err := job.OpenLog()
	if err != nil {
		return refuse(jobdir.Failed, ExitFailed, err)
	}
	defer logFile.Close()
	out := io.MultiWriter(stdout, logFile)

	jobCtx, cancel := stopped, context.CancelFunc(func() {})
	if b.Timeout > 0 {
		jobCtx, cancel = context.WithTimeout(stopped, b.Timeout)
	}
	defer cancel()

	t := localTransport()
	defer t.Close()
	var report []jobdir.Entry
	rep := engine.ApplyNotify(jobCtx, b.Host, t, b.Resources, func(rr domain.ResourceReport) {
		report = append(report, jobdir.EntryOf(rr))
	})
	printReport(out, rep, "apply", false)

	state, reason, code := jobdir.Succeeded, "", ExitOK
	// The outcome is what happened to the resources: a job whose every
	// resource went through succeeded, even if it was stopped or ran out of
	// time right after. Only a failed job is told apart by why it stopped.
	if rep.Failed() {
		state, code = jobdir.Failed, ExitFailed
		switch {
		case stopped.Err() != nil:
			reason = jobdir.ReasonCancelled
		case errors.Is(jobCtx.Err(), context.DeadlineExceeded):
			state, reason = jobdir.Timeout, fmt.Sprintf("the time limit of %s ran out", b.Timeout)
		}
	}
	if err := job.Finish(state, reason, report, now()); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	// After the end is written, so nxgans jobs sees it while they are sent.
	jobHooks(hs, job, report, out)
	return code
}

// cancelWatch says whether the runner watches its job directory for
// jobdir.CancelFile, and how often: on Windows, where nxgans jobs cancel
// cannot send SIGTERM. Tests turn it on elsewhere.
var cancelWatch = struct {
	on   bool
	poll time.Duration
}{on: runtime.GOOS == "windows", poll: time.Second}

// watchCancel calls cancel once file exists, until ctx ends.
func watchCancel(ctx context.Context, file string, cancel context.CancelFunc) {
	tick := time.NewTicker(cancelWatch.poll)
	defer tick.Stop()
	for {
		if _, err := os.Stat(file); err == nil {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
