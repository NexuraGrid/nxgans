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

// writeTree writes files (path relative to a temp dir -> content) and returns
// the path of state.yaml in that dir.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "state.yaml")
}

func resourceIDs(t *testing.T, state string, host templating.Host) []string {
	t.Helper()
	res, err := nxyaml.LoadState(state, nil, host)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	return ids
}

func TestLoadStateIncludeAppendsOwnEntriesThenIncludedFilesInOrder(t *testing.T) {
	state := writeTree(t, map[string]string{
		"state.yaml": `
include:
  - modules/a.yaml
  - modules/b.yaml
packages:
  - name: git
`,
		"modules/a.yaml": `
include:
  - sub/c.yaml          # relative to modules/a.yaml
packages:
  - name: curl
`,
		"modules/sub/c.yaml": `
packages:
  - name: jq
`,
		"modules/b.yaml": `
packages:
  - name: rsync
`,
	})
	got := strings.Join(resourceIDs(t, state, templating.Host{}), " ")
	want := "package[git] package[curl] package[jq] package[rsync]"
	if got != want {
		t.Fatalf("ids = %s, want %s", got, want)
	}
	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
}

func TestLoadStateIncludeResolvesRelativeFilesAgainstTheIncludedFile(t *testing.T) {
	state := writeTree(t, map[string]string{
		"state.yaml": "include: [modules/web/web.yaml]\n",
		"modules/web/web.yaml": `
templates:
  - path: /srv/web/.env
    src: web.env.tmpl
compose:
  - name: web
    file: compose.yml
`,
		"modules/web/web.env.tmpl": "APP_URL=https://web.example.com\n",
		"modules/web/compose.yml":  "services:\n  web:\n    image: nginx:1.27\n",
	})
	res, err := nxyaml.LoadState(state, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	var tpl *modules.Template
	for _, r := range res {
		if v, ok := r.(modules.Template); ok {
			tpl = &v
		}
	}
	if tpl == nil || string(tpl.Content) != "APP_URL=https://web.example.com\n" {
		t.Fatalf("template = %+v", tpl)
	}
	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
}

func TestLoadStateIncludeWorksForWindowsHosts(t *testing.T) {
	state := writeTree(t, map[string]string{
		"state.yaml": "include: [win.yaml]\n",
		"win.yaml": `
files:
  - path: C:\app
    state: directory
`,
	})
	got := resourceIDs(t, state, templating.Host{OS: nxyaml.OSWindows})
	if len(got) != 1 || !strings.Contains(got[0], `C:\app`) {
		t.Fatalf("ids = %v", got)
	}
}

func TestLoadStateIncludeErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"missing file": {
			files: map[string]string{"state.yaml": "include: [nope.yaml]\n"},
			want:  "include nope.yaml:",
		},
		"cycle": {
			files: map[string]string{
				"state.yaml": "include: [a.yaml]\n",
				"a.yaml":     "include: [b.yaml]\n",
				"b.yaml":     "include: [a.yaml]\n",
			},
			want: "include cycle: a.yaml -> b.yaml -> a.yaml",
		},
		"included twice": {
			files: map[string]string{
				"state.yaml": "include: [a.yaml, b.yaml]\n",
				"a.yaml":     "include: [b.yaml]\n",
				"b.yaml":     "packages: [{name: jq}]\n",
			},
			want: "b.yaml is included more than once",
		},
		"template in path": {
			files: map[string]string{"state.yaml": "include: ['{{ .Host.Name }}.yaml']\n"},
			want:  `include "{{ .Host.Name }}.yaml": include paths cannot use {{ }}`,
		},
		"duplicate across files": {
			files: map[string]string{
				"state.yaml": "include: [a.yaml]\npackages: [{name: jq}]\n",
				"a.yaml":     "packages: [{name: jq}]\n",
			},
			want: `duplicate package entry "jq"`,
		},
		"unknown field in an included file": {
			files: map[string]string{
				"state.yaml": "include: [a.yaml]\n",
				"a.yaml":     "pakages: []\n",
			},
			want: "a.yaml:",
		},
	} {
		t.Run(name, func(t *testing.T) {
			state := writeTree(t, tc.files)
			for _, load := range []func() error{
				func() error { _, err := nxyaml.LoadState(state, nil, templating.Host{}); return err },
				func() error { return nxyaml.CheckState(state) },
			} {
				err := load()
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("err = %v, want it to contain %q", err, tc.want)
				}
			}
		})
	}
}
