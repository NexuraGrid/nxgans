package modules_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// winEditFS answers the inspection script with a file of content owned by
// owner, and the read script with content, base64-encoded as on the host.
type winEditFS struct {
	inspect ports.Output
	read    ports.Output
	ran     []string
}

func (h *winEditFS) Run(_ context.Context, cmd string) (ports.Output, error) {
	h.ran = append(h.ran, cmd)
	switch {
	case strings.Contains(cmd, "Get-Item -LiteralPath"):
		return h.inspect, nil
	case strings.Contains(cmd, "ReadAllBytes"):
		return h.read, nil
	}
	return ports.Output{ExitCode: 99, Stderr: "unexpected script"}, nil
}
func (h *winEditFS) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return h.Run(ctx, cmd)
}
func (h *winEditFS) Close() error { return nil }

// winFileWith is a host file holding content, owned by the user SID.
func winFileWith(content string) *winEditFS {
	return &winEditFS{
		inspect: ports.Output{Stdout: "file|" + userSID + "|SRV\\Desarrollo||" + sha(content) + "|yes\r\n"},
		read:    ports.Output{Stdout: base64.StdEncoding.EncodeToString([]byte(content)) + "\r\n"},
	}
}

const winEnv = `C:\inetpub\orbis\api\.env`

type planner interface {
	Plan(context.Context, ports.Transport) ([]domain.Change, error)
}

// onlyChange plans r on h and returns its single change, which uploads a file.
func onlyChange(t *testing.T, r planner, h ports.Transport) domain.Change {
	t.Helper()
	changes, err := r.Plan(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || len(changes[0].Uploads) != 1 {
		t.Fatalf("changes = %+v", changes)
	}
	return changes[0]
}

func TestWinEnvFileAddsAVariableAndKeepsCRLFAndBOM(t *testing.T) {
	old := "\xEF\xBB\xBFDB_HOST=db\r\n# mail\r\nMAIL_HOST=old\r\n"
	h := winFileWith(old)

	ch := onlyChange(t, modules.EnvFile{Path: winEnv, Windows: true,
		Set: map[string]string{"MAIL_HOST": "smtp.example.com", "API_URL": "https://api.example.com"}}, h)

	if ch.Summary != "add API_URL, update MAIL_HOST" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	want := "\xEF\xBB\xBFDB_HOST=db\r\n# mail\r\nMAIL_HOST=smtp.example.com\r\nAPI_URL=https://api.example.com\r\n"
	if got := string(ch.Uploads[0].Content); got != want {
		t.Fatalf("content = %q\nwant      %q", got, want)
	}
	write := ch.Uploads[0].Command
	for _, part := range []string{"Get-FileHash", "changed after plan read it; run apply again", ".nxgans-tmp", "[IO.File]::Replace"} {
		if !strings.Contains(write, part) {
			t.Fatalf("write script lacks %q:\n%s", part, write)
		}
	}
	if !strings.Contains(write, base64.StdEncoding.EncodeToString([]byte(sha(old)))) {
		t.Fatalf("write script does not check the hash plan read:\n%s", write)
	}
	if len(ch.Commands) != 1 || !strings.Contains(ch.Commands[0], "/setowner '*"+userSID+"'") {
		t.Fatalf("the owner it had is not set back: %v", ch.Commands)
	}
}

func TestWinEnvFileKeepsLFFiles(t *testing.T) {
	ch := onlyChange(t, modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"B": "2"}}, winFileWith("A=1\n"))
	if got := string(ch.Uploads[0].Content); got != "A=1\nB=2\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestWinEnvFileWithTheValuesAlreadySetHasNoChanges(t *testing.T) {
	h := winFileWith("A=1\r\nB='2'\r\n")
	changes, err := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1", "B": "2"}}.Plan(context.Background(), h)
	if err != nil || len(changes) != 0 {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
}

func TestWinEnvFileNormalizesMixedLineEndings(t *testing.T) {
	for name, tc := range map[string]struct{ old, want, summary string }{
		"mostly LF (a line appended with echo >>)": {"A=1\nB=2\nC=3\r\n", "A=1\nB=2\nC=3\nD=4\n",
			"add D, normalize line endings to LF (1 CRLF line)"},
		"mostly CRLF": {"A=1\r\nB=2\r\nC=3\n", "A=1\r\nB=2\r\nC=3\r\nD=4\r\n",
			"add D, normalize line endings to CRLF (1 LF line)"},
		"as many of each": {"A=1\r\nB=2\nC=3\r\nE=5\n", "A=1\r\nB=2\r\nC=3\r\nE=5\r\nD=4\r\n",
			"add D, normalize line endings to CRLF (2 LF lines)"},
	} {
		t.Run(name, func(t *testing.T) {
			ch := onlyChange(t, modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"D": "4"}}, winFileWith(tc.old))
			if ch.Summary != tc.summary {
				t.Fatalf("summary = %q, want %q", ch.Summary, tc.summary)
			}
			if got := string(ch.Uploads[0].Content); got != tc.want {
				t.Fatalf("content = %q\nwant      %q", got, tc.want)
			}
		})
	}
}

func TestWinEnvFileLeavesMixedLineEndingsWhenNothingElseChanges(t *testing.T) {
	changes, err := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1"}}.Plan(context.Background(), winFileWith("A=1\nB=2\r\n"))
	if err != nil || len(changes) != 0 {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
}

func TestWinBlockNormalizesMixedLineEndings(t *testing.T) {
	ch := onlyChange(t, modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true, Content: "ExpiresActive On\n"},
		winFileWith("Options -Indexes\r\nDirectoryIndex index.php\r\nRewriteEngine On\n"))
	if ch.Summary != "add block cache, normalize line endings to CRLF (1 LF line)" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	want := "Options -Indexes\r\nDirectoryIndex index.php\r\nRewriteEngine On\r\n# BEGIN nxgans cache\r\nExpiresActive On\r\n# END nxgans cache\r\n"
	if got := string(ch.Uploads[0].Content); got != want {
		t.Fatalf("content = %q\nwant      %q", got, want)
	}
}

const nulRefused = `has NUL bytes that nxgans cannot repair (it repairs only lines added at the end in UTF-16, as PowerShell 5.1 ">>" writes them); fix the file by hand`

// utf16le encodes s, whose characters are all below U+0100, as UTF-16LE
// without a BOM: what PowerShell 5.1 ">>" appends.
func utf16le(s string) string {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), 0)
	}
	return string(b)
}

func TestWinEnvFileRepairsLinesAppendedAsUTF16(t *testing.T) {
	for name, tc := range map[string]struct {
		old, want, summary string
		set                map[string]string
	}{
		"with another change": {"A=1\nB=2\n" + utf16le("MAIL_PORT=587\r\n"), "A=1\nB=2\nMAIL_PORT=587\nD=4\n",
			"add D, repair lines written as UTF-16 (1 line), normalize line endings to LF (1 CRLF line)",
			map[string]string{"D": "4"}},
		"the appended variable is adopted": {"A=1\nB=2\n" + utf16le("MAIL_PORT=587\r\n"), "A=1\nB=2\nMAIL_PORT=587\n",
			"repair lines written as UTF-16 (1 line), normalize line endings to LF (1 CRLF line)",
			map[string]string{"MAIL_PORT": "587"}},
		"accents, a BOM before the tail, two lines": {"\xEF\xBB\xBFA=1\r\n" + "\xFF\xFE" + utf16le("CITY=Peñol\r\nZ=9\r\n"),
			"\xEF\xBB\xBFA=1\r\nCITY=Peñol\r\nZ=9\r\nD=4\r\n",
			"add D, repair lines written as UTF-16 (2 lines)", map[string]string{"D": "4"}},
	} {
		t.Run(name, func(t *testing.T) {
			ch := onlyChange(t, modules.EnvFile{Path: winEnv, Windows: true, Set: tc.set}, winFileWith(tc.old))
			if ch.Summary != tc.summary {
				t.Fatalf("summary = %q, want %q", ch.Summary, tc.summary)
			}
			if got := string(ch.Uploads[0].Content); got != tc.want {
				t.Fatalf("content = %q\nwant      %q", got, tc.want)
			}
		})
	}
}

func TestWinBlockUpdatesItsBlockInACRLFFile(t *testing.T) {
	old := "Options -Indexes\r\n# BEGIN nxgans cache\r\nExpiresActive Off\r\n# END nxgans cache\r\n"
	ch := onlyChange(t, modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true, Content: "ExpiresActive On\n"}, winFileWith(old))
	if ch.Summary != "update block cache" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	want := "Options -Indexes\r\n# BEGIN nxgans cache\r\nExpiresActive On\r\n# END nxgans cache\r\n"
	if got := string(ch.Uploads[0].Content); got != want {
		t.Fatalf("content = %q", got)
	}
}

func TestWinBlockAddsANewBlock(t *testing.T) {
	ch := onlyChange(t, modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true, Content: "ExpiresActive On\n", Top: true}, winFileWith("Options -Indexes\r\n"))
	if ch.Summary != "add block cache" {
		t.Fatalf("summary = %q", ch.Summary)
	}
	if got := string(ch.Uploads[0].Content); got != "# BEGIN nxgans cache\r\nExpiresActive On\r\n# END nxgans cache\r\nOptions -Indexes\r\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestWinEditErrors(t *testing.T) {
	file := winFileWith("A=1\r\n")
	for name, tc := range map[string]struct {
		host *winEditFS
		want string
	}{
		"missing": {&winEditFS{inspect: ports.Output{Stdout: "missing|||||yes\r\n"}},
			"does not exist (env_files only edits an existing file; create it with templates)"},
		"directory": {&winEditFS{inspect: ports.Output{Stdout: "directory|" + userSID + "|x|||yes\r\n"}},
			"is not a regular file; refusing to edit it"},
		"junction":              {&winEditFS{inspect: ports.Output{ExitCode: 5}}, "refusing to manage a symbolic link or junction"},
		"utf-16":                {winFileWith("\xFF\xFEA\x00=\x001\x00"), "is UTF-16; only UTF-8 files can be edited (save it as UTF-8 first)"},
		"utf-16 in the middle":  {winFileWith("A=1\r\n" + utf16le("M=1\r\n") + "B=2\r\n"), nulRefused},
		"utf-16 beyond latin-1": {winFileWith("A=1\r\nP=\xAC\x20\r\x00\n\x00"), nulRefused},
		"changed while read": {&winEditFS{inspect: file.inspect, read: ports.Output{Stdout: base64.StdEncoding.EncodeToString([]byte("A=2\r\n"))}},
			"changed while plan read it; run plan again"},
		"read fails": {&winEditFS{inspect: file.inspect, read: ports.Output{ExitCode: 1, Stderr: "Access to the path is denied."}},
			"cannot read the file: exited 1: Access to the path is denied."},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"B": "2"}}.Plan(context.Background(), tc.host)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "env-file["+winEnv+"]: ") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestWinEditScriptsHoldNoUserValueAsText(t *testing.T) {
	path := `C:\inetpub\orbis\api\.env`
	h := winFileWith("A=1\r\n")
	ch := onlyChange(t, modules.EnvFile{Path: path, Windows: true, Set: map[string]string{"SECRET": "s3cr3t-value"}}, h)
	scripts := append(append(h.ran, ch.Uploads[0].Command), ch.Commands...)
	for _, s := range scripts {
		if strings.Contains(s, path) || strings.Contains(s, "s3cr3t-value") || strings.Contains(s, "orbis") {
			t.Fatalf("a user value appears as text in:\n%s", s)
		}
	}
}
