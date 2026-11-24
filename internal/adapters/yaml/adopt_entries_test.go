package yaml_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func TestAdoptEntriesMapEachRenderedEntryToTheFileAndPathAsWritten(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "state.yaml")
	inc := filepath.Join(dir, "shop", "shop.yaml")
	os.MkdirAll(filepath.Dir(inc), 0o755)
	os.WriteFile(root, []byte("include: [shop/shop.yaml]\nenv_files:\n  - path: /srv/{{ .Host.Name }}/.env\n    set: {A: '1'}\nblocks:\n  - path: /srv/app/.htaccess\n    name: cache\n    content: \"ExpiresActive On\\n\"\n    only: [staging]\n  - path: /srv/app/.htaccess\n    name: gzip\n    content: \"SetOutputFilter DEFLATE\\n\"\n    ignore: [Options -Indexes]\n"), 0o600)
	os.WriteFile(inc, []byte("env_files:\n  - path: /srv/shop/.env\n    set: {B: '2', C: '3'}\n    only: {B: [staging], C: [staging]}\n"), 0o600)

	got, err := nxyaml.AdoptEntries(root, nil, templating.Host{Name: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ section, file, path, name, resource string }
	want := []row{
		{"env_files", root, "/srv/{{ .Host.Name }}/.env", "", "env-file[/srv/prod/.env]"},
		{"env_files", inc, "/srv/shop/.env", "", ""}, // every variable is for staging
		{"blocks", root, "/srv/app/.htaccess", "cache", ""},
		{"blocks", root, "/srv/app/.htaccess", "gzip", "block[/srv/app/.htaccess#gzip]"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %+v", len(got), got)
	}
	for i, e := range got {
		r := row{e.Section, e.File, e.Path, e.Name, ""}
		if e.Resource != nil {
			r.resource = e.Resource.ID()
		}
		if r != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, r, want[i])
		}
	}
	// The block that reports carries the ignore list of its file, as in plan.
	b := got[3].Resource.(modules.Block)
	if !b.Report || strings.Join(b.Ignore, "|") != "Options -Indexes" {
		t.Fatalf("block = %+v", b)
	}
}

func TestAdoptEntriesReportLoadErrors(t *testing.T) {
	p := write(t, "env_files:\n  - path: /srv/app/.env\n")
	if _, err := nxyaml.AdoptEntries(p, nil, templating.Host{Name: "prod"}); err == nil || !strings.Contains(err.Error(), "needs set") {
		t.Fatalf("err = %v", err)
	}
}

func TestRenderBlockRendersSecretsOnlyAsSetEnvValues(t *testing.T) {
	content := "RewriteEngine On\nSetEnv APP_MODE {{ secret (printf \"%s.APP_MODE\" .Host.Name) }}\n"
	got, err := nxyaml.RenderBlock("shop.yaml", content, templating.Host{Name: "prod"}, mapSecrets{"prod.APP_MODE": "live mode"})
	if err != nil || got != "RewriteEngine On\nSetEnv APP_MODE \"live mode\"\n" {
		t.Fatalf("got %q err=%v", got, err)
	}
	_, err = nxyaml.RenderBlock("shop.yaml", "Header set X {{ secret \"k\" }}\n", templating.Host{Name: "prod"}, mapSecrets{"k": "v"})
	if err == nil || strings.Contains(err.Error(), "v\"") {
		t.Fatalf("err = %v", err)
	}
}

func TestStateEditIgnoreBlockAddsToTheNamedEntryOfAFileWithSeveralBlocks(t *testing.T) {
	body := "blocks:\n  - path: /srv/app/.htaccess\n    name: cache\n    content: |\n      ExpiresActive On\n  # second block\n  - path: /srv/app/.htaccess\n    name: gzip\n    content: |\n      SetOutputFilter DEFLATE\n"
	got := editStateFile(t, body, func(f *nxyaml.StateFile) error {
		if _, err := f.Ignore("blocks", "/srv/app/.htaccess", "x"); err == nil {
			t.Error("Ignore found one entry in a file with two blocks entries")
		}
		n, err := f.IgnoreBlock("/srv/app/.htaccess", "cache", "Options -Indexes", "SetEnv APP_MODE", "Options -Indexes")
		if n != 2 {
			t.Errorf("added %d, want 2", n)
		}
		return err
	})
	want := strings.Replace(body, "      ExpiresActive On\n", "      ExpiresActive On\n    ignore:\n      - Options -Indexes\n      - SetEnv APP_MODE\n", 1)
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStateEditIgnoreBlockNeedsTheEntry(t *testing.T) {
	editStateFile(t, "blocks:\n  - path: /srv/app/.htaccess\n    name: cache\n    content: \"x\\n\"\n", func(f *nxyaml.StateFile) error {
		_, err := f.IgnoreBlock("/srv/app/.htaccess", "gzip", "y")
		if err == nil || !strings.Contains(err.Error(), "has no blocks entry with path /srv/app/.htaccess and name gzip") {
			t.Errorf("err = %v", err)
		}
		return nil
	})
}
