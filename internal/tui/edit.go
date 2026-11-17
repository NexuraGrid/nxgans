package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type editDoneMsg struct{ err error }

// EditorCommand opens path with $VISUAL, then $EDITOR, then vi. Like git, the
// command runs through sh, so it may include arguments ("code --wait").
func EditorCommand(path string) *exec.Cmd {
	editor := os.Getenv("VISUAL")
	if strings.TrimSpace(editor) == "" {
		editor = os.Getenv("EDITOR")
	}
	if strings.TrimSpace(editor) == "" {
		editor = "vi"
	}
	return exec.Command("sh", "-c", "exec "+editor+` "$@"`, "sh", path)
}

// edit opens a copy of the inventory next to it, so relative paths resolve
// the same way. An earlier invalid copy is reopened with the user's changes.
func (m *Model) edit() tea.Cmd {
	if m.editCopy == "" {
		if err := checkLinks(m.cfg.Inventory); err != nil {
			m.notice = "error: " + err.Error()
			return nil
		}
		orig, err := os.ReadFile(m.cfg.Inventory)
		if err != nil {
			m.notice = "error: " + err.Error()
			return nil
		}
		copyPath, err := writeTemp(filepath.Dir(m.cfg.Inventory), filepath.Base(m.cfg.Inventory), orig)
		if err == nil {
			// Check before the user edits that the saved file can keep the owner.
			if err = keepOwner(copyPath, m.cfg.Inventory); err != nil {
				os.Remove(copyPath)
			}
		}
		if err != nil {
			m.notice = "error: " + err.Error()
			return nil
		}
		m.editCopy = copyPath
	}
	return m.cfg.Exec(EditorCommand(m.editCopy), func(err error) tea.Msg { return editDoneMsg{err} })
}

// editDone loads a session from the edited copy and, when that works and the
// copy changed, replaces the inventory with it. The check is the same full
// load the session uses, so a saved inventory always reloads.
func (m *Model) editDone(editorErr error) {
	m.notice = ""
	if editorErr != nil {
		if m.editErr != "" { // fixing an invalid edit: keep the user's work
			m.notice = fmt.Sprintf("error: editor: %v; your changes are kept", editorErr)
			return
		}
		m.discardEdit()
		m.screen, m.notice = targetsScreen, fmt.Sprintf("error: editor: %v; inventory was not changed", editorErr)
		return
	}
	edited, err := os.ReadFile(m.editCopy)
	orig, oerr := os.ReadFile(m.cfg.Inventory)
	if err == nil {
		err = oerr
	}
	if err != nil {
		m.discardEdit()
		m.screen, m.notice = targetsScreen, "error: "+err.Error()
		return
	}
	if bytes.Equal(edited, orig) {
		m.discardEdit()
		m.screen, m.notice = targetsScreen, "No changes; inventory left as is."
		return
	}
	s, err := m.cfg.Load(m.editCopy)
	if err != nil {
		m.screen, m.editErr = editErrorScreen, strings.ReplaceAll(err.Error(), m.editCopy, m.cfg.Inventory)
		return
	}
	if err := m.replaceInventory(); err != nil {
		m.discardEdit()
		m.screen, m.notice = targetsScreen, "error: "+err.Error()+"; inventory was not changed"
		return
	}
	m.screen, m.editErr = targetsScreen, ""
	m.session, m.targets, m.cursor = s, targetsOf(s.Hosts), 0
	m.notice = "Inventory saved and reloaded."
}

// replaceInventory saves the edited copy over the inventory. A symlink is
// followed, so the link stays and its target gets the changes. The new file is
// written next to the real file and renamed over it, keeping its mode, owner
// and group; an inventory with hard links is refused.
func (m *Model) replaceInventory() error {
	real, err := filepath.EvalSymlinks(m.cfg.Inventory)
	if err != nil {
		return err
	}
	if err := checkLinks(m.cfg.Inventory); err != nil {
		return err
	}
	info, err := os.Stat(real)
	if err != nil {
		return err
	}
	edited, err := os.ReadFile(m.editCopy)
	if err != nil {
		return err
	}
	tmp, err := writeTemp(filepath.Dir(real), filepath.Base(real), edited)
	if err != nil {
		return err
	}
	err = os.Chmod(tmp, info.Mode().Perm())
	if err == nil {
		err = keepOwner(tmp, real)
	}
	if err == nil {
		err = os.Rename(tmp, real)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	os.Remove(m.editCopy)
	m.editCopy = ""
	return nil
}

// checkLinks refuses an inventory with hard links: replacing it would leave
// the other names with the old content.
func checkLinks(inv string) error {
	info, err := os.Stat(inv)
	if err != nil {
		return err
	}
	if n := hardLinks(info); n > 1 {
		return fmt.Errorf("%s has %d hard links; saving from the terminal UI would split them, edit it outside nxgans", inv, n)
	}
	return nil
}

// writeTemp writes data to a new hidden file in dir and syncs it.
func writeTemp(dir, base string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".nxgans-edit-*-"+base)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// discardEdit removes a pending edit copy, if any.
func (m *Model) discardEdit() {
	if m.editCopy != "" {
		os.Remove(m.editCopy)
		m.editCopy, m.editErr = "", ""
	}
}
