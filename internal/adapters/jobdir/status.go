package jobdir

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/NexuraGrid/nxgans/internal/domain"
)

// States of a job.
const (
	Running     = "running"
	Succeeded   = "succeeded"
	Failed      = "failed"      // a resource failed, the job was cancelled, or it could not start
	Timeout     = "timeout"     // its time limit ran out
	Interrupted = "interrupted" // the runner stopped without writing its end
)

// Reasons a failed job did not run to its end.
const ReasonCancelled = "cancelled"

// Status is status.json.
type Status struct {
	ID       string     `json:"id"`
	Host     string     `json:"host"`
	Version  string     `json:"version"`
	State    string     `json:"state"`
	Reason   string     `json:"reason,omitempty"` // why it failed without a resource failing, or was interrupted
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
	Changed  int        `json:"changed"`   // resources applied
	Same     int        `json:"unchanged"` // resources already as wanted
	Failures int        `json:"failed"`    // resources that failed
	// HooksFailed are the hooks that could not be delivered when the job
	// ended, "<sink>: <reason>", with no URL. They never change State.
	HooksFailed []string `json:"hooks_failed,omitempty"`
}

// Effective is the state of s as a reader sees it: a job still marked
// running whose runner is no longer alive was interrupted.
func (s Status) Effective(alive bool) string {
	if s.State == Running && !alive {
		return Interrupted
	}
	return s.State
}

// Entry is one resource of report.json. It never holds commands or file
// contents, which may carry secrets: only what apply prints without -v.
type Entry struct {
	Resource string   `json:"resource"`
	Changes  []string `json:"changes,omitempty"` // summaries
	Notes    []string `json:"notes,omitempty"`
	Applied  bool     `json:"applied"`
	Error    string   `json:"error,omitempty"`
}

// EntryOf is the report entry of rr.
func EntryOf(rr domain.ResourceReport) Entry {
	e := Entry{Resource: rr.Resource, Notes: rr.Notes, Applied: rr.Applied}
	for _, c := range rr.Changes {
		e.Changes = append(e.Changes, c.Summary)
	}
	if rr.Err != nil {
		e.Error = rr.Err.Error()
	}
	return e
}

// Job is the directory of one job, written by its runner.
type Job struct {
	Dir    string
	Status Status
}

// New is the job directory dir with no status yet.
func New(dir string) *Job {
	return &Job{Dir: dir, Status: Status{ID: filepath.Base(filepath.Clean(dir))}}
}

// Open opens the job directory dir, with the status the launcher wrote in
// it, if any.
func Open(dir string) (*Job, error) {
	j := New(dir)
	data, err := os.ReadFile(filepath.Join(dir, StatusFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return j, nil
	case err != nil:
		return nil, fmt.Errorf("job status: %w", err)
	}
	if err := json.Unmarshal(data, &j.Status); err != nil {
		return nil, fmt.Errorf("job status %s: %w", filepath.Join(dir, StatusFile), err)
	}
	return j, nil
}

// Start marks the job running on host.
func (j *Job) Start(host, version string, now time.Time) error {
	j.Status.Host, j.Status.Version, j.Status.State = host, version, Running
	if j.Status.Started.IsZero() {
		j.Status.Started = now.UTC()
	}
	return j.writeStatus()
}

// OpenLog opens the job's log for appending.
func (j *Job) OpenLog() (*os.File, error) {
	return os.OpenFile(filepath.Join(j.Dir, LogFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
}

// Finish writes the report and the end of the job: its state, why when it
// did not run to its end, and the counts of the report.
func (j *Job) Finish(state, reason string, report []Entry, now time.Time) error {
	s := &j.Status
	s.State, s.Reason = state, reason
	if s.Started.IsZero() {
		s.Started = now.UTC()
	}
	end := now.UTC()
	s.Finished = &end
	s.Changed, s.Same, s.Failures = 0, 0, 0
	for _, e := range report {
		switch {
		case e.Error != "":
			s.Failures++
		case e.Applied:
			s.Changed++
		default:
			s.Same++
		}
	}
	if report == nil {
		report = []Entry{}
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(j.Dir, ReportFile), append(data, '\n')); err != nil {
		return err
	}
	return j.writeStatus()
}

// HooksFailed records the hooks that could not be delivered after the job
// ended.
func (j *Job) HooksFailed(failed []string) error {
	j.Status.HooksFailed = failed
	return j.writeStatus()
}

func (j *Job) writeStatus() error {
	data, err := json.MarshalIndent(j.Status, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(j.Dir, StatusFile), append(data, '\n'))
}

// writeFile replaces p atomically (a temporary file in the same directory,
// then a rename), mode 0600, so a reader never sees half a file.
func writeFile(p string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*")
	if err != nil {
		return fmt.Errorf("job: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("job: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("job: %w", err)
	}
	// On disk before the rename, so a power loss never leaves an empty file.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("job: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("job: %w", err)
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return fmt.Errorf("job: %w", err)
	}
	return nil
}
