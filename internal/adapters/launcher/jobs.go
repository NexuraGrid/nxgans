package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// ErrUnknownJob is a job ID the host has no directory for.
var ErrUnknownJob = errors.New("no such job")

// ErrNotRunning is a job whose unit does not run, so there is nothing to stop.
var ErrNotRunning = errors.New("the job is not running")

// Info is one job as a reader sees it.
type Info struct {
	ID     string
	State  string        // its effective state (see jobdir.Status.Effective)
	Status jobdir.Status // status.json; without one, only ID and Started (from the ID)
}

// recordSep starts each job's record in the output of the Jobs script.
const recordSep = "\x1e"

// Jobs lists the jobs of the host, newest first. root says how nxgans runs
// there, as for Probe. It only reads, and needs no systemd: a host where no
// job ever ran has none.
func Jobs(ctx context.Context, t ports.Transport, root bool) ([]Info, error) {
	tg, err := locate(ctx, t, root)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	if tg == nil {
		return nil, nil
	}
	out, err := t.Run(ctx, "cd -- "+q(tg.JobsRoot())+" 2>/dev/null || exit 0\n"+
		"for id in "+idGlob+"; do\n"+
		"  [ -d \"$id\" ] || continue\n"+
		"  printf '"+recordSep+"%s %s\\n' \"$id\" \"$("+unitState(*tg, "\"nxgans-job-$id.service\"")+")\"\n"+
		"  cat -- \"$id/"+jobdir.StatusFile+"\" 2>/dev/null\n"+
		"done\nexit 0\n")
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("list jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	var jobs []Info
	for _, rec := range strings.Split(out.Stdout, recordSep)[1:] {
		head, body, _ := strings.Cut(rec, "\n")
		id, state, _ := strings.Cut(head, " ")
		if !jobdir.IsID(id) {
			return nil, fmt.Errorf("list jobs: unexpected answer %q", head)
		}
		info := Info{ID: id, Status: jobdir.Status{ID: id}}
		alive := isActive(state)
		if strings.TrimSpace(body) == "" {
			// No status yet: the runner has not started, or never could.
			info.Status.State = jobdir.Running
			info.Status.Started, _ = time.Parse("20060102T150405Z", id[:16])
		} else if err := json.Unmarshal([]byte(body), &info.Status); err != nil {
			return nil, fmt.Errorf("job %s: %s: %w", id, jobdir.StatusFile, err)
		}
		info.State = info.Status.Effective(alive)
		jobs = append(jobs, info)
	}
	// IDs sort by start time.
	slices.SortFunc(jobs, func(a, b Info) int { return strings.Compare(b.ID, a.ID) })
	return jobs, nil
}

// Log returns the log of job id on the host.
func Log(ctx context.Context, t ports.Transport, root bool, id string) (string, error) {
	tg, err := jobTarget(ctx, t, root, id)
	if err != nil {
		return "", err
	}
	dir := path.Join(tg.JobsRoot(), id)
	out, err := t.Run(ctx, "[ -d "+q(dir)+" ] || exit 4\ncat -- "+q(path.Join(dir, jobdir.LogFile))+" 2>/dev/null\nexit 0\n")
	if err != nil {
		return "", fmt.Errorf("read the log of job %s: %w", id, err)
	}
	switch out.ExitCode {
	case 0:
		return out.Stdout, nil
	case 4:
		return "", ErrUnknownJob
	}
	return "", fmt.Errorf("read the log of job %s: exited %d: %s", id, out.ExitCode, strings.TrimSpace(out.Stderr))
}

// Cancel stops the unit of job id. systemd sends the runner SIGTERM and
// waits for it, so the runner ends the job (failed, cancelled) and cleans
// up before Cancel returns.
func Cancel(ctx context.Context, t ports.Transport, root bool, id string) error {
	tg, err := jobTarget(ctx, t, root, id)
	if err != nil {
		return err
	}
	unit := q(Unit(id))
	out, err := t.Run(ctx, "[ -d "+q(path.Join(tg.JobsRoot(), id))+" ] || exit 4\n"+
		"case $("+unitState(*tg, unit)+") in active|activating|reloading) ;; *) exit 5 ;; esac\n"+
		userEnv(*tg)+"systemctl "+userFlag(*tg)+"stop -- "+unit+"\n")
	if err != nil {
		return fmt.Errorf("cancel job %s: %w", id, err)
	}
	switch out.ExitCode {
	case 0:
		return nil
	case 4:
		return ErrUnknownJob
	case 5:
		return ErrNotRunning
	}
	return fmt.Errorf("cancel job %s: exited %d: %s", id, out.ExitCode, strings.TrimSpace(out.Stderr))
}

// jobTarget locates the host's jobs for job id; a host without a jobs root
// has no such job.
func jobTarget(ctx context.Context, t ports.Transport, root bool, id string) (*Target, error) {
	if !jobdir.IsID(id) {
		return nil, fmt.Errorf("%q is not a job ID", id)
	}
	tg, err := locate(ctx, t, root)
	if err != nil {
		return nil, fmt.Errorf("find job %s: %w", id, err)
	}
	if tg == nil {
		return nil, ErrUnknownJob
	}
	return tg, nil
}

// locate finds where the host keeps its jobs, without systemd or anything
// else Probe asks for. It is nil for a rootless user without a home, who
// has no jobs root. Callers say what they were doing in its errors.
func locate(ctx context.Context, t ports.Transport, root bool) (*Target, error) {
	out, err := t.Run(ctx, "printf '%s\\n%s' \"$(id -u)\" \"$HOME\"")
	if err != nil {
		return nil, err
	}
	uid, home, _ := strings.Cut(out.Stdout, "\n")
	if out.ExitCode != 0 || uid == "" {
		return nil, fmt.Errorf("exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	tg := Target{Root: root || uid == "0", UID: uid, Home: home, RuntimeDir: path.Join(userRuntimeBase, uid)}
	if !tg.Root && !strings.HasPrefix(home, "/") {
		return nil, nil
	}
	return &tg, nil
}

// unitState is the shell command printing the ActiveState of unit (a shell
// word).
func unitState(tg Target, unit string) string {
	return userEnv(tg) + "systemctl " + userFlag(tg) + "show -p ActiveState --value -- " + unit + " 2>/dev/null"
}

// isActive reports whether a unit in state still runs its process.
func isActive(state string) bool {
	switch strings.TrimSpace(state) {
	case "active", "activating", "deactivating", "reloading":
		return true
	}
	return false
}
