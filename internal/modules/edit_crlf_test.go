package modules

import "testing"

// Changed and new lines get the line ending of the file; the others are kept.
func TestSetEnvKeepsTheLineEndingsOfTheFile(t *testing.T) {
	set := map[string]string{"A": "2", "N": "new"}
	cases := map[string][2]string{
		"CRLF":                    {"A=1\r\nB=x\r\n\r\n", "A=2\r\nB=x\r\n\r\nN=new\r\n"},
		"CRLF, no final newline":  {"A=1\r\nB=x", "A=2\r\nB=x\r\nN=new\r\n"},
		"CRLF already set":        {"A=2\r\nN=new\r\nB=x", "A=2\r\nN=new\r\nB=x"},
		"LF":                      {"A=1\nB=x\n", "A=2\nB=x\nN=new\n"},
		"LF, no final newline":    {"A=1\nB=x", "A=2\nB=x\nN=new\n"},
		"mostly CRLF":             {"A=1\nB=x\r\nC=y\r\n", "A=2\nB=x\r\nC=y\r\nN=new\r\n"},
		"mostly LF":               {"A=1\r\nB=x\nC=y\n", "A=2\r\nB=x\nC=y\nN=new\n"},
		"as many of each is CRLF": {"A=1\nB=x\r\n", "A=2\nB=x\r\nN=new\r\n"},
	}
	for name, c := range cases {
		got, _, err := setEnv(c[0], set)
		if err != nil || got != c[1] {
			t.Errorf("%s: got %q, want %q (err=%v)", name, got, c[1], err)
		}
		again, changed, _ := setEnv(got, set)
		if again != got || len(changed) != 0 {
			t.Errorf("%s: a second run changes %v: %q", name, changed, again)
		}
	}
}

func TestSetBlockKeepsTheLineEndingsOfTheFile(t *testing.T) {
	const crlfBlock = "# BEGIN nxgans x\r\nb\r\nc\r\n# END nxgans x\r\n"
	const lfBlock = "# BEGIN nxgans x\nb\nc\n# END nxgans x\n"
	cases := []struct {
		name, old, want string
		top             bool
	}{
		{"new in CRLF", "a\r\n", "a\r\n" + crlfBlock, false},
		{"new on top of CRLF", "a\r\n", crlfBlock + "a\r\n", true},
		{"new, no final newline", "a\r\nz", "a\r\nz\r\n" + crlfBlock, false},
		{"update in CRLF", "a\r\n# BEGIN nxgans x\r\nold\r\n# END nxgans x\r\nz\r\n", "a\r\n" + crlfBlock + "z\r\n", false},
		{"same in CRLF", "a\r\n" + crlfBlock, "a\r\n" + crlfBlock, false},
		{"only the block, in CRLF", crlfBlock, crlfBlock, false},
		{"same, written in LF by an older nxgans", "a\r\nz\r\n" + lfBlock, "a\r\nz\r\n" + lfBlock, false},
		{"CRLF block in an LF file", "a\nz\n" + crlfBlock, "a\nz\n" + lfBlock, false},
		{"new in LF", "a\n", "a\n" + lfBlock, false},
		// The lines around the block decide, so the next run agrees.
		{"long CRLF block in an LF file", "a\n# BEGIN nxgans x\r\n1\r\n2\r\n3\r\n4\r\n# END nxgans x\r\n", "a\n" + lfBlock, false},
	}
	for _, c := range cases {
		got, err := setBlock(c.old, "x", "#", "b\nc\n", c.top)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, want %q (err=%v)", c.name, got, c.want, err)
		}
		if again, _ := setBlock(got, "x", "#", "b\nc\n", c.top); again != got {
			t.Errorf("%s: a second run changes it to %q", c.name, again)
		}
	}
}

func TestWrapBlockKeepsTheLineEndingsOfTheFile(t *testing.T) {
	got, n, err := wrapBlock("a\r\nb\r\nc\r\nz\r\n", "x", "#", "b\nc\n")
	want := "a\r\n# BEGIN nxgans x\r\nb\r\nc\r\n# END nxgans x\r\nz\r\n"
	if err != nil || n != 2 || got != want {
		t.Fatalf("got %q (%d lines, err=%v), want %q", got, n, err, want)
	}
	if again, _ := setBlock(got, "x", "#", "b\nc\n", false); again != got {
		t.Fatalf("a second run changes it to %q", again)
	}
}

func TestBlockSummaryInACRLFFile(t *testing.T) {
	for old, want := range map[string]bool{
		"a\r\n# BEGIN nxgans x\r\n# END nxgans x\r\n": true,
		"# BEGIN nxgans x\n# END nxgans x\n":          true,
		"# BEGIN nxgans xy\r\n# END nxgans xy\r\n":    false,
		"a\r\n": false,
	} {
		if got := hasBlock(old, "x", "#"); got != want {
			t.Errorf("%q: got %v, want %v", old, got, want)
		}
	}
}
