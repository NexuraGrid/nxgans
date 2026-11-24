package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const htaccessRead = `p='/srv/app/.htaccess'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`

func htaccessHost(read ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(rootEnvParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\nroot:root:755:/srv/app\n"}).
		On(htaccessRead, read)
}

func TestEnvFileCurrentReturnsTheFileWithoutPlanningAChange(t *testing.T) {
	// CRLF is kept on Linux: the text is the file as cat prints it.
	got, err := rootEnv.Current(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv + "X=1\r\n"}))
	if err != nil || got != appEnv+"X=1\r\n" {
		t.Fatalf("got %q err=%v", got, err)
	}
	_, err = rootEnv.Current(context.Background(), rootEnvHost(ports.Output{ExitCode: 3}))
	if err == nil || err.Error() != "env-file[/srv/app/.env]: does not exist (env_files only edits an existing file; create it with templates)" {
		t.Fatalf("err = %v", err)
	}
	_, err = rootEnv.Current(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:www-data:root\nA=1\n"}))
	if err != nil { // root reads a file of any owner under root's folders, as Plan does
		t.Fatalf("err = %v", err)
	}
}

func TestWinEnvFileCurrentReturnsLFTextWithoutBOM(t *testing.T) {
	e := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "2"}}
	got, err := e.Current(context.Background(), winFileWith("\xEF\xBB\xBFA=1\r\nB=2\r\n"))
	if err != nil || got != "A=1\nB=2\n" {
		t.Fatalf("got %q err=%v", got, err)
	}
	_, err = e.Current(context.Background(), winFileWith("\xFF\xFEA\x00"))
	if err == nil || !strings.Contains(err.Error(), "is UTF-16; only UTF-8 files can be edited") {
		t.Fatalf("err = %v", err)
	}
}

func TestBlockCurrentReturnsTheFileEvenWhenPlanWouldRefuseIt(t *testing.T) {
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "cache", Content: "ExpiresActive On\n"}
	broken := "RewriteEngine On\n# BEGIN nxgans cache\nExpiresActive On\n" // no END marker
	if _, err := b.Plan(context.Background(), htaccessHost(ports.Output{Stdout: "81a4:root:root\n" + broken})); err == nil {
		t.Fatal("plan accepted incomplete markers")
	}
	got, err := b.Current(context.Background(), htaccessHost(ports.Output{Stdout: "81a4:root:root\n" + broken}))
	if err != nil || got != broken {
		t.Fatalf("got %q err=%v", got, err)
	}
	_, err = b.Current(context.Background(), htaccessHost(ports.Output{ExitCode: 5}))
	if err == nil || err.Error() != "block[/srv/app/.htaccess#cache]: is a symbolic link; refusing to edit it" {
		t.Fatalf("err = %v", err)
	}
	bad := b
	bad.Name = "a b"
	if _, err := bad.Current(context.Background(), htaccessHost(ports.Output{Stdout: "81a4:root:root\n"})); err == nil ||
		!strings.Contains(err.Error(), "invalid block name") {
		t.Fatalf("err = %v", err)
	}
}

func TestWinBlockCurrentReturnsLFText(t *testing.T) {
	b := modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true}
	got, err := b.Current(context.Background(), winFileWith(htaccessByHand))
	if err != nil || got != strings.ReplaceAll(htaccessByHand, "\r\n", "\n") {
		t.Fatalf("got %q err=%v", got, err)
	}
}

func TestUnmanagedVarsListsValuesSortedByKey(t *testing.T) {
	content := "# app\n" +
		"ZED=last\n" +
		"export MAIL_PORT=587\n" +
		"  DB_PASSWORD='p a#ss'\n" +
		"DB_NAME=\"sh\\\"op\"\n" +
		"APP_ENV=production # the env\n" +
		"#COMMENTED=1\n" +
		"# HIDDEN=1\n" +
		"MANAGED=1\n" +
		"SKIPPED=1\n" +
		"not a variable\n" +
		"DUP=a\r\n" +
		"DUP=b\n"
	got := modules.UnmanagedVars(content, map[string]string{"MANAGED": "1"}, []string{"SKIPPED"})
	want := []modules.EnvVar{
		{Key: "APP_ENV", Value: "production", Line: 6, Count: 1},
		{Key: "DB_NAME", Value: `sh"op`, Line: 5, Count: 1},
		{Key: "DB_PASSWORD", Value: "p a#ss", Line: 4, Count: 1},
		{Key: "DUP", Value: "a", Line: 12, Count: 2},
		{Key: "MAIL_PORT", Value: "587", Line: 3, Count: 1},
		{Key: "ZED", Value: "last", Line: 2, Count: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if got := modules.UnmanagedVars("# A=1\nB=2\n", map[string]string{"B": "2"}, nil); got != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestUnmanagedLinesListsLinesOutsideEveryBlock(t *testing.T) {
	content := "RewriteEngine On\r\n" + // 1
		"# a comment\n" + // 2
		"\n" + // 3
		"# BEGIN nxgans cache\n" + // 4
		"ExpiresActive On\n" + // 5
		"# END nxgans cache\n" + // 6
		"  # BEGIN nxgans adopted-2\n" + // 7
		"SetEnv INSIDE x\n" + // 8
		"# END nxgans adopted-2\n" + // 9
		"  RewriteRule ^api/(.*)$ index.php [L]  \r\n" + // 10
		"SetEnv APP_MODE produccion\n" + // 11
		"SetEnv\tTITLE \"my shop\"\n" + // 12
		"SetEnv QUOTED \"plain\"\n" + // 13
		"SetEnv SINGLE 'a b'\n" + // 14
		"SetEnv FLAG\n" + // 15
		"SetEnv BACKSLASH a\\b\n" + // 16
		"SetEnv INNER \"a \"b\" c\"\n" + // 17
		"SetEnv TOO many args\n" + // 18
		"setenv LOWER x\n" + // 19
		"SetEnv DB_PASSWORD s3cret\n" + // 20
		"Header set X-Frame-Options DENY\n" + // 21
		"SetEnv EMPTY \"\"\n" // 22
	ignore := []string{"SetEnv DB_PASSWORD", "Header set X-Frame-Options DENY"}
	got := modules.UnmanagedLines(content, "#", ignore)
	want := []modules.Line{
		{Number: 1, Text: "RewriteEngine On"},
		{Number: 10, Text: "  RewriteRule ^api/(.*)$ index.php [L]  "},
		{Number: 11, Text: "SetEnv APP_MODE produccion", SetEnv: &modules.SetEnv{Name: "APP_MODE", Value: "produccion", Writable: true}},
		{Number: 12, Text: "SetEnv\tTITLE \"my shop\"", SetEnv: &modules.SetEnv{Name: "TITLE", Value: "my shop", Writable: true}},
		{Number: 13, Text: "SetEnv QUOTED \"plain\"", SetEnv: &modules.SetEnv{Name: "QUOTED", Value: "plain", Writable: true}},
		{Number: 14, Text: "SetEnv SINGLE 'a b'", SetEnv: &modules.SetEnv{Name: "SINGLE", Value: "a b", Writable: true}},
		{Number: 15, Text: "SetEnv FLAG"},
		{Number: 16, Text: "SetEnv BACKSLASH a\\b", SetEnv: &modules.SetEnv{Name: "BACKSLASH", Value: `a\b`}},
		{Number: 17, Text: "SetEnv INNER \"a \"b\" c\"", SetEnv: &modules.SetEnv{Name: "INNER", Value: `"a "b" c"`}},
		{Number: 18, Text: "SetEnv TOO many args", SetEnv: &modules.SetEnv{Name: "TOO", Value: "many args"}},
		{Number: 19, Text: "setenv LOWER x", SetEnv: &modules.SetEnv{Name: "LOWER", Value: "x"}},
		{Number: 22, Text: "SetEnv EMPTY \"\"", SetEnv: &modules.SetEnv{Name: "EMPTY", Value: "", Writable: true}},
	}
	if !reflect.DeepEqual(got, want) {
		for _, l := range got {
			t.Logf("%d %q %+v", l.Number, l.Text, l.SetEnv)
		}
		t.Fatal("unexpected lines")
	}
	if got := modules.UnmanagedLines("# only\n\n", "#", nil); got != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestUnmanagedLinesMarksControlCharactersNotWritable(t *testing.T) {
	got := modules.UnmanagedLines("SetEnv A x\x01y\n", "#", nil)
	if len(got) != 1 || got[0].SetEnv == nil || got[0].SetEnv.Writable || got[0].SetEnv.Value != "x\x01y" {
		t.Fatalf("got %+v", got)
	}
}

func TestSetEnvValueKeepsTheT4Messages(t *testing.T) {
	cases := map[string]string{
		"plain":   "plain",
		"a b":     `"a b"`,
		"":        `""`,
		"'q":      `"'q"`,
		"a\nb":    "the value of secret K has a line break or a control character; SetEnv takes one line",
		`a\b`:     `the value of secret K has \, which Apache reads as an escape or as a line continuation; SetEnv cannot hold it`,
		`a "b"`:   `the value of secret K needs quotes (it has a space or starts with a quote) and has "; SetEnv cannot hold it`,
		`no"sp`:   `no"sp`,
		"tab\tin": "the value of secret K has a line break or a control character; SetEnv takes one line",
	}
	for in, want := range cases {
		got, err := modules.SetEnvValue("K", in)
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestNotesStayTheSameOverTheNewLists(t *testing.T) {
	content := "A=1\nB=2\nB=3\n# C=4\nD=5\n"
	e := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1"}}
	_, notes, err := e.PlanNotes(context.Background(), winFileWith(content))
	if err != nil || len(notes) != 1 || notes[0] != "2 variables are not managed: B, D (run nxgans adopt)" {
		t.Fatalf("notes = %q err=%v", notes, err)
	}
	b := modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true, Content: "ExpiresActive On\n",
		Report: true, Ignore: []string{"SetEnv DB_PASSWORD"}}
	_, notes, err = b.PlanNotes(context.Background(), winFileWith(htaccessByHand))
	if err != nil || len(notes) != 1 || notes[0] != "2 lines are not managed (run nxgans adopt)" {
		t.Fatalf("notes = %q err=%v", notes, err)
	}
}
