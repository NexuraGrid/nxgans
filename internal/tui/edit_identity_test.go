//go:build unix

package tui_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/NexuraGrid/nxgans/internal/tui"
)

const addedHost = inventory + "  - name: cache1\n    address: 10.0.0.7\n"

// identityModel returns a model for inventory inv whose editor writes
// addedHost, and the paths it was asked to edit.
func identityModel(t *testing.T, inv, state string) (tea.Model, *[]string) {
	t.Helper()
	o := options(t)
	o.Inventory, o.State = inv, state
	cfg := config(t, o, nil)
	var edited []string
	cfg.Exec = func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		path := c.Args[len(c.Args)-1]
		edited = append(edited, path)
		return func() tea.Msg { return done(os.WriteFile(path, []byte(addedHost), 0o600)) }
	}
	m, err := tui.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return m, &edited
}

func TestEditThroughSymlinkUpdatesTheTargetAndKeepsTheLink(t *testing.T) {
	o := options(t)
	realDir := t.TempDir()
	target := filepath.Join(realDir, "inventory.yaml")
	if err := os.WriteFile(target, []byte(inventory), 0o640); err != nil {
		t.Fatal(err)
	}
	os.Remove(o.Inventory)
	if err := os.Symlink(target, o.Inventory); err != nil {
		t.Fatal(err)
	}
	m, _ := identityModel(t, o.Inventory, o.State)

	m = press(t, m, "e")

	if info, err := os.Lstat(o.Inventory); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the inventory must stay a symlink: %v %v", info, err)
	}
	if got, _ := os.ReadFile(target); string(got) != addedHost {
		t.Fatalf("symlink target = %q", got)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0o640 {
		t.Fatalf("target mode = %v, want 0640", info.Mode().Perm())
	}
	if v := view(m); !strings.Contains(v, "Inventory saved and reloaded.") {
		t.Fatalf("view:\n%s", v)
	}
	assertNoEditCopies(t, o.Inventory)
	assertNoEditCopies(t, target)
}

func TestEditRefusesAnInventoryWithHardLinks(t *testing.T) {
	o := options(t)
	other := filepath.Join(filepath.Dir(o.Inventory), "other.yaml")
	if err := os.Link(o.Inventory, other); err != nil {
		t.Fatal(err)
	}
	m, edited := identityModel(t, o.Inventory, o.State)

	m = press(t, m, "e")

	if len(*edited) != 0 {
		t.Fatalf("the editor must not open: %v", *edited)
	}
	want := "error: " + o.Inventory + " has 2 hard links; saving from the terminal UI would split them, edit it outside nxgans"
	if v := view(m); !strings.Contains(v, want) {
		t.Fatalf("view:\n%s\nwant %q", v, want)
	}
	for _, p := range []string{o.Inventory, other} {
		if got, _ := os.ReadFile(p); string(got) != inventory {
			t.Fatalf("%s = %q", p, got)
		}
	}
	assertNoEditCopies(t, o.Inventory)
}

// otherOwner reports uid/gid 4242 for inv and the real owner for any other file.
func otherOwner(inv string) func(string) (int, int, error) {
	return func(p string) (int, int, error) {
		if p == inv {
			return 4242, 4243, nil
		}
		info, err := os.Stat(p)
		if err != nil {
			return 0, 0, err
		}
		st := info.Sys().(*syscall.Stat_t)
		return int(st.Uid), int(st.Gid), nil
	}
}

func TestEditKeepsTheInventoryOwner(t *testing.T) {
	o := options(t)
	type call struct {
		path     string
		uid, gid int
	}
	var calls []call
	defer tui.SetOwnership(otherOwner(o.Inventory), func(p string, uid, gid int) error {
		calls = append(calls, call{p, uid, gid})
		return nil
	})()
	m, _ := identityModel(t, o.Inventory, o.State)

	m = press(t, m, "e")

	if got, _ := os.ReadFile(o.Inventory); string(got) != addedHost {
		t.Fatalf("inventory = %q", got)
	}
	if len(calls) == 0 {
		t.Fatal("the saved file must get the inventory's owner")
	}
	for _, c := range calls {
		if c.uid != 4242 || c.gid != 4243 || c.path == o.Inventory {
			t.Fatalf("chown %+v, want a copy chowned to 4242:4243", c)
		}
	}
	assertNoEditCopies(t, o.Inventory)
}

func TestEditRefusesWhenTheOwnerCannotBeKept(t *testing.T) {
	o := options(t)
	defer tui.SetOwnership(otherOwner(o.Inventory), func(string, int, int) error {
		return syscall.EPERM
	})()
	m, edited := identityModel(t, o.Inventory, o.State)

	m = press(t, m, "e")

	if len(*edited) != 0 {
		t.Fatalf("the editor must not open: %v", *edited)
	}
	want := "error: cannot keep the owner (uid 4242, gid 4243) of " + o.Inventory + ": operation not permitted"
	if v := view(m); !strings.Contains(v, want) {
		t.Fatalf("view:\n%s\nwant %q", v, want)
	}
	if got, _ := os.ReadFile(o.Inventory); string(got) != inventory {
		t.Fatalf("inventory = %q", got)
	}
	assertNoEditCopies(t, o.Inventory)
}

func TestEditKeepsTheOwnerWhenRunAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to chown")
	}
	o := options(t)
	if err := os.Chown(o.Inventory, 4242, 4243); err != nil {
		t.Fatal(err)
	}
	m, _ := identityModel(t, o.Inventory, o.State)

	press(t, m, "e")

	info, err := os.Stat(o.Inventory)
	if err != nil {
		t.Fatal(err)
	}
	if st := info.Sys().(*syscall.Stat_t); st.Uid != 4242 || st.Gid != 4243 {
		t.Fatalf("owner = %d:%d, want 4242:4243", st.Uid, st.Gid)
	}
}
