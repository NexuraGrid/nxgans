package modules_test

import (
	"context"
	"encoding/base64"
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
	if want := "$p = " + b64(`C:\app\config.ini`) + "; icacls $p /setowner '*" + userSID + "' /Q | Out-Null; exit $LASTEXITCODE"; len(changes[0].Commands) != 1 || changes[0].Commands[0] != want {
		t.Fatalf("commands %q", changes[0].Commands)
	}
	if !strings.Contains(h.ran[0], "$owner = "+b64("Usuario")) || !strings.Contains(h.ran[0], "$p = "+b64(`C:\app\config.ini`)) {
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
	if len(cmds) != 2 || cmds[0] != "$p = "+b64(`C:\app\data`)+"; [IO.Directory]::CreateDirectory($p) | Out-Null" || !strings.Contains(cmds[1], "/setowner '*"+userSID+"'") {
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

func tmpl(content string) modules.WinTemplate {
	return modules.WinTemplate{Path: `C:\app\config.ini`, Content: []byte(content), Source: "config.ini.tmpl"}
}

// sha256 of "hello\n".
const helloHash = "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"

func TestWinTemplateMissingFileIsWrittenOverStdin(t *testing.T) {
	h := inspected("missing|||" + userSID + "||yes")
	tp := tmpl("hello\n")
	tp.Owner = "Usuario"

	changes, err := tp.Plan(context.Background(), h)

	if err != nil || len(changes) != 1 || changes[0].Resource != `template[C:\app\config.ini]` || changes[0].Summary != "create from template config.ini.tmpl (6 bytes)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	up := changes[0].Uploads
	if len(up) != 1 || up[0].Path != `C:\app\config.ini` || string(up[0].Content) != "hello\n" {
		t.Fatalf("uploads %+v", up)
	}
	for _, want := range []string{"[Console]::OpenStandardInput()", "$p = " + b64(`C:\app\config.ini`), "$tmp = $p + '.nxgans-tmp'", "[IO.File]::Replace", "[NullString]::Value", "[IO.File]::Move"} {
		if !strings.Contains(up[0].Command, want) {
			t.Fatalf("writer lacks %q:\n%s", want, up[0].Command)
		}
	}
	if strings.Contains(up[0].Command, "hello") {
		t.Fatal("content must not be on the command line")
	}
	if len(changes[0].Commands) != 1 || !strings.Contains(changes[0].Commands[0], "/setowner '*"+userSID+"'") {
		t.Fatalf("commands %q", changes[0].Commands)
	}
	if !strings.Contains(h.ran[0], "Get-FileHash") {
		t.Fatalf("the inspection must hash the file:\n%s", h.ran[0])
	}
}

func TestWinTemplateWithoutOwnerOnlyWrites(t *testing.T) {
	changes, err := tmpl("hello\n").Plan(context.Background(), inspected("missing|||||yes"))
	if err != nil || len(changes) != 1 || len(changes[0].Commands) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinTemplateSameContent(t *testing.T) {
	same := tmpl("hello\n")
	if changes, err := same.Plan(context.Background(), inspected("file|"+adminsSID+"|x||"+helloHash+"|yes")); err != nil || len(changes) != 0 {
		t.Fatalf("no owner wanted: got %+v err=%v", changes, err)
	}
	same.Owner = "Usuario"
	changes, err := same.Plan(context.Background(), inspected("file|"+adminsSID+`|BUILTIN\Administradores|`+userSID+"|"+helloHash+"|yes"))
	if err != nil || len(changes) != 1 || changes[0].Resource != `template[C:\app\config.ini]` || changes[0].Summary != `owner BUILTIN\Administradores -> Usuario` || len(changes[0].Uploads) != 0 {
		t.Fatalf("owner only: got %+v err=%v", changes, err)
	}
}

func TestWinTemplateOtherContentIsReplaced(t *testing.T) {
	changes, err := tmpl("bye\n").Plan(context.Background(), inspected("file|"+adminsSID+"|x||"+helloHash+"|yes"))
	if err != nil || len(changes) != 1 || changes[0].Summary != "update content from template config.ini.tmpl (4 bytes)" || len(changes[0].Uploads) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinTemplateDirectoryCreatedEarlierInTheRun(t *testing.T) {
	tp := tmpl("hello\n")
	tp.Dir = `C:\app`

	changes, err := tp.Plan(context.Background(), inspected("missing|||||no"))

	if err != nil || len(changes) != 1 || changes[0].Summary != "create from template config.ini.tmpl (after its directory is created) (6 bytes)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinTemplateErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := tmpl("x").Plan(ctx, inspected("missing|||||no")); err == nil || err.Error() != `template[C:\app\config.ini]: folder C:\app does not exist (create it with a files entry with state: directory)` {
		t.Fatalf("missing parent: err=%v", err)
	}
	if _, err := tmpl("x").Plan(ctx, inspected("directory|"+adminsSID+"|x|||yes")); err == nil || err.Error() != `template[C:\app\config.ini]: refusing to overwrite a directory` {
		t.Fatalf("directory: err=%v", err)
	}
	if _, err := tmpl("x").Plan(ctx, &winFS{inspect: ports.Output{ExitCode: 5}}); err == nil || err.Error() != `template[C:\app\config.ini]: refusing to manage a symbolic link or junction` {
		t.Fatalf("reparse: err=%v", err)
	}
}

// [IO.File]::Replace does not keep the owner: a rewritten file gets its owner
// again even when it already had the right one.
func TestWinTemplateRewriteSetsTheOwnerAgain(t *testing.T) {
	tp := tmpl("bye\n")
	tp.Owner = "Usuario"

	changes, err := tp.Plan(context.Background(), inspected("file|"+userSID+`|DESKTOP\Usuario|`+userSID+"|"+helloHash+"|yes"))

	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 || len(changes[0].Commands) != 1 || !strings.Contains(changes[0].Commands[0], "/setowner '*"+userSID+"'") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

// b64 is how the scripts carry a user value: base64 decoded on the host.
func b64(s string) string {
	return "[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(s)) + "'))"
}

// PowerShell also ends a '...' string at the quotes U+2018-U+201B, so a user
// value must never appear in a script as a string literal.
func TestWinScriptsHoldNoUserValueAsText(t *testing.T) {
	path := "C:\\app\\it\u2019s; Remove-Item C:\\x; \u2019 \u2018$(x)`'.ini"
	owner := "O\u2019Brien'; whoami; '"
	h := inspected("missing|||" + userSID + "||yes")

	changes, err := modules.WinTemplate{Path: path, Owner: owner, Content: []byte("x"), Source: "a.tmpl"}.Plan(context.Background(), h)
	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	dirChanges, err := modules.WinFile{Path: path, Owner: owner, State: "directory"}.Plan(context.Background(), inspected("missing|||"+userSID+"||yes"))
	if err != nil || len(dirChanges) != 1 {
		t.Fatalf("got %+v err=%v", dirChanges, err)
	}
	scripts := append([]string{h.ran[0], changes[0].Uploads[0].Command}, changes[0].Commands...)
	scripts = append(scripts, dirChanges[0].Commands...)
	for _, sc := range scripts {
		for _, bad := range []string{"\u2019", "\u2018", "Remove-Item C:", "whoami", "Brien"} {
			if strings.Contains(sc, bad) {
				t.Fatalf("script holds %q:\n%s", bad, sc)
			}
		}
	}
}

// The script for a long, deep path must fit the transport's 8191-character
// command line once encoded (UTF-16LE base64 is 8/3 of the script length).
func TestWinInspectionScriptStaysSmallForDeepPaths(t *testing.T) {
	path := "C:" + strings.Repeat(`\abcdefghijklmnop`, 14) // 254 characters, 14 levels
	h := inspected("missing|||" + userSID + "||yes")

	modules.WinTemplate{Path: path, Owner: `DESKTOP-ABCDEFG\Usuario`, Content: []byte("x"), Source: "a.tmpl"}.Plan(context.Background(), h)

	if n := len([]rune(h.ran[0])); (n+150)*8/3 > 8191 {
		t.Fatalf("inspection script is %d characters, too long once encoded", n)
	}
}

func TestWindowsPathRefusesTrailingDotsAndSpaces(t *testing.T) {
	for _, in := range []string{`C:\app.`, `C:\app \x`, `C:\a\b.\c`} {
		if _, err := modules.WindowsPath(in); err == nil || !strings.Contains(err.Error(), "ends with a dot or a space") {
			t.Errorf("%q: err=%v", in, err)
		}
	}
}

// On PowerShell 5.1, Get-Item -LiteralPath returns nothing, without an error,
// for a missing item below a folder whose name has [ ]; the script must take
// that as missing too (checked on a real host, not reproducible with pwsh).
func TestWinInspectionTakesNoItemAsMissing(t *testing.T) {
	h := inspected("missing|||||yes")
	modules.WinFile{Path: `C:\a [1]\b`, State: "directory"}.Plan(context.Background(), h)
	for _, want := range []string{"if ($null -eq $i) { $parent = 'no'; break }", "if ($null -eq $i) { Write-Output \"missing|||$want||$parent\"; exit 0 }"} {
		if !strings.Contains(h.ran[0], want) {
			t.Fatalf("script lacks %q:\n%s", want, h.ran[0])
		}
	}
}
