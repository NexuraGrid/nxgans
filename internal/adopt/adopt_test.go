package adopt

import "testing"

func TestFolderOfLinuxAndWindowsPaths(t *testing.T) {
	for p, want := range map[string]string{
		"/srv/shop/api/.env":    "api",
		`C:\apps\shop\web\.env`: "web",
		"/.env":                 "",
	} {
		if got := folderOf(p); got != want {
			t.Errorf("folderOf(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestOccurrencesComparesWithoutTrailingSpaces(t *testing.T) {
	text := "A\r\nB  \nC\nA\nB\n"
	if n := occurrences(text, []string{"A", "B"}); n != 2 {
		t.Fatalf("n = %d", n)
	}
	if n := occurrences(text, []string{"B", "C"}); n != 1 {
		t.Fatalf("n = %d", n)
	}
}
