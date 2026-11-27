// Package tui is an optional terminal user interface for nxgans: pick hosts,
// review a plan and apply it with live progress. It drives the same
// application service as the CLI and never replaces it.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// ErrApplyFailed is returned by Run when an apply of the session failed on a
// host or resource, or was interrupted.
var ErrApplyFailed = errors.New("an apply failed or was interrupted")

// Config wires the interface to its files and transports.
type Config struct {
	Inventory string // inventory file, edited in place
	// Load opens a session from the given inventory file and the configured
	// state and secrets: the inventory at start, an edited copy to check it.
	Load func(inventory string) (*app.Session, error)
	Dial app.Dialer
	// Guard is asked before applying to a host (see app.Events.Guard).
	Guard func(ctx context.Context, h nxyaml.Host, t ports.Transport) error
	// Exec runs the editor; tea.ExecProcess when nil. Replaced in tests.
	Exec func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

// Run starts the interface on the terminal and returns when the user quits.
func Run(ctx context.Context, cfg Config) error {
	m, err := New(ctx, cfg)
	if err != nil {
		return err
	}
	defer m.discardEdit()
	_, err = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	m.stopRun()
	if err == nil && m.ApplyFailed() {
		err = ErrApplyFailed
	}
	return err
}

type screen int

const (
	targetsScreen screen = iota
	editErrorScreen
	runningScreen
	reviewScreen
	confirmScreen
	doneScreen
)

// target is one entry of the host picker: all hosts, a group or one host.
type target struct {
	label       string
	host, group string
}

// Model is the Bubble Tea model of the interface.
type Model struct {
	ctx     context.Context
	cfg     Config
	session *app.Session
	dial    app.Dialer

	editCopy string // pending edit of the inventory, kept while it is invalid
	editErr  string

	screen  screen
	targets []target
	cursor  int
	notice  string // one-line message under the current screen

	mode     app.Mode
	hosts    []nxyaml.Host
	states   [][]ports.Resource
	progress []string // lines shown while a run is in progress
	results  []app.HostResult
	events   chan tea.Msg
	cancel   context.CancelFunc // stops the run in progress
	stopping bool               // ctrl+c pressed once during an apply

	applyFailed bool

	height int // terminal rows; 0 until the first WindowSizeMsg
	offset int // first visible line of a long report
}

// New loads the session and builds the model.
func New(ctx context.Context, cfg Config) (*Model, error) {
	if cfg.Exec == nil {
		cfg.Exec = tea.ExecProcess
	}
	s, err := cfg.Load(cfg.Inventory)
	if err != nil {
		return nil, err
	}
	m := &Model{ctx: ctx, cfg: cfg, session: s, dial: cfg.Dial}
	m.targets = targetsOf(s.Hosts)
	return m, nil
}

func targetsOf(hosts []nxyaml.Host) []target {
	ts := []target{{label: fmt.Sprintf("All hosts (%d)", len(hosts))}}
	members := map[string]int{}
	for _, h := range hosts {
		for _, g := range h.Groups {
			members[g]++
		}
	}
	groups := make([]string, 0, len(members))
	for g := range members {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	for _, g := range groups {
		ts = append(ts, target{label: fmt.Sprintf("Group %s (%s)", g, plural(members[g], "host")), group: g})
	}
	for _, h := range hosts {
		ts = append(ts, target{label: fmt.Sprintf("Host %s (%s)", h.Name, h.Address), host: h.Name})
	}
	return ts
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// Messages sent by a running plan or apply.
type (
	hostStartMsg struct{ host nxyaml.Host }
	resourceMsg  struct {
		host nxyaml.Host
		rr   domain.ResourceReport
	}
	runDoneMsg struct{ results []app.HostResult }
)

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.height = msg.Height
		return m, nil
	case hostStartMsg:
		m.progress = append(m.progress, fmt.Sprintf("== %s (%s)", msg.host.Name, msg.host.Address))
		return m, wait(m.events)
	case resourceMsg:
		m.progress = append(m.progress, "  "+progressLine(msg.rr, m.mode))
		return m, wait(m.events)
	case editDoneMsg:
		m.editDone(msg.err)
		return m, nil
	case runDoneMsg:
		m.stopRun()
		m.results, m.events, m.offset, m.stopping, m.notice = msg.results, nil, 0, false, ""
		if m.mode == app.Apply {
			for _, r := range msg.results {
				m.applyFailed = m.applyFailed || r.Failed()
			}
			m.screen = doneScreen
		} else {
			m.screen = reviewScreen
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.key(msg.String())
	}
	return m, nil
}

func (m *Model) key(k string) (tea.Model, tea.Cmd) {
	if k == "ctrl+c" {
		// Stopping an apply midway can leave a host half-changed: ask first.
		if m.screen == runningScreen && m.mode == app.Apply && !m.stopping {
			m.stopping = true
			m.notice = "An apply is running. Press ctrl+c again to stop it; changes in progress may be left half-done."
			return m, nil
		}
		if m.screen == runningScreen && m.mode == app.Apply {
			m.applyFailed = true
		}
		m.stopRun()
		return m, tea.Quit
	}
	switch m.screen {
	case targetsScreen:
		switch k {
		case "q":
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.targets)-1 {
				m.cursor++
			}
		case "enter":
			return m, m.plan()
		case "e":
			return m, m.edit()
		}
	case editErrorScreen:
		switch k {
		case "e":
			return m, m.edit()
		case "esc", "d":
			m.discardEdit()
			m.screen, m.notice = targetsScreen, "Changes discarded."
		case "q":
			return m, tea.Quit
		}
	case reviewScreen:
		switch k {
		case "q":
			return m, tea.Quit
		case "esc", "b":
			m.back()
		case "a":
			if pendingChanges(m.results) == 0 {
				m.notice = "Nothing to apply."
			} else {
				m.screen, m.notice = confirmScreen, ""
			}
		case "up", "k", "down", "j":
			m.scroll(k)
		}
	case confirmScreen:
		if k == "y" || k == "Y" {
			return m, m.run(app.Apply)
		}
		m.screen = reviewScreen
	case doneScreen:
		switch k {
		case "q":
			return m, tea.Quit
		case "esc", "b", "enter":
			m.back()
		case "up", "k", "down", "j":
			m.scroll(k)
		}
	}
	return m, nil
}

func (m *Model) back() {
	m.screen, m.notice, m.results, m.offset = targetsScreen, "", nil, 0
}

func (m *Model) scroll(k string) {
	if k == "up" || k == "k" {
		if m.offset > 0 {
			m.offset--
		}
		return
	}
	m.offset++ // clamped when rendering
}

// plan renders the selected hosts and starts a plan; a rendering error is
// shown on the target list and nothing connects.
func (m *Model) plan() tea.Cmd {
	t := m.targets[m.cursor]
	hosts, err := app.SelectHosts(m.session.Hosts, t.host, t.group)
	if err == nil {
		m.states, err = m.session.Render(hosts)
	}
	if err != nil {
		m.notice = "error: " + err.Error()
		return nil
	}
	m.hosts, m.notice = hosts, ""
	return m.run(app.Plan)
}

func (m *Model) run(mode app.Mode) tea.Cmd {
	m.mode, m.screen, m.progress = mode, runningScreen, nil
	ch := make(chan tea.Msg, 16)
	m.events = ch
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	hosts, states, dial := m.hosts, m.states, m.dial
	// Sends give up once the run is cancelled, so nothing blocks after quit.
	send := func(msg tea.Msg) {
		select {
		case ch <- msg:
		case <-ctx.Done():
		}
	}
	go func() {
		results := app.Execute(ctx, mode, hosts, states, dial, app.Events{
			HostStart: func(h nxyaml.Host) { send(hostStartMsg{h}) },
			Resource:  func(h nxyaml.Host, rr domain.ResourceReport) { send(resourceMsg{h, rr}) },
			Guard:     m.cfg.Guard,
		})
		send(runDoneMsg{results})
	}()
	return wait(ch)
}

// stopRun cancels the run in progress, if any.
func (m *Model) stopRun() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// ApplyFailed reports whether an apply of this session failed or was
// interrupted.
func (m *Model) ApplyFailed() bool { return m.applyFailed }

func wait(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

func pendingChanges(results []app.HostResult) int {
	n := 0
	for _, r := range results {
		for _, rr := range r.Report.Resources {
			if rr.Err == nil {
				n += len(rr.Changes)
			}
		}
	}
	return n
}

func hostsWithChanges(results []app.HostResult) int {
	n := 0
	for _, r := range results {
		for _, rr := range r.Report.Resources {
			if rr.Err == nil && len(rr.Changes) > 0 {
				n++
				break
			}
		}
	}
	return n
}

var (
	titleStyle  = lipgloss.NewStyle().Bold(true)
	cursorStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	changeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	helpStyle   = lipgloss.NewStyle().Faint(true)
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	var b strings.Builder
	switch m.screen {
	case targetsScreen:
		b.WriteString(titleStyle.Render("nxgans: choose where to run a plan") + "\n\n")
		for i, t := range m.targets {
			if i == m.cursor {
				b.WriteString(cursorStyle.Render("> "+t.label) + "\n")
			} else {
				b.WriteString("  " + t.label + "\n")
			}
		}
		m.footer(&b, "↑/↓ move · enter plan · e edit inventory · q quit")
	case editErrorScreen:
		b.WriteString(titleStyle.Render("The edited inventory is not valid") + "\n\n")
		b.WriteString(errStyle.Render(m.editErr) + "\n\n")
		b.WriteString("Your inventory file was not changed.\n")
		m.footer(&b, "e edit again · esc discard changes · q quit")
	case runningScreen:
		verb := "Planning"
		if m.mode == app.Apply {
			verb = "Applying"
		}
		b.WriteString(titleStyle.Render(verb+"...") + "\n\n")
		for _, l := range m.progress {
			b.WriteString(l + "\n")
		}
		help := "ctrl+c quit"
		if m.mode == app.Apply {
			help = "ctrl+c stop"
		}
		m.footer(&b, help)
	case reviewScreen:
		b.WriteString(titleStyle.Render("Plan") + "\n\n")
		b.WriteString(m.visible(reportLines(m.results, app.Plan)))
		m.footer(&b, "a apply · ↑/↓ scroll · esc back · q quit")
	case confirmScreen:
		b.WriteString(titleStyle.Render("Plan") + "\n\n")
		b.WriteString(m.visible(reportLines(m.results, app.Plan)))
		b.WriteString("\n" + changeStyle.Render(fmt.Sprintf("Apply %d change(s) to %d host(s)? [y/N]",
			pendingChanges(m.results), hostsWithChanges(m.results))) + "\n")
	case doneScreen:
		b.WriteString(titleStyle.Render("Apply finished") + "\n\n")
		b.WriteString(m.visible(reportLines(m.results, app.Apply)))
		m.footer(&b, "↑/↓ scroll · esc back · q quit")
	}
	v := tea.NewView(b.String())
	v.AltScreen = true
	return v
}

func (m *Model) footer(b *strings.Builder, help string) {
	if m.notice != "" {
		b.WriteString("\n" + m.notice + "\n")
	}
	b.WriteString("\n" + helpStyle.Render(help) + "\n")
}

// visible returns the lines that fit the terminal, from the scroll offset.
func (m *Model) visible(lines []string) string {
	room := len(lines)
	if m.height > 0 {
		room = max(m.height-6, 1) // title, blank lines, notice and help
	}
	if m.offset > len(lines)-room {
		m.offset = max(len(lines)-room, 0)
	}
	end := min(m.offset+room, len(lines))
	return strings.Join(lines[m.offset:end], "\n") + "\n"
}

func progressLine(rr domain.ResourceReport, mode app.Mode) string {
	switch {
	case rr.Err != nil:
		return errStyle.Render("! " + rr.Resource)
	case len(rr.Changes) == 0:
		return okStyle.Render("✓ " + rr.Resource)
	case mode == app.Apply:
		return okStyle.Render(fmt.Sprintf("✓ %s (%s applied)", rr.Resource, plural(len(rr.Changes), "change")))
	default:
		return changeStyle.Render(fmt.Sprintf("~ %s (%s)", rr.Resource, plural(len(rr.Changes), "change")))
	}
}

// reportLines renders host results the way the CLI prints them.
func reportLines(results []app.HostResult, mode app.Mode) []string {
	var lines []string
	for _, r := range results {
		lines = append(lines, titleStyle.Render(fmt.Sprintf("== %s (%s)", r.Host.Name, r.Host.Address)))
		if r.DialErr != nil {
			lines = append(lines, errStyle.Render(fmt.Sprintf("  ! connection failed: %v", r.DialErr)))
			continue
		}
		if r.Refused != nil {
			lines = append(lines, errStyle.Render(fmt.Sprintf("  ! %v", r.Refused)))
			continue
		}
		n, failed := 0, 0
		for _, rr := range r.Report.Resources {
			if rr.Err != nil {
				failed++
				lines = append(lines, errStyle.Render(fmt.Sprintf("  ! %s: %s", rr.Resource, strings.TrimPrefix(rr.Err.Error(), rr.Resource+": "))))
				if mode == app.Apply {
					continue // its changes were not applied
				}
			}
			for _, c := range rr.Changes {
				n++
				lines = append(lines, changeStyle.Render(fmt.Sprintf("  ~ %s: %s", rr.Resource, c.Summary)))
			}
		}
		verb := "pending"
		if mode == app.Apply {
			verb = "applied"
		}
		var summary string
		switch {
		case n == 0 && failed == 0:
			summary = okStyle.Render(r.Host.Name + ": no changes")
		case failed > 0:
			summary = errStyle.Render(fmt.Sprintf("%s: %d change(s) %s, %d resource(s) failed", r.Host.Name, n, verb, failed))
		default:
			summary = okStyle.Render(fmt.Sprintf("%s: %d change(s) %s", r.Host.Name, n, verb))
		}
		lines = append(lines, summary)
	}
	return lines
}
