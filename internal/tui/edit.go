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
		orig, err := os.ReadFile(m.cfg.Inventory)
		if err != nil {
			m.notice = "error: " + err.Error()
			return nil
		}
		f, err := os.CreateTemp(filepath.Dir(m.cfg.Inventory), ".nxgans-edit-*-"+filepath.Base(m.cfg.Inventory))
		if err == nil {
			_, err = f.Write(orig)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			if f != nil {
				os.Remove(f.Name())
			}
			m.notice = "error: " + err.Error()
			return nil
		}
		m.editCopy = f.Name()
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

// replaceInventory renames the copy over the inventory, keeping its mode.
func (m *Model) replaceInventory() error {
	info, err := os.Stat(m.cfg.Inventory)
	if err != nil {
		return err
	}
	if err := os.Chmod(m.editCopy, info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Rename(m.editCopy, m.cfg.Inventory); err != nil {
		return err
	}
	m.editCopy = ""
	return nil
}

// discardEdit removes a pending edit copy, if any.
func (m *Model) discardEdit() {
	if m.editCopy != "" {
		os.Remove(m.editCopy)
		m.editCopy, m.editErr = "", ""
	}
}
