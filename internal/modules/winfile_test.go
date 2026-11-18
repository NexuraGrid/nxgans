package modules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// winFS answers the inspection script of Windows files and templates with
// inspect and records every script it is given.
type winFS struct {
	inspect ports.Output
	ran     []string
}

func (h *winFS) Run(_ context.Context, cmd string) (ports.Output, error) {
	h.ran = append(h.ran, cmd)
	if strings.Contains(cmd, "Get-Item -LiteralPath") {
		return h.inspect, nil
	}
	return ports.Output{ExitCode: 99, Stderr: "unexpected script"}, nil
}
func (h *winFS) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return h.Run(ctx, cmd)
}
func (h *winFS) Close() error { return nil }

func inspected(line string) *winFS { return &winFS{inspect: ports.Output{Stdout: line + "\r\n"}} }

const (
	adminsSID = "S-1-5-32-544"
	userSID   = "S-1-5-21-1-2-3-1001"
)

func TestWindowsPathNormalizes(t *testing.T) {
	for in, want := range map[string]string{
		`C:\app\config.ini`:   `C:\app\config.ini`,
		`c:/app/config.ini`:   `C:\app\config.ini`,
		`C:\app\\sub\`:        `C:\app\sub`,
		`D:\Program Files\X`:  `D:\Program Files\X`,
		`C:\app\.\config.ini`: `C:\app\config.ini`,
	} {
		got, err := modules.WindowsPath(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q err=%v, want %q", in, got, err, want)
		}
	}
}

func TestWindowsPathRefusesRelativeUNCAndDotDot(t *testing.T) {
	for _, in := range []string{`app\config.ini`, `\app\config.ini`, `\\server\share\x`, `C:app`, `C:\app\..\x`, `C:\`, `C:\a|b`, "C:\\a\nb", `/etc/hosts`} {
		if _, err := modules.WindowsPath(in); err == nil {
			t.Errorf("%q: want an error", in)
		}
	}
	_, err := modules.WindowsPath(`app\config.ini`)
	if err == nil || err.Error() != `path must be an absolute Windows path with a drive letter (for example C:\app\config.ini), got "app\\config.ini"` {
		t.Fatalf("err=%v", err)
	}
	_, err = modules.WindowsPath(`C:\app\..\x`)
	if err == nil || !strings.Contains(err.Error(), `must not contain ".."`) {
		t.Fatalf("err=%v", err)
	}
}

func TestWinFileOwnerChangeUsesTheSID(t *testing.T) {
	h := inspected("file|" + adminsSID + `|BUILTIN\Administradores|` + userSID + "||yes")

	changes, err := modules.WinFile{Path: `C:\app\config.ini`, Owner: "Usuario"}.Plan(context.Background(), h)

	if err != nil || len(changes) != 1 || changes[0].Resource != `file[C:\app\config.ini]` || changes[0].Summary != `owner BUILTIN\Administradores -> Usuario` {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if want := "icacls 'C:\\app\\config.ini' /setowner '*" + userSID + "' /Q | Out-Null\nexit $LASTEXITCODE"; len(changes[0].Commands) != 1 || changes[0].Commands[0] != want {
		t.Fatalf("commands %q", changes[0].Commands)
	}
	if !strings.Contains(h.ran[0], "NTAccount('Usuario')") || !strings.Contains(h.ran[0], `@('C:\', 'C:\app')`) {
		t.Fatalf("inspection script:\n%s", h.ran[0])
	}
}

func TestWinFileSameOwnerHasNoChanges(t *testing.T) {
	h := inspected("file|" + adminsSID + `|BUILTIN\Administradores|` + adminsSID + "||yes")

	changes, err := modules.WinFile{Path: `C:\app\config.ini`, Owner: "Administradores"}.Plan(context.Background(), h)

	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinFileMissingDirectoryIsCreatedWithItsOwner(t *testing.T) {
	h := inspected("missing|||" + userSID + "||no")

	changes, err := modules.WinFile{Path: `C:\app\data`, Owner: "Usuario", State: "directory"}.Plan(context.Background(), h)

	if err != nil || len(changes) != 1 || changes[0].Summary != "create directory" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	cmds := changes[0].Commands
	if len(cmds) != 2 || cmds[0] != "New-Item -ItemType Directory -Force -Path 'C:\\app\\data' | Out-Null" || !strings.Contains(cmds[1], "/setowner '*"+userSID+"'") {
		t.Fatalf("commands %q", cmds)
	}
}

func TestWinFileMissingDirectoryWithoutOwner(t *testing.T) {
	changes, err := modules.WinFile{Path: `C:\app\data`, State: "directory"}.Plan(context.Background(), inspected("missing|||||yes"))
	if err != nil || len(changes) != 1 || len(changes[0].Commands) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinFileErrors(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		file modules.WinFile
		host *winFS
		want string
	}{
		{"missing file", modules.WinFile{Path: `C:\app\x.ini`, Owner: "Usuario"}, inspected("missing|||" + userSID + "||yes"),
			`file[C:\app\x.ini]: does not exist (use state: directory to create a directory, or a template to create a file)`},
		{"file where a directory is wanted", modules.WinFile{Path: `C:\app\data`, State: "directory"}, inspected("file|" + adminsSID + "|x|||yes"),
			`file[C:\app\data]: exists and is not a directory`},
		{"reparse point", modules.WinFile{Path: `C:\app\data`, Owner: "Usuario"}, &winFS{inspect: ports.Output{ExitCode: 5}},
			`file[C:\app\data]: refusing to manage a symbolic link or junction`},
		{"reparse parent", modules.WinFile{Path: `C:\app\data`, Owner: "Usuario"}, &winFS{inspect: ports.Output{ExitCode: 6, Stderr: "C:\\app\r\n"}},
			`file[C:\app\data]: refusing a path below a symbolic link or junction (C:\app)`},
		{"parent is a file", modules.WinFile{Path: `C:\app\a.txt\sub`, State: "directory"}, &winFS{inspect: ports.Output{ExitCode: 8, Stderr: "C:\\app\\a.txt\r\n"}},
			`file[C:\app\a.txt\sub]: parent C:\app\a.txt is not a directory`},
		{"unknown owner", modules.WinFile{Path: `C:\app\data`, Owner: "Nope"}, &winFS{inspect: ports.Output{ExitCode: 7}},
			`file[C:\app\data]: owner "Nope": no such account on the host`},
		{"other error", modules.WinFile{Path: `C:\app\data`, Owner: "Usuario"}, &winFS{inspect: ports.Output{ExitCode: 1, Stderr: "Access denied\r\n"}},
			`file[C:\app\data]: cannot inspect: exited 1: Access denied`},
		{"nothing to manage", modules.WinFile{Path: `C:\app\data`}, inspected("unused"),
			`file[C:\app\data]: nothing to manage (set owner, or state: directory)`},
		{"bad state", modules.WinFile{Path: `C:\app\data`, State: "file"}, inspected("unused"),
			`file[C:\app\data]: invalid state "file" (want directory, or leave it empty for an existing path)`},
	}
	for _, c := range cases {
		changes, err := c.file.Plan(ctx, c.host)
		if err == nil || err.Error() != c.want || len(changes) != 0 {
			t.Errorf("%s: got %+v err=%v\nwant %s", c.name, changes, err, c.want)
		}
	}
}
