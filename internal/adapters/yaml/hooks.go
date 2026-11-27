package yaml

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
)

// hookSpec is one hook as the inventory declares it: when it fires, the
// notifiers it selects by name and, optionally, a sink of its own.
type hookSpec struct {
	On       []string `yaml:"on"`
	Notify   []string `yaml:"notify"`
	sinkSpec `yaml:",inline"`
}

// sinkSpec is one destination: exactly one field is set.
type sinkSpec struct {
	Webhook string   `yaml:"webhook"`
	Ntfy    string   `yaml:"ntfy"`
	Slack   string   `yaml:"slack"`
	Command []string `yaml:"command"`
}

var notifierName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// loadNotifiers reads the notifiers file (relative to the inventory): a map
// of names to one sink each.
func loadNotifiers(inventory, file string) (map[string]hooks.Sink, error) {
	var specs map[string]sinkSpec
	if err := decode(relativeTo(inventory, file), &specs); err != nil {
		return nil, err
	}
	out := map[string]hooks.Sink{}
	for _, name := range slices.Sorted(maps.Keys(specs)) { // the same error on every run
		s := specs[name]
		if !notifierName.MatchString(name) {
			return nil, fmt.Errorf("%s: invalid notifier name %q (letters, digits, _ and -)", file, name)
		}
		sink, n, err := s.sink()
		if err == nil && n == 0 {
			err = fmt.Errorf("set one of webhook, ntfy, slack or command")
		}
		if err != nil {
			return nil, fmt.Errorf("%s: notifier %q: %w", file, name, err)
		}
		sink.Name = name
		out[name] = sink
	}
	return out, nil
}

// resolveHooks checks specs and resolves the notifiers they name. file is
// the notifiers file, "" when the inventory has none.
func resolveHooks(specs []hookSpec, notifiers map[string]hooks.Sink, file string) ([]hooks.Hook, error) {
	var out []hooks.Hook
	for i, s := range specs {
		h, err := s.hook(notifiers, file)
		if err != nil {
			return nil, fmt.Errorf("hooks #%d: %w", i+1, err)
		}
		out = append(out, h)
	}
	return out, nil
}

func (s hookSpec) hook(notifiers map[string]hooks.Sink, file string) (hooks.Hook, error) {
	if len(s.On) == 0 {
		return hooks.Hook{}, fmt.Errorf("on: needs success, failure or both")
	}
	for _, o := range s.On {
		if o != hooks.OnSuccess && o != hooks.OnFailure {
			return hooks.Hook{}, fmt.Errorf("on: %q is not success or failure", o)
		}
	}
	h := hooks.Hook{On: append([]string{}, s.On...)}
	for _, name := range s.Notify {
		if file == "" {
			return hooks.Hook{}, fmt.Errorf("notify: %s needs a notifiers file (set notifiers: <path> in the inventory)", name)
		}
		sink, ok := notifiers[name]
		if !ok {
			return hooks.Hook{}, fmt.Errorf("notifier %q is not defined in %s", name, file)
		}
		h.Sinks = append(h.Sinks, sink)
	}
	sink, n, err := s.sink()
	if err != nil {
		return hooks.Hook{}, err
	}
	if n == 1 {
		h.Sinks = append(h.Sinks, sink)
	}
	if len(h.Sinks) == 0 {
		return hooks.Hook{}, fmt.Errorf("set notify or one of webhook, ntfy, slack or command")
	}
	return h, nil
}

// sink is the sink of s and how many sinks s sets; more than one is an
// error. A URL holding a template is checked once rendered (CheckSink).
func (s sinkSpec) sink() (hooks.Sink, int, error) {
	sink := hooks.Sink{Webhook: s.Webhook, Ntfy: s.Ntfy, Slack: s.Slack, Command: append([]string(nil), s.Command...)}
	n := 0
	for _, set := range []bool{s.Webhook != "", s.Ntfy != "", s.Slack != "", len(s.Command) > 0} {
		if set {
			n++
		}
	}
	if n > 1 {
		return hooks.Sink{}, n, fmt.Errorf("set one of webhook, ntfy, slack or command, not %d", n)
	}
	if n == 1 && !strings.Contains(sink.Webhook+sink.Ntfy+sink.Slack, "{{") {
		if err := CheckSink(sink); err != nil {
			return hooks.Sink{}, n, err
		}
	}
	return sink, n, nil
}

// CheckSink checks the URL of a webhook, ntfy or slack sink. Its message
// never shows the URL, which may hold a token.
func CheckSink(s hooks.Sink) error {
	raw := s.Webhook + s.Ntfy + s.Slack
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http or https URL", s.Kind())
	}
	return nil
}

// hostHooks is the most specific list of hooks for a host: its own, else
// those of the last of its groups that has some, else the top-level ones.
// An empty list (hooks: []) is a list too: it turns hooks off.
func hostHooks(own *[]hooks.Hook, groups []*[]hooks.Hook, top []hooks.Hook) []hooks.Hook {
	if own != nil {
		return *own
	}
	for i := len(groups) - 1; i >= 0; i-- {
		if groups[i] != nil {
			return *groups[i]
		}
	}
	return top
}
