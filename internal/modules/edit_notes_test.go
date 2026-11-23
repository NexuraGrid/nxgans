package modules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

func TestEnvFileNotesTheVariablesItDoesNotManage(t *testing.T) {
	changes, notes, err := rootEnv.PlanNotes(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv}))
	if err != nil || len(changes) != 1 {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	if len(notes) != 1 || notes[0] != "1 variable is not managed: APP_NAME (run nxgans adopt)" {
		t.Fatalf("notes = %q", notes)
	}

	ignored := rootEnv
	ignored.Ignore = []string{"APP_NAME"}
	_, notes, err = ignored.PlanNotes(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv}))
	if err != nil || len(notes) != 0 {
		t.Fatalf("notes = %q err=%v", notes, err)
	}
}

func TestWinEnvFileNotesUnmanagedVariablesWithoutAChange(t *testing.T) {
	e := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1"}, Ignore: []string{"C"}}
	changes, notes, err := e.PlanNotes(context.Background(), winFileWith("A=1\r\nB=2\r\nC=3\r\n# D=4\r\n"))
	if err != nil || len(changes) != 0 {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	if len(notes) != 1 || notes[0] != "1 variable is not managed: B (run nxgans adopt)" {
		t.Fatalf("notes = %q", notes)
	}
}

func TestEnvFileNotesNameAtMostFiveVariables(t *testing.T) {
	e := modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1"}}
	_, notes, err := e.PlanNotes(context.Background(), winFileWith("A=1\nG=1\nB=1\nC=1\nD=1\nE=1\nF=1\nB=2\n"))
	if err != nil || len(notes) != 1 || notes[0] != "6 variables are not managed: B, C, D, E, F and 1 more (run nxgans adopt)" {
		t.Fatalf("notes = %q err=%v", notes, err)
	}
}

const htaccessByHand = "RewriteEngine On\r\n# a comment\r\n\r\n# BEGIN nxgans cache\r\nExpiresActive On\r\n# END nxgans cache\r\n" +
	"# BEGIN nxgans other\r\nHeader set X-Frame-Options DENY\r\n# END nxgans other\r\nSetEnv DB_PASSWORD s3cret\r\n  RewriteRule ^api/(.*)$ index.php [L]\r\n"

func TestBlockNotesLinesOutsideEveryBlockWithoutShowingThem(t *testing.T) {
	b := modules.Block{Path: `C:\inetpub\orbis\.htaccess`, Name: "cache", Windows: true, Content: "ExpiresActive On\n",
		Report: true, Ignore: []string{"RewriteRule ^api/(.*)$ index.php [L]"}}
	changes, notes, err := b.PlanNotes(context.Background(), winFileWith(htaccessByHand))
	if err != nil || len(changes) != 0 {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	if len(notes) != 1 || notes[0] != "2 lines are not managed (run nxgans adopt)" {
		t.Fatalf("notes = %q", notes)
	}
	if strings.Contains(notes[0], "s3cret") {
		t.Fatal("a line's content leaked into the note")
	}

	b.Report = false // another block of the same file reports them
	if _, notes, _ := b.PlanNotes(context.Background(), winFileWith(htaccessByHand)); len(notes) != 0 {
		t.Fatalf("notes = %q", notes)
	}
}

func TestPlanStillReturnsTheChangesOfPlanNotes(t *testing.T) {
	changes, err := rootEnv.Plan(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv}))
	if err != nil || len(changes) != 1 || changes[0].Summary != "add MAIL_HOST, update DB_PASS" {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
}
