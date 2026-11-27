// Package app runs plan and apply for any front end (the CLI, the TUI): it
// loads the inventory, secrets and desired state, selects hosts, renders each
// host's resources, connects and reconciles. It never prints; front ends
// render the returned reports and the events they subscribe to.
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// Mode selects between computing changes and applying them.
type Mode int

const (
	Plan Mode = iota
	Apply
)

// Dialer opens a transport to a host.
type Dialer func(ctx context.Context, h nxyaml.Host) (ports.Transport, error)

// Options names the files a session is built from.
type Options struct {
	Inventory   string
	State       string
	SecretFiles []string // later files override earlier ones
	AgeKeyFile  string   // already resolved; see ResolveAgeKey
}

// Session holds a loaded inventory and the inputs needed to render each host's
// desired state.
type Session struct {
	Hosts   []nxyaml.Host // every inventory host, in file order
	state   string
	secrets ports.Secrets
}

// Open loads the inventory and secrets and checks the host-independent parts
// of the state file.
func Open(o Options) (*Session, error) {
	hosts, err := nxyaml.LoadInventory(o.Inventory)
	if err != nil {
		return nil, err
	}
	s := &Session{Hosts: hosts, state: o.State}
	if len(o.SecretFiles) > 0 {
		store, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: o.AgeKeyFile}, o.SecretFiles...)
		if err != nil {
			return nil, err
		}
		s.secrets = store
	}
	if err := nxyaml.CheckState(o.State); err != nil {
		return nil, err
	}
	return s, nil
}

// Render builds the resources of every host before any connection, so a
// variable missing on one host leaves all hosts untouched.
func (s *Session) Render(hosts []nxyaml.Host) ([][]ports.Resource, error) {
	states := make([][]ports.Resource, len(hosts))
	for i, h := range hosts {
		var err error
		states[i], err = nxyaml.LoadState(s.state, s.secrets, TemplateHost(h))
		if err != nil {
			return nil, fmt.Errorf("host %s: %w", h.Name, err)
		}
	}
	return states, nil
}

// AdoptEntries returns, for every host, the env_files and blocks entries of
// the state as written with the resources that host gets (see nxgans adopt),
// before any connection, like Render.
func (s *Session) AdoptEntries(hosts []nxyaml.Host) ([][]nxyaml.AdoptEntry, error) {
	out := make([][]nxyaml.AdoptEntry, len(hosts))
	for i, h := range hosts {
		var err error
		if out[i], err = nxyaml.AdoptEntries(s.state, s.secrets, TemplateHost(h)); err != nil {
			return nil, fmt.Errorf("host %s: %w", h.Name, err)
		}
	}
	return out, nil
}

// TemplateHost is what templates of the state see of h.
func TemplateHost(h nxyaml.Host) templating.Host {
	return templating.Host{Name: h.Name, Address: h.Address, Vars: h.Vars, Groups: h.Groups, OS: h.OS, ContainerRuntime: h.ContainerRuntime, ComposeProvider: h.ComposeProvider, PodmanUser: h.PodmanUser}
}

// SelectHosts keeps all hosts, the one named only, or the members of group.
func SelectHosts(hosts []nxyaml.Host, only, group string) ([]nxyaml.Host, error) {
	if only != "" && group != "" {
		return nil, fmt.Errorf("--host and --group cannot be combined")
	}
	if group != "" {
		var selected []nxyaml.Host
		for _, h := range hosts {
			for _, g := range h.Groups {
				if g == group {
					selected = append(selected, h)
					break
				}
			}
		}
		if len(selected) == 0 {
			return nil, fmt.Errorf("no host in group %q", group)
		}
		return selected, nil
	}
	if only == "" {
		return hosts, nil
	}
	for _, h := range hosts {
		if h.Name == only {
			return []nxyaml.Host{h}, nil
		}
	}
	return nil, fmt.Errorf("host %q not found in inventory", only)
}

// SelectManual keeps, for each host, only the manual commands named, in
// state order and invoked so they run ("nxgans run").
func SelectManual(states [][]ports.Resource, names []string) ([][]ports.Resource, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	out := make([][]ports.Resource, len(states))
	for i, rs := range states {
		found := map[string]bool{}
		for _, r := range rs {
			c, ok := r.(modules.Command)
			if !ok || !want[c.Name] {
				continue
			}
			if !c.Manual {
				return nil, fmt.Errorf("command %q is not manual (it runs with plan and apply; set manual: true to run it with nxgans run)", c.Name)
			}
			found[c.Name] = true
			out[i] = append(out[i], c.Invoke())
		}
		for _, n := range names {
			if !found[n] {
				return nil, fmt.Errorf("no command %q in the state", n)
			}
		}
	}
	return out, nil
}

// HostResult is the outcome of one host: a connection error, a refusal by
// Events.Guard, or its report.
type HostResult struct {
	Host    nxyaml.Host
	DialErr error
	Refused error // Events.Guard refused the host; nothing was applied
	Report  domain.HostReport
}

// Failed reports whether the host could not be reached, was refused, or a
// resource failed.
func (r HostResult) Failed() bool {
	return r.DialErr != nil || r.Refused != nil || r.Report.Failed()
}

// Events are optional callbacks fired while Execute runs, in order.
type Events struct {
	HostStart func(h nxyaml.Host)
	Resource  func(h nxyaml.Host, rr domain.ResourceReport) // each resource as it finishes
	HostDone  func(r HostResult)
	// Guard, when set, is asked in Apply mode right after connecting to a
	// host; an error refuses the host before anything is applied.
	Guard func(ctx context.Context, h nxyaml.Host, t ports.Transport) error
}

// Execute plans or applies states[i] on hosts[i], one host after another. A
// host that cannot be reached is reported and the run continues.
func Execute(ctx context.Context, mode Mode, hosts []nxyaml.Host, states [][]ports.Resource, dial Dialer, ev Events) []HostResult {
	return ExecuteParallel(ctx, mode, hosts, states, dial, ev, 1)
}

// ExecuteParallel is Execute with up to n hosts running at once (n <= 1: one
// after another). The events of one host fire in their order and never at the
// same time as another event; the results keep the order of hosts.
func ExecuteParallel(ctx context.Context, mode Mode, hosts []nxyaml.Host, states [][]ports.Resource, dial Dialer, ev Events, n int) []HostResult {
	results := make([]HostResult, len(hosts))
	if n <= 1 {
		for i, h := range hosts {
			results[i] = runHost(ctx, mode, h, states[i], dial, ev)
		}
		return results
	}
	ev = ev.serialized()
	slots := make(chan struct{}, n)
	var wg sync.WaitGroup
	for i, h := range hosts {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			results[i] = runHost(ctx, mode, h, states[i], dial, ev)
		}()
	}
	wg.Wait()
	return results
}

// runHost plans or applies state on h and fires its events.
func runHost(ctx context.Context, mode Mode, h nxyaml.Host, state []ports.Resource, dial Dialer, ev Events) HostResult {
	if ev.HostStart != nil {
		ev.HostStart(h)
	}
	r := HostResult{Host: h}
	t, err := dial(ctx, h)
	if err != nil {
		r.DialErr = err
	} else if mode == Apply && ev.Guard != nil {
		r.Refused = ev.Guard(ctx, h, t)
	}
	if err == nil && r.Refused == nil {
		var notify func(domain.ResourceReport)
		if ev.Resource != nil {
			notify = func(rr domain.ResourceReport) { ev.Resource(h, rr) }
		}
		if mode == Apply {
			r.Report = engine.ApplyNotify(ctx, h.Name, t, state, notify)
		} else {
			r.Report = engine.PlanNotify(ctx, h.Name, t, state, notify)
		}
	}
	if err == nil {
		t.Close()
	}
	if ev.HostDone != nil {
		ev.HostDone(r)
	}
	return r
}

// serialized wraps the callbacks of ev so no two of them run at once.
func (ev Events) serialized() Events {
	var mu sync.Mutex
	out := Events{}
	if f := ev.HostStart; f != nil {
		out.HostStart = func(h nxyaml.Host) { mu.Lock(); defer mu.Unlock(); f(h) }
	}
	if f := ev.Resource; f != nil {
		out.Resource = func(h nxyaml.Host, rr domain.ResourceReport) { mu.Lock(); defer mu.Unlock(); f(h, rr) }
	}
	if f := ev.HostDone; f != nil {
		out.HostDone = func(r HostResult) { mu.Lock(); defer mu.Unlock(); f(r) }
	}
	out.Guard = ev.Guard // asks the host, never prints: runs at the same time
	return out
}

// ResolveAgeKey picks the age key: the flag, then NXGANS_AGE_KEY_FILE, then
// ~/.config/nxgans/age.key when it exists. Empty means no key.
func ResolveAgeKey(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if env := os.Getenv("NXGANS_AGE_KEY_FILE"); env != "" {
		return env
	}
	if p := DefaultAgeKey(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// DefaultAgeKey is ~/.config/nxgans/age.key, or empty without a home directory.
func DefaultAgeKey() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "nxgans", "age.key")
}
