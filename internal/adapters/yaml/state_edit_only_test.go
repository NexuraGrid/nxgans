package yaml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func TestStateEditOnlyEnvCreatesOnlyAndAddsKeys(t *testing.T) {
	body := strings.Replace(handWritten, "      APP_ENV:   production\n", "      APP_ENV:   production\n      MAIL_PORT: '587'\n", 1)
	got := editStateFile(t, body, func(f *nxyaml.StateFile) error {
		if changed, err := f.OnlyEnv("/srv/shop/.env", "MAIL_PORT", "prod", "staging"); err != nil || !changed {
			t.Errorf("MAIL_PORT: changed=%v err=%v", changed, err)
		}
		changed, err := f.OnlyEnv("/srv/shop/.env", "APP_ENV", "prod")
		if !changed {
			t.Error("APP_ENV: changed = false")
		}
		return err
	})
	want := strings.Replace(body, "      MAIL_PORT: '587'\n", "      MAIL_PORT: '587'\n    only:\n      MAIL_PORT: [prod, staging]\n      APP_ENV: [prod]\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditOnlyEnvInAOneLineMapRewritesOnlyThatLine(t *testing.T) {
	body := "env_files:\n  - path: /srv/shop/.env\n    set: {A: '1', B: '2'}\n    only: {A: [prod]}   # by hand\n"
	got := editStateFile(t, body, func(f *nxyaml.StateFile) error {
		_, err := f.OnlyEnv("/srv/shop/.env", "B", "staging")
		return err
	})
	want := "env_files:\n  - path: /srv/shop/.env\n    set: {A: '1', B: '2'}\n    only: {A: [prod], B: [staging]} # by hand\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditOnlyEnvWithTheSameHostsChangesNothing(t *testing.T) {
	body := "env_files:\n  - path: /srv/shop/.env\n    set: {A: '1'}\n    only:\n      A: [prod]\n"
	got := editStateFile(t, body, func(f *nxyaml.StateFile) error {
		changed, err := f.OnlyEnv("/srv/shop/.env", "A", "prod")
		if changed {
			t.Error("changed = true for the same hosts")
		}
		return err
	})
	if got != body {
		t.Fatalf("file changed:\n%s", got)
	}
}

func TestStateEditOnlyBlockAddsTheList(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		changed, err := f.OnlyBlock("/srv/shop/.htaccess", "cache", "prod")
		if !changed {
			t.Error("changed = false")
		}
		return err
	})
	want := strings.Replace(handWritten, "      ExpiresActive On\n", "      ExpiresActive On\n    only: [prod]\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditAddBlockWithPositionAndOnly(t *testing.T) {
	got := editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
		return f.AddBlockWith("/srv/shop/.htaccess", "adopted", "RewriteEngine On\n", nxyaml.BlockOptions{InPlace: true, Only: []string{"prod", "staging"}})
	})
	want := strings.Replace(handWritten, "      ExpiresActive On\n",
		"      ExpiresActive On\n  - path: /srv/shop/.htaccess\n    name: adopted\n    position: in-place\n    only: [prod, staging]\n    content: |\n      RewriteEngine On\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	// What the editor writes is what the loader reads (the blocks section;
	// handWritten has other entries the loader refuses).
	blocks := got[strings.Index(got, "blocks:"):strings.Index(got, "packages:")]
	p := filepath.Join(t.TempDir(), "state.yaml")
	os.WriteFile(p, []byte(blocks), 0o644)
	res, err := nxyaml.LoadState(p, nil, templating.Host{Name: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	if _, blocks := edits(res); len(blocks) != 2 || !blocks[1].InPlace || blocks[1].Name != "adopted" {
		t.Fatalf("blocks = %+v", blocks)
	}
}

func TestStateEditAddBlockWithNoOptionsIsAddBlock(t *testing.T) {
	add := func(with bool) string {
		return editStateFile(t, handWritten, func(f *nxyaml.StateFile) error {
			if with {
				return f.AddBlockWith("/srv/shop/.htaccess", "adopted", "RewriteEngine On\n", nxyaml.BlockOptions{})
			}
			return f.AddBlock("/srv/shop/.htaccess", "adopted", "RewriteEngine On\n")
		})
	}
	if a, b := add(true), add(false); a != b {
		t.Fatalf("AddBlockWith:\n%s\nAddBlock:\n%s", a, b)
	}
}

func TestStateEditOnlyErrors(t *testing.T) {
	body := strings.Replace(handWritten, "      APP_ENV:   production\n", "      APP_ENV:   production\n    only: {APP_ENV: [prod]}\n", 1)
	for name, tc := range map[string]struct {
		edit func(*nxyaml.StateFile) error
		want string
	}{
		"a variable not in set": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyEnv("/srv/shop/.env", "MAIL_PORT", "prod")
			return err
		}, "env_files entry /srv/shop/.env does not set MAIL_PORT"},
		"other hosts already": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyEnv("/srv/shop/.env", "APP_ENV", "staging")
			return err
		}, "env_files entry /srv/shop/.env already limits APP_ENV to other hosts"},
		"no hosts": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyEnv("/srv/shop/.env", "APP_ENV")
			return err
		}, "only needs at least one host"},
		"an empty host": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyBlock("/srv/shop/.htaccess", "cache", "prod", " ")
			return err
		}, "only has an empty host name"},
		"no such block": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyBlock("/srv/shop/.htaccess", "other", "prod")
			return err
		}, "has no blocks entry with path /srv/shop/.htaccess and name other"},
		"no such env_files entry": {func(f *nxyaml.StateFile) error {
			_, err := f.OnlyEnv("/srv/other/.env", "A", "prod")
			return err
		}, "has no env_files entry with path /srv/other/.env"},
		"add a block with an empty only host": {func(f *nxyaml.StateFile) error {
			return f.AddBlockWith("/srv/shop/.htaccess", "adopted", "x\n", nxyaml.BlockOptions{Only: []string{""}})
		}, "only has an empty host name"},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "state.yaml")
			os.WriteFile(p, []byte(body), 0o644)
			f, err := nxyaml.OpenStateFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.edit(f); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), p+": ") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if err := f.Save(); err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(p); string(b) != body {
				t.Fatalf("a refused edit changed the file:\n%s", b)
			}
		})
	}
}

func TestStateEditOnlyBlockWithTwoBlocksOfAFileFindsItByName(t *testing.T) {
	body := "blocks:\n  - path: /a/.htaccess\n    name: one\n    content: |\n      x\n  - path: /a/.htaccess\n    name: two\n    content: |\n      y\n"
	got := editStateFile(t, body, func(f *nxyaml.StateFile) error {
		_, err := f.OnlyBlock("/a/.htaccess", "two", "prod")
		return err
	})
	if want := body + "    only: [prod]\n"; got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
