package yaml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
)

const ref = `{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}`

// editStateFile writes body to a state file, runs edit on it, saves it and
// returns the file's new content.
func editStateFile(t *testing.T, body string, edit func(*nxyaml.StateFile) error) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "state.yaml")
	if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
		t.Fatal(err)
	}
	f, err := nxyaml.OpenStateFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := edit(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(p)
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, want the file's own 0640", info.Mode().Perm())
	}
	b, _ := os.ReadFile(p)
	return string(b)
}

// handWritten is a state with comments, odd spacing and blank lines: an edit
// must keep every byte of it and only add lines.
const handWritten = `# shop
env_files:
  - path: /srv/shop/.env   # api
    set:
      APP_ENV:   production

  - path: /srv/shop/web/.env
    set: {A: "1"}   # web

  - path: /srv/shop/admin/.env
    ignore: [DEBUG]

blocks:
  - path: /srv/shop/.htaccess
    name: cache
    content: |
      ExpiresActive On

packages: [git]
`

func TestStateEditSetEnvAddsALineAndKeepsEverythingElse(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		_, err := f.SetEnv("/srv/shop/.env", "MAIL_PORT", ref)
		return err
	})
	want := strings.Replace(handWritten, "      APP_ENV:   production\n",
		"      APP_ENV:   production\n      MAIL_PORT: '"+ref+"'\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditSetEnvInAOneLineMapRewritesOnlyThatLine(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		_, err := f.SetEnv("/srv/shop/web/.env", "MAIL_PORT", ref)
		return err
	})
	want := strings.Replace(handWritten, `    set: {A: "1"}   # web`, `    set: {A: "1", MAIL_PORT: '`+ref+`'} # web`, 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditSetEnvCreatesSet(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		_, err := f.SetEnv("/srv/shop/admin/.env", "MAIL_PORT", ref)
		return err
	})
	want := strings.Replace(handWritten, "    ignore: [DEBUG]\n", "    ignore: [DEBUG]\n    set:\n      MAIL_PORT: '"+ref+"'\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditSetEnvWithTheSameValueChangesNothing(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		changed, err := f.SetEnv("/srv/shop/.env", "APP_ENV", "production")
		if changed {
			t.Error("changed = true for a value already set")
		}
		return err
	})
	if got != handWritten {
		t.Fatalf("file changed:\n%s", got)
	}
}

func TestStateEditIgnoreAddsOnlyNewItems(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		if n, err := f.Ignore("env_files", "/srv/shop/admin/.env", "DEBUG", "LOG_LEVEL"); err != nil || n != 1 {
			t.Errorf("admin: n=%d err=%v", n, err)
		}
		n, err := f.Ignore("blocks", "/srv/shop/.htaccess", "RewriteRule ^api/(.*)$ index.php [L]", "Options -Indexes")
		if n != 2 {
			t.Errorf("htaccess: n=%d", n)
		}
		return err
	})
	want := strings.Replace(handWritten, "    ignore: [DEBUG]\n", "    ignore: [DEBUG, LOG_LEVEL]\n", 1)
	want = strings.Replace(want, "      ExpiresActive On\n", "      ExpiresActive On\n    ignore:\n      - RewriteRule ^api/(.*)$ index.php [L]\n      - Options -Indexes\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditAddBlockGoesAfterTheBlocksOfTheSameFile(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		return f.AddBlock("/srv/shop/.htaccess", "adopted", "RewriteEngine On\nSetEnv APP_MODE "+strings.Replace(ref, "MAIL_PORT", "APP_MODE", 1)+"\n")
	})
	want := strings.Replace(handWritten, "      ExpiresActive On\n",
		"      ExpiresActive On\n  - path: /srv/shop/.htaccess\n    name: adopted\n    content: |\n      RewriteEngine On\n      SetEnv APP_MODE {{ secret (printf \"%s.APP_MODE\" .Host.Name) }}\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditAddBlockCreatesTheBlocksSection(t *testing.T) {
	got := editStateFile(t, "packages: [git]\n", func(f *nxyaml.StateFile) error {
		return f.AddBlock(`C:\app\.htaccess`, "adopted", "RewriteEngine On\n")
	})
	want := "packages: [git]\nblocks:\n  - path: C:\\app\\.htaccess\n    name: adopted\n    content: |\n      RewriteEngine On\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*nxyaml.StateFile) error
		want string
	}{
		"no such env_files entry": {func(f *nxyaml.StateFile) error {
			_, err := f.SetEnv("/srv/other/.env", "A", "1")
			return err
		}, "has no env_files entry with path /srv/other/.env"},
		"a variable set to another value": {func(f *nxyaml.StateFile) error {
			_, err := f.SetEnv("/srv/shop/.env", "APP_ENV", "staging")
			return err
		}, "env_files entry /srv/shop/.env already sets APP_ENV to another value"},
		"a block that exists": {func(f *nxyaml.StateFile) error {
			return f.AddBlock("/srv/shop/.htaccess", "cache", "x\n")
		}, "already has a block cache for /srv/shop/.htaccess"},
		"an unknown section": {func(f *nxyaml.StateFile) error {
			_, err := f.Ignore("files", "/srv/shop/.env", "A")
			return err
		}, `ignore is only for env_files and blocks, not "files"`},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "state.yaml")
			os.WriteFile(p, []byte(handWritten), 0o644)
			f, err := nxyaml.OpenStateFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.edit(f); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), p+": ") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestFindStateFileLooksInIncludedFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "modules"), 0o755)
	os.WriteFile(filepath.Join(dir, "state.yaml"), []byte("include:\n  - modules/api.yaml\nenv_files:\n  - path: /srv/web/.env\n    set: {A: '1'}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "modules", "api.yaml"), []byte("env_files:\n  - path: /srv/api/.env\n    set: {B: '2'}\n"), 0o644)
	root := filepath.Join(dir, "state.yaml")

	for path, want := range map[string]string{"/srv/web/.env": root, "/srv/api/.env": filepath.Join(dir, "modules", "api.yaml")} {
		got, err := nxyaml.FindStateFile(root, "env_files", path)
		if err != nil || got != want {
			t.Fatalf("%s: got %q err=%v, want %q", path, got, err, want)
		}
	}
	if _, err := nxyaml.FindStateFile(root, "env_files", "/srv/none/.env"); err == nil || !strings.Contains(err.Error(), "no env_files entry with path /srv/none/.env") {
		t.Fatalf("err = %v", err)
	}
}

func TestStateEditRefusesWhatItCannotPlaceSafely(t *testing.T) {
	body := "env_files:\n  - path: /srv/shop/.env\n    set:\n      NOTE: >\n        a folded\n        value\n"
	p := filepath.Join(t.TempDir(), "state.yaml")
	os.WriteFile(p, []byte(body), 0o644)
	f, err := nxyaml.OpenStateFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetEnv("/srv/shop/.env", "A", "1"); err == nil || !strings.Contains(err.Error(), "cannot add after a value written on several lines; add it by hand") {
		t.Fatalf("err = %v", err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != body {
		t.Fatalf("file changed:\n%s", b)
	}
}
