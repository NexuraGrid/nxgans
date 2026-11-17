package tui_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/tui"
)

// editorModel returns a model whose editor replaces the edited file with
// each of contents in turn, one per edit.
func editorModel(t *testing.T, contents ...string) (tea.Model, string, *[]string) {
	t.Helper()
	o := options(t)
	cfg := config(t, o, func(context.Context, nxyaml.Host) (ports.Transport, error) { return pendingFake("juan"), nil })
	var edited []string
	cfg.Exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		path := c.Args[len(c.Args)-1]
		edited = append(edited, path)
		next := contents[0]
		contents = contents[1:]
		return func() tea.Msg { return done(os.WriteFile(path, []byte(next), 0o600)) }
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m, o.Inventory, &edited
}

func TestEditValidInventoryIsSavedAndReloaded(t *testing.T) {
	added := inventory + "  - name: cache1\n    address: 10.0.0.7\n"
	m, inv, edited := editorModel(t, added)

	m = press(t, m, "e")

	if got, _ := os.ReadFile(inv); string(got) != added {
		t.Fatalf("inventory = %q", got)
	}
	if v := view(m); !strings.Contains(v, "Host cache1 (10.0.0.7)") || !strings.Contains(v, "All hosts (3)") || !strings.Contains(v, "Inventory saved and reloaded.") {
		t.Fatalf("view:\n%s", v)
	}
	if (*edited)[0] == inv || filepath.Dir((*edited)[0]) != filepath.Dir(inv) {
		t.Fatalf("must edit a copy next to the inventory, edited %s", (*edited)[0])
	}
	if info, _ := os.Stat(inv); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, want the original 0640", info.Mode().Perm())
	}
	assertNoEditCopies(t, inv)
}

func TestEditInvalidInventoryKeepsTheFileAndOffersToEditAgain(t *testing.T) {
	broken := "hosts:\n  - name: web1\n"
	m, inv, edited := editorModel(t, broken, inventory+"  - name: cache1\n    address: 10.0.0.7\n")

	m = press(t, m, "e")

	if got, _ := os.ReadFile(inv); string(got) != inventory {
		t.Fatalf("invalid edit must leave the inventory untouched, got %q", got)
	}
	v := view(m)
	if !strings.Contains(v, inv+": host #1 needs name and address") || !strings.Contains(v, "e edit again") {
		t.Fatalf("view:\n%s", v)
	}

	m = press(t, m, "e")

	if len(*edited) != 2 || (*edited)[0] != (*edited)[1] {
		t.Fatalf("edit again must reopen the same copy with the user's changes: %v", *edited)
	}
	if v := view(m); !strings.Contains(v, "Host cache1 (10.0.0.7)") {
		t.Fatalf("view:\n%s", v)
	}
	assertNoEditCopies(t, inv)
}

func TestEditInvalidInventoryCanBeDiscarded(t *testing.T) {
	m, inv, _ := editorModel(t, "hosts: [")

	m = press(t, m, "e", "esc")

	if got, _ := os.ReadFile(inv); string(got) != inventory {
		t.Fatalf("inventory = %q", got)
	}
	if v := view(m); !strings.Contains(v, "Changes discarded.") || !strings.Contains(v, "All hosts (2)") {
		t.Fatalf("view:\n%s", v)
	}
	assertNoEditCopies(t, inv)
}

func TestEditWithoutChangesLeavesTheInventory(t *testing.T) {
	m, inv, _ := editorModel(t, inventory)

	m = press(t, m, "e")

	if v := view(m); !strings.Contains(v, "No changes; inventory left as is.") {
		t.Fatalf("view:\n%s", v)
	}
	assertNoEditCopies(t, inv)
}

func TestEditorFailureLeavesTheInventory(t *testing.T) {
	o := options(t)
	cfg := config(t, o, nil)
	cfg.Exec = func(_ *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		return func() tea.Msg { return done(os.ErrPermission) }
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	mm := press(t, m, "e")

	if v := view(mm); !strings.Contains(v, "error: editor: permission denied; inventory was not changed") {
		t.Fatalf("view:\n%s", v)
	}
	if got, _ := os.ReadFile(o.Inventory); string(got) != inventory {
		t.Fatalf("inventory = %q", got)
	}
	assertNoEditCopies(t, o.Inventory)
}

func TestEditorCommandUsesVisualThenEditorThenVi(t *testing.T) {
	tests := []struct{ visual, editor, want string }{
		{"code --wait", "nano", "exec code --wait"},
		{"", "nano", "exec nano"},
		{"", "", "exec vi"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Setenv("VISUAL", tt.visual)
			t.Setenv("EDITOR", tt.editor)
			c := tui.EditorCommand("/x/inventory.yaml")
			if c.Args[0] != "sh" || !strings.HasPrefix(c.Args[2], tt.want+" ") || c.Args[len(c.Args)-1] != "/x/inventory.yaml" {
				t.Fatalf("args = %q", c.Args)
			}
		})
	}
}

func assertNoEditCopies(t *testing.T, inv string) {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Dir(inv))
	for _, e := range entries {
		if strings.Contains(e.Name(), "nxgans-edit") {
			t.Fatalf("edit copy left behind: %s", e.Name())
		}
	}
}

func TestEditRejectedByFullReloadKeepsTheFile(t *testing.T) {
	o := options(t)
	cfg := config(t, o, nil)
	load := cfg.Load
	cfg.Load = func(inventory string) (*app.Session, error) {
		if inventory != o.Inventory {
			return nil, errors.New(inventory + ": state needs a host var")
		}
		return load(inventory)
	}
	cfg.Exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		path := c.Args[len(c.Args)-1]
		return func() tea.Msg {
			return done(os.WriteFile(path, []byte(inventory+"  - name: cache1\n    address: 10.0.0.7\n"), 0o600))
		}
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	mm := press(t, m, "e")

	if got, _ := os.ReadFile(o.Inventory); string(got) != inventory {
		t.Fatalf("a failed reload must leave the inventory untouched, got %q", got)
	}
	if v := view(mm); !strings.Contains(v, o.Inventory+": state needs a host var") || !strings.Contains(v, "e edit again") {
		t.Fatalf("view:\n%s", v)
	}
}

func TestEditorFailureOnReeditKeepsThePendingChanges(t *testing.T) {
	o := options(t)
	cfg := config(t, o, nil)
	var edited []string
	cfg.Exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		path := c.Args[len(c.Args)-1]
		edited = append(edited, path)
		if len(edited) == 2 {
			return func() tea.Msg { return done(errors.New("exit status 1")) }
		}
		return func() tea.Msg { return done(os.WriteFile(path, []byte("hosts:\n  - name: web1\n"), 0o600)) }
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	mm := press(t, m, "e", "e")

	if got, err := os.ReadFile(edited[0]); err != nil || string(got) != "hosts:\n  - name: web1\n" {
		t.Fatalf("pending copy must survive the editor failure: %q %v", got, err)
	}
	v := view(mm)
	if !strings.Contains(v, "error: editor: exit status 1; your changes are kept") || !strings.Contains(v, "e edit again") {
		t.Fatalf("view:\n%s", v)
	}
	mm = press(t, mm, "esc")
	assertNoEditCopies(t, o.Inventory)
}
