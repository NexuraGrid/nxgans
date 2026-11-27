package tui_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
	"github.com/NexuraGrid/nxgans/internal/tui"
)

const (
	statEnv     = "stat -c '%f:%U:%G:%a' -- '/var/www/app/.env'"
	statParents = "stat -c '%U:%G:%a:%n' -- '/' '/var' '/var/www' '/var/www/app'"
	safeParents = "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n"
	chown       = "chown -h 'root' -- '/var/www/app/.env'"
)

const inventory = "groups:\n  web: {}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n    groups: [web]\n  - name: db1\n    address: 10.0.0.6\n"

func options(t *testing.T) app.Options {
	t.Helper()
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	st := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte(inventory), 0o640)
	os.WriteFile(st, []byte("files:\n  - path: /var/www/app/.env\n    owner: root\n    mode: \"0640\"\n"), 0o600)
	return app.Options{Inventory: inv, State: st}
}

func config(t *testing.T, o app.Options, dial app.Dialer) tui.Config {
	t.Helper()
	return tui.Config{
		Inventory: o.Inventory,
		Load: func(inventory string) (*app.Session, error) {
			o := o
			o.Inventory = inventory
			return app.Open(o)
		},
		Dial: dial,
	}
}

func pendingFake(owner string) *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:" + owner + ":" + owner + ":664\n"}).On(statParents, ports.Output{Stdout: safeParents}).
		On(chown, ports.Output{}).
		On("chmod 0640 -- '/var/www/app/.env'", ports.Output{})
}

func newModel(t *testing.T, fake *porttest.FakeTransport) tea.Model {
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if h.Name == "db1" {
			return nil, errors.New("refused")
		}
		return fake, nil
	}
	m, err := tui.New(context.Background(), config(t, options(t), dial))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// press sends a key and runs every resulting command to completion, the way
// the Bubble Tea runtime would.
func press(t *testing.T, m tea.Model, keys ...string) tea.Model {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		for cmd != nil {
			next := cmd()
			if next == nil {
				break
			}
			if _, quit := next.(tea.QuitMsg); quit {
				break
			}
			m, cmd = m.Update(next)
		}
	}
	return m
}

func view(m tea.Model) string { return m.View().Content }

func TestTargetsListAllHostsGroupsAndHosts(t *testing.T) {
	v := view(newModel(t, pendingFake("juan")))
	for _, want := range []string{"All hosts (2)", "Group web (1 host)", "Host web1 (10.0.0.5)", "Host db1 (10.0.0.6)"} {
		if !strings.Contains(v, want) {
			t.Fatalf("missing %q in:\n%s", want, v)
		}
	}
}

func TestPlanShowsChangesWithoutApplying(t *testing.T) {
	fake := pendingFake("juan")
	// targets: all, group web, host web1, host db1
	m := press(t, newModel(t, fake), "down", "down", "enter")

	v := view(m)
	if !strings.Contains(v, "~ file[/var/www/app/.env]: owner juan -> root") || !strings.Contains(v, "web1: 2 change(s) pending") {
		t.Fatalf("view:\n%s", v)
	}
	if len(fake.Ran) != 2 {
		t.Fatalf("plan must only inspect, ran %v", fake.Ran)
	}
}

func TestPlanReportsConnectionFailures(t *testing.T) {
	m := press(t, newModel(t, pendingFake("juan")), "enter") // all hosts

	v := view(m)
	if !strings.Contains(v, "web1: 2 change(s) pending") || !strings.Contains(v, "! connection failed: refused") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestApplyAsksForConfirmation(t *testing.T) {
	fake := pendingFake("juan")
	m := press(t, newModel(t, fake), "down", "down", "enter", "a")

	if v := view(m); !strings.Contains(v, "Apply 2 change(s) to 1 host(s)? [y/N]") {
		t.Fatalf("view:\n%s", v)
	}
	m = press(t, m, "n")
	if v := view(m); !strings.Contains(v, "web1: 2 change(s) pending") || len(fake.Ran) != 2 {
		t.Fatalf("declining must go back without applying; ran %v view:\n%s", fake.Ran, v)
	}
}

func TestApplyRunsAfterConfirmation(t *testing.T) {
	fake := pendingFake("juan")
	m := press(t, newModel(t, fake), "down", "down", "enter", "a", "y")

	if v := view(m); !strings.Contains(v, "web1: 2 change(s) applied") {
		t.Fatalf("view:\n%s", v)
	}
	ran := strings.Join(fake.Ran, "\n")
	if !strings.Contains(ran, chown) {
		t.Fatalf("apply did not run the changes: %v", fake.Ran)
	}
	m = press(t, m, "esc")
	if v := view(m); !strings.Contains(v, "All hosts (2)") {
		t.Fatalf("esc must return to the target list:\n%s", v)
	}
}

func TestApplyWithNothingPendingDoesNotAsk(t *testing.T) {
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a0:root:root:640\n"}).On(statParents, ports.Output{Stdout: safeParents})
	m := press(t, newModel(t, fake), "down", "down", "enter", "a")

	if v := view(m); !strings.Contains(v, "web1: no changes") || !strings.Contains(v, "Nothing to apply") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestQuitFromTargetList(t *testing.T) {
	_, cmd := newModel(t, pendingFake("juan")).Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd == nil {
		t.Fatal("q must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q must quit")
	}
}

func key(k string) tea.KeyPressMsg {
	if k == "ctrl+c" {
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: rune(k[0]), Text: k}
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestCtrlCDuringApplyAsksBeforeStopping(t *testing.T) {
	stopped := make(chan error, 1)
	dials := 0
	dial := func(ctx context.Context, h nxyaml.Host) (ports.Transport, error) {
		dials++
		if dials == 1 {
			return pendingFake("juan"), nil // the plan
		}
		<-ctx.Done() // the apply hangs until it is cancelled
		stopped <- ctx.Err()
		return nil, ctx.Err()
	}
	m := press(t, modelWithDial(t, dial), "down", "down", "enter", "a")
	m, _ = m.Update(key("y")) // start the apply without waiting for it

	m, cmd := m.Update(key("ctrl+c"))
	if isQuit(cmd) || !strings.Contains(view(m), "An apply is running. Press ctrl+c again to stop it") {
		t.Fatalf("first ctrl+c must only warn:\n%s", view(m))
	}
	select {
	case <-stopped:
		t.Fatal("first ctrl+c must not stop the apply")
	default:
	}

	_, cmd = m.Update(key("ctrl+c"))
	if !isQuit(cmd) {
		t.Fatal("second ctrl+c must quit")
	}
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatalf("the apply must be cancelled, got %v", err)
	}
	if !m.(*tui.Model).ApplyFailed() {
		t.Fatal("an interrupted apply counts as failed")
	}
}

func TestCtrlCDuringPlanQuitsAtOnce(t *testing.T) {
	m := modelWithDial(t, func(ctx context.Context, _ nxyaml.Host) (ports.Transport, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	mm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, cmd := mm.Update(key("ctrl+c")); !isQuit(cmd) {
		t.Fatal("ctrl+c during a plan must quit")
	}
}

func TestApplyFailedReportsFailedApplies(t *testing.T) {
	ok := press(t, newModel(t, pendingFake("juan")), "down", "down", "enter", "a", "y")
	if ok.(*tui.Model).ApplyFailed() {
		t.Fatal("successful apply reported as failed")
	}
	failing := pendingFake("juan").On(chown, ports.Output{ExitCode: 1, Stderr: "denied"})
	bad := press(t, newModel(t, failing), "down", "down", "enter", "a", "y")
	if !bad.(*tui.Model).ApplyFailed() {
		t.Fatalf("failed apply not reported:\n%s", view(bad))
	}
}

func modelWithDial(t *testing.T, dial app.Dialer) tea.Model {
	t.Helper()
	m, err := tui.New(context.Background(), config(t, options(t), dial))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// An apply leaves a host whose detached job runs to that job.
func TestApplyRefusesAHostWhoseJobRuns(t *testing.T) {
	fake := pendingFake("juan")
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) { return fake, nil }
	cfg := config(t, options(t), dial)
	cfg.Guard = func(_ context.Context, h nxyaml.Host, _ ports.Transport) error {
		return errors.New(h.Name + ": job 20261127T120000Z-cccccc is running (nxgans jobs status)")
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	planned := 0
	m2 := press(t, m, "down", "down", "enter")
	planned = len(fake.Ran)
	m2 = press(t, m2, "a", "y")
	if v := view(m2); !strings.Contains(v, "! web1: job 20261127T120000Z-cccccc is running (nxgans jobs status)") {
		t.Fatalf("view:\n%s", v)
	}
	if len(fake.Ran) != planned {
		t.Fatalf("apply ran commands on a refused host: %v", fake.Ran[planned:])
	}
}
