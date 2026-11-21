package modules

import (
	"strings"
	"testing"
)

func TestSetEnvKeepsOtherLinesAndAppendsNewKeys(t *testing.T) {
	old := "# app settings\nAPP_NAME=shop\n\nexport DB_HOST=db\nDB_PASS='s3cret'\n"

	got, changed, err := setEnv(old, map[string]string{"DB_HOST": "db2", "NEW_FLAG": "true", "DB_PASS": "s3cret"})

	want := "# app settings\nAPP_NAME=shop\n\nexport DB_HOST=db2\nDB_PASS='s3cret'\nNEW_FLAG=true\n"
	if err != nil || got != want {
		t.Fatalf("got %q err=%v", got, err)
	}
	if strings.Join(changed, ",") != "add NEW_FLAG,update DB_HOST" {
		t.Fatalf("got %v", changed)
	}
}

func TestSetEnvUnchangedValuesAreLeftAsWritten(t *testing.T) {
	old := "A=\"x y\"\nB='p#q'\nC=plain # comment\nD=\n"

	got, changed, err := setEnv(old, map[string]string{"A": "x y", "B": "p#q", "C": "plain", "D": ""})

	if err != nil || got != old || len(changed) != 0 {
		t.Fatalf("got %q %v err=%v", got, changed, err)
	}
}

func TestSetEnvQuotesValuesThatNeedIt(t *testing.T) {
	got, _, err := setEnv("", map[string]string{"P": "a b$c#d", "Q": "abc-1.2:3/@+,=%"})

	if err != nil || got != "P='a b$c#d'\nQ=abc-1.2:3/@+,=%\n" {
		t.Fatalf("got %q err=%v", got, err)
	}
}

func TestSetEnvAddsANewlineBeforeAppending(t *testing.T) {
	got, _, _ := setEnv("A=1", map[string]string{"B": "2"})
	if got != "A=1\nB=2\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSetEnvRejectsAmbiguousOrUnwritableValues(t *testing.T) {
	cases := map[string]struct {
		old string
		set map[string]string
		msg string
	}{
		"duplicate":  {"A=1\nA=2\n", map[string]string{"A": "3"}, "A appears 2 times"},
		"quote":      {"", map[string]string{"A": "it's"}, "cannot contain ' or a line break"},
		"newline":    {"", map[string]string{"A": "a\nb"}, "cannot contain ' or a line break"},
		"bad key":    {"", map[string]string{"A B": "1"}, `invalid variable name "A B"`},
		"empty name": {"", map[string]string{"": "1"}, `invalid variable name ""`},
	}
	for name, c := range cases {
		if _, _, err := setEnv(c.old, c.set); err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: got err=%v", name, err)
		}
	}
}

func TestSetBlockReplacesOnlyItsBlock(t *testing.T) {
	old := "RewriteEngine On\n# BEGIN nxgans cache\nold\n# END nxgans cache\n# BEGIN WordPress\nwp\n# END WordPress\n"

	got, err := setBlock(old, "cache", "#", "ExpiresActive On\nExpiresDefault \"access plus 1 day\"", false)

	want := "RewriteEngine On\n# BEGIN nxgans cache\nExpiresActive On\nExpiresDefault \"access plus 1 day\"\n# END nxgans cache\n# BEGIN WordPress\nwp\n# END WordPress\n"
	if err != nil || got != want {
		t.Fatalf("got %q err=%v", got, err)
	}
}

func TestSetBlockAppendsOrPrependsANewBlock(t *testing.T) {
	bottom, _ := setBlock("a\n", "x", "#", "b\n", false)
	top, _ := setBlock("a\n", "x", "#", "b\n", true)
	empty, _ := setBlock("", "x", ";", "b", false)

	if bottom != "a\n# BEGIN nxgans x\nb\n# END nxgans x\n" || top != "# BEGIN nxgans x\nb\n# END nxgans x\na\n" ||
		empty != "; BEGIN nxgans x\nb\n; END nxgans x\n" {
		t.Fatalf("got %q %q %q", bottom, top, empty)
	}
}

func TestSetBlockRejectsBrokenMarkers(t *testing.T) {
	for _, old := range []string{
		"# BEGIN nxgans x\nb\n",                                                // no END
		"# END nxgans x\n# BEGIN nxgans x\n",                                   // END first
		"# BEGIN nxgans x\n# END nxgans x\n# BEGIN nxgans x\n# END nxgans x\n", // twice
	} {
		if _, err := setBlock(old, "x", "#", "c", false); err == nil || !strings.Contains(err.Error(), "markers") {
			t.Errorf("%q: got err=%v", old, err)
		}
	}
	if _, err := setBlock("", "x", "#", "a\n# END nxgans x\n", false); err == nil {
		t.Error("content with a marker line must be rejected")
	}
}

func TestSetEnvLeavesAFileWithoutFinalNewlineAloneWhenUnchanged(t *testing.T) {
	old := "# app\nA=1\nB='x'"
	got, changed, err := setEnv(old, map[string]string{"A": "1"})
	if err != nil || got != old || len(changed) != 0 {
		t.Fatalf("got %q %v err=%v", got, changed, err)
	}
}

func TestSetBlockLeavesAFileWithoutFinalNewlineAloneWhenUnchanged(t *testing.T) {
	old := "a\n# BEGIN nxgans x\nb\n# END nxgans x"
	got, err := setBlock(old, "x", "#", "b\n", false)
	if err != nil || got != old {
		t.Fatalf("got %q err=%v", got, err)
	}
}
