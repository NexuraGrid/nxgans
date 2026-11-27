package cli

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/app"
)

// fireHooks delivers hooks; tests replace it.
var fireHooks = hooks.Fire

// hookWindow bounds the delivery of the hooks of one end: every sink gets
// its 3 attempts within it, and a job stopping (systemd waits 90 s) still
// fires them.
const hookWindow = 60 * time.Second

// counts are the counts of a report, as jobdir.Job.Finish keeps them, and
// the failed resources with their error lines.
func counts(report []jobdir.Entry) (changed, same, failed int, failures []hooks.Failure) {
	for _, e := range report {
		switch {
		case e.Error != "":
			failed++
			failures = append(failures, hooks.Failure{Resource: e.Resource, Error: e.Error})
		case e.Applied:
			changed++
		default:
			same++
		}
	}
	return changed, same, failed, failures
}

// jobHooks fires the hooks of a job that ended, from the target (S8b), and
// records in its status the ones that were not delivered (S8f).
func jobHooks(hs []hooks.Hook, job *jobdir.Job, report []jobdir.Entry, out io.Writer) {
	if len(hs) == 0 {
		return
	}
	s := job.Status
	ev := hooks.Event{Outcome: hooks.OutcomeOf(s.State), JobID: s.ID, Host: s.Host, State: s.State, Reason: s.Reason, Started: s.Started}
	if s.Finished != nil {
		ev.Finished = *s.Finished
	}
	ev.Changed, ev.Unchanged, ev.Failed, ev.Failures = counts(report)
	ctx, cancel := context.WithTimeout(context.Background(), hookWindow)
	defer cancel()
	errs := fireHooks(ctx, hs, ev)
	if len(errs) == 0 {
		return
	}
	var failed []string
	for _, err := range errs {
		fmt.Fprintf(out, "warning: hook not delivered: %v\n", err)
		failed = append(failed, err.Error())
	}
	if err := job.HooksFailed(failed); err != nil {
		fmt.Fprintln(out, "warning:", err)
	}
}

// applyHooks fires, once a plain apply ended, each host's hooks from this
// PC (S8c), all hosts at once. A hook not delivered is a warning on stderr
// and never changes the exit code.
func applyHooks(ctx context.Context, results []app.HostResult, lists [][]hooks.Hook, started time.Time, ended map[string]time.Time, stderr io.Writer) {
	interrupted := ctx.Err() != nil // Ctrl-C: the hooks still fire
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hookWindow)
	defer cancel()
	warnings := make([][]error, len(results))
	var wg sync.WaitGroup
	for i, r := range results {
		if i >= len(lists) || len(lists[i]) == 0 {
			continue
		}
		end, ok := ended[r.Host.Name]
		if !ok { // a host that was never printed (refused, interrupted) ended with the run
			end = now()
		}
		ev := hooks.Event{Host: r.Host.Name, State: jobdir.Succeeded, Started: started.UTC(), Finished: end.UTC()}
		var report []jobdir.Entry
		for _, rr := range r.Report.Resources {
			report = append(report, jobdir.EntryOf(rr))
		}
		ev.Changed, ev.Unchanged, ev.Failed, ev.Failures = counts(report)
		switch {
		case r.DialErr != nil:
			ev.State, ev.Reason = jobdir.Failed, "connection failed"
		case r.Refused != nil:
			ev.State, ev.Reason = jobdir.Failed, r.Refused.Error()
		case r.Failed() && interrupted:
			ev.State, ev.Reason = jobdir.Failed, "interrupted"
		case r.Failed():
			ev.State = jobdir.Failed
		}
		ev.Outcome = hooks.OutcomeOf(ev.State)
		wg.Add(1)
		go func() {
			defer wg.Done()
			warnings[i] = fireHooks(ctx, lists[i], ev)
		}()
	}
	wg.Wait()
	for i, errs := range warnings {
		for _, err := range errs {
			fmt.Fprintf(stderr, "warning: %s: hook not delivered: %v\n", results[i].Host.Name, err)
		}
	}
}
