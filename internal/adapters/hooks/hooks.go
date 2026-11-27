// Package hooks notifies the end of an apply: a detached job's runner fires
// them on the target when the job ends, and a plain apply fires them on the
// operator's PC once per host when the run ends. Hooks are declared in the
// inventory (see the yaml adapter); a hook says on which outcomes it fires
// and the sinks it sends to.
//
// A hook that cannot be delivered never changes the result of the job or of
// apply: Fire returns what failed, for a warning. Sink URLs may hold tokens,
// so nothing this package returns or prints holds a URL, a command line or
// the payload; a sink is named by Label.
package hooks

import (
	"slices"
	"time"
)

// Outcomes a hook fires on.
const (
	OnSuccess = "success"
	OnFailure = "failure" // failed, timeout and cancelled
)

// Hook is one hook of a host.
type Hook struct {
	On    []string `json:"on"`    // OnSuccess, OnFailure, or both
	Sinks []Sink   `json:"sinks"` // the notifiers it names, then its inline sink
}

// Fires reports whether h fires on outcome.
func (h Hook) Fires(outcome string) bool { return slices.Contains(h.On, outcome) }

// Sink is one destination. Exactly one of Webhook, Ntfy, Slack and Command
// is set.
type Sink struct {
	Name    string   `json:"name,omitempty"`    // the notifier's name; "" for a sink inline in a hook
	Webhook string   `json:"webhook,omitempty"` // HTTP POST of the Event as JSON
	Ntfy    string   `json:"ntfy,omitempty"`    // a ntfy topic URL: POST of a text message
	Slack   string   `json:"slack,omitempty"`   // a Slack incoming webhook URL
	Command []string `json:"command,omitempty"` // argv run on the machine that fires the hook; the Event on stdin
}

// Kind is the kind of s: webhook, ntfy, slack or command.
func (s Sink) Kind() string {
	switch {
	case s.Webhook != "":
		return "webhook"
	case s.Ntfy != "":
		return "ntfy"
	case s.Slack != "":
		return "slack"
	case len(s.Command) > 0:
		return "command"
	}
	return ""
}

// Label names s in messages without its URL or command: the notifier's name
// and kind, like "ops-slack (slack)", or the kind alone for an inline sink.
func (s Sink) Label() string {
	if s.Name == "" {
		return s.Kind()
	}
	return s.Name + " (" + s.Kind() + ")"
}

// Event is what a hook sends: the end of one host's apply. It never holds
// secrets or file contents: the error lines are those apply prints.
type Event struct {
	Outcome   string    `json:"event"`            // OnSuccess or OnFailure
	JobID     string    `json:"job_id,omitempty"` // empty for a plain apply
	Host      string    `json:"host"`
	State     string    `json:"state"`            // succeeded, failed or timeout
	Reason    string    `json:"reason,omitempty"` // why it failed without a resource failing (cancelled, the time limit...)
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished"`
	Changed   int       `json:"changed"`
	Unchanged int       `json:"unchanged"`
	Failed    int       `json:"failed"`
	Failures  []Failure `json:"failures,omitempty"`
}

// Failure is a resource that failed, with its error line.
type Failure struct {
	Resource string `json:"resource"`
	Error    string `json:"error"`
}

// OutcomeOf is the outcome of a job or apply that ended in state:
// OnSuccess for succeeded, OnFailure for anything else.
func OutcomeOf(state string) string {
	if state == "succeeded" {
		return OnSuccess
	}
	return OnFailure
}
