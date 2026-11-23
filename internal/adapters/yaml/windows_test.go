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

func TestLoadInventoryOSDefaultsToLinux(t *testing.T) {
	p := write(t, "hosts:\n  - name: web1\n    address: 10.0.0.5\n")

	hosts, err := nxyaml.LoadInventory(p)

	if err != nil || hosts[0].OS != "linux" || hosts[0].User != "root" {
		t.Fatalf("hosts=%+v err=%v", hosts, err)
	}
}

func TestLoadInventoryWindowsHosts(t *testing.T) {
	p := write(t, `
defaults:
  os: windows
hosts:
  - name: win1
    address: 10.0.0.7
  - name: win2
    address: 10.0.0.8
    user: ops
  - name: web1
    address: 10.0.0.5
    os: linux
`)
	hosts, err := nxyaml.LoadInventory(p)

	if err != nil {
		t.Fatal(err)
	}
	if hosts[0].OS != "windows" || hosts[0].User != "Administrator" {
		t.Fatalf("win1 = %+v, want os windows and user Administrator", hosts[0])
	}
	if hosts[1].OS != "windows" || hosts[1].User != "ops" {
		t.Fatalf("win2 = %+v", hosts[1])
	}
	if hosts[2].OS != "linux" || hosts[2].User != "root" {
		t.Fatalf("web1 = %+v, want linux and root", hosts[2])
	}
}

func TestLoadInventoryRejectsUnknownOS(t *testing.T) {
	p := write(t, "hosts:\n  - name: mac1\n    address: 10.0.0.9\n    os: macos\n")

	_, err := nxyaml.LoadInventory(p)

	if err == nil || !strings.Contains(err.Error(), `host mac1: os must be linux or windows, got "macos"`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadInventoryRejectsBecomeOnWindows(t *testing.T) {
	for _, body := range []string{
		"hosts:\n  - name: win1\n    address: 10.0.0.7\n    os: windows\n    become: true\n",
		"defaults:\n  become: true\nhosts:\n  - name: win1\n    address: 10.0.0.7\n    os: windows\n",
	} {
		_, err := nxyaml.LoadInventory(write(t, body))

		if err == nil || !strings.Contains(err.Error(), "host win1: become is not supported on windows hosts (connect as an Administrator user instead)") {
			t.Fatalf("err=%v for:\n%s", err, body)
		}
	}
}

func TestLoadStateRefusesSectionsWithoutWindowsSupport(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "a.tmpl"), []byte("x"), 0o600)
	cases := map[string]string{
		"users":      "users:\n  - name: juan\n",
		"groups":     "groups:\n  - name: ops\n",
		"sudoers":    "sudoers:\n  - name: ops\n    user: juan\n    commands: [/bin/true]\n",
		"appimages":  "appimages:\n  - name: tool\n    state: absent\n",
		"repos":      "repos:\n  - path: /srv/app\n    url: https://github.com/acme/app.git\n    ref: main\n    owner: deploy\n",
		"containers": "containers:\n  - name: web\n    image: nginx:1\n",
	}
	for section, body := range cases {
		os.WriteFile(state, []byte(body), 0o600)

		_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

		want := section + " is not supported on windows hosts yet (only packages, files, templates, env_files and blocks; use a separate state file for Windows hosts)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err=%v, want %q", section, err, want)
		}
	}
}

func TestLoadStateLinuxHostIgnoresWindowsRules(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("users:\n  - name: juan\npackages:\n  - name: nginx\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "web1", OS: "linux"})

	if err != nil || len(res) != 2 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if _, ok := res[0].(modules.Package); !ok {
		t.Fatalf("linux packages stay system packages, got %T", res[0])
	}
}

func TestLoadStateWindowsPackagesUseWinget(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("packages:\n  - name: Git.Git\n    version: 2.47.0\n  - name: Mozilla.Firefox\n    state: absent\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

	if err != nil || len(res) != 2 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if p, ok := res[0].(modules.WinPackage); !ok || p.Name != "Git.Git" || p.Version != "2.47.0" {
		t.Fatalf("got %#v", res[0])
	}
	if p, ok := res[1].(modules.WinPackage); !ok || p.State != "absent" {
		t.Fatalf("got %#v", res[1])
	}
	os.WriteFile(state, []byte("packages:\n  - name: org.mozilla.firefox\n    manager: flatpak\n"), 0o600)
	if _, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"}); err == nil || !strings.Contains(err.Error(), `package "org.mozilla.firefox": manager flatpak is not available on windows hosts`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadStateWindowsFiles(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte(`packages:
  - name: Git.Git
files:
  - path: c:/app/data
    state: directory
    owner: Usuario
  - path: 'C:\app\config.ini'
    owner: 'BUILTIN\Administradores'
`), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

	if err != nil || len(res) != 3 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if _, ok := res[0].(modules.WinPackage); !ok {
		t.Fatalf("packages run first, got %T", res[0])
	}
	if f, ok := res[1].(modules.WinFile); !ok || f != (modules.WinFile{Path: `C:\app\data`, Owner: "Usuario", State: "directory"}) {
		t.Fatalf("got %#v", res[1])
	}
	if f, ok := res[2].(modules.WinFile); !ok || f != (modules.WinFile{Path: `C:\app\config.ini`, Owner: `BUILTIN\Administradores`}) {
		t.Fatalf("got %#v", res[2])
	}
}

func TestLoadStateWindowsFilesErrors(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	cases := map[string]string{
		"files:\n  - path: C:/app/x\n    mode: \"0640\"\n":                               `file C:\app\x: mode is not supported on windows hosts (permissions are inherited from the parent folder)`,
		"files:\n  - path: C:/app/x\n    group: ops\n":                                   `file C:\app\x: group is not supported on windows hosts (permissions are inherited from the parent folder)`,
		"files:\n  - path: app/x\n    owner: Usuario\n":                                  `file app/x: path must be an absolute Windows path with a drive letter (for example C:\app\config.ini), got "app/x"`,
		"files:\n  - path: C:/App/x\n    owner: a\n  - path: c:\\app\\X\n    owner: b\n": `duplicate file entry "c:\\app\\X" (Windows paths are case-insensitive; same as "C:/App/x")`,
	}
	for body, want := range cases {
		os.WriteFile(state, []byte(body), 0o600)

		_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err=%v\nwant %s", body, err, want)
		}
	}
}

func TestLoadStateWindowsTemplates(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "app.ini.tmpl"), []byte("host={{ .Host.Name }} os={{ .Host.OS }} port={{ .Vars.port }}\n"), 0o600)
	os.WriteFile(state, []byte(`files:
  - path: C:/App
    state: directory
templates:
  - path: c:/app/app.ini
    src: app.ini.tmpl
    owner: Usuario
    vars:
      port: "8080"
  - path: D:/other/app.ini
    src: app.ini.tmpl
    vars:
      port: "9090"
`), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

	if err != nil || len(res) != 3 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if _, ok := res[0].(modules.WinFile); !ok {
		t.Fatalf("files run before templates, got %T", res[0])
	}
	tp, ok := res[1].(modules.WinTemplate)
	if !ok || tp.Path != `C:\app\app.ini` || tp.Owner != "Usuario" || tp.Source != "app.ini.tmpl" || tp.Dir != `C:\App` || string(tp.Content) != "host=win1 os=windows port=8080\n" {
		t.Fatalf("got %#v (content %q)", res[1], tp.Content)
	}
	if other := res[2].(modules.WinTemplate); other.Dir != "" {
		t.Fatalf("no files entry creates D:\\other, got Dir %q", other.Dir)
	}
}

func TestLoadStateWindowsTemplatesErrors(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "a.tmpl"), []byte("x"), 0o600)
	cases := map[string]string{
		"templates:\n  - path: C:/app/x\n    src: a.tmpl\n    mode: \"0600\"\n":                       `template C:\app\x: mode is not supported on windows hosts (permissions are inherited from the parent folder)`,
		"templates:\n  - path: C:/app/x\n    src: a.tmpl\n    group: ops\n":                           `template C:\app\x: group is not supported on windows hosts (permissions are inherited from the parent folder)`,
		"templates:\n  - path: C:/app/x\n":                                                            `template for C:/app/x needs src`,
		"files:\n  - path: C:/app/x\n    owner: a\ntemplates:\n  - path: c:/APP/x\n    src: a.tmpl\n": `duplicate file entry "c:/APP/x" (Windows paths are case-insensitive; same as "C:/app/x")`,
	}
	for body, want := range cases {
		os.WriteFile(state, []byte(body), 0o600)

		_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err=%v\nwant %s", body, err, want)
		}
	}
}

func TestLoadStateWindowsEdits(t *testing.T) {
	state := writeState(t, `files:
  - path: C:\inetpub\orbis
    owner: Administradores
env_files:
  - path: c:/inetpub/orbis/api/.env
    set:
      DB_PASSWORD: '{{ secret "orbis.db" }}'
blocks:
  - path: 'C:\inetpub\orbis\.htaccess'
    name: cache
    content: |
      ExpiresActive On
  - path: 'C:\inetpub\orbis\.htaccess'
    name: security
    comment: '#'
    position: top
    content: |
      Options -Indexes
`)

	res, err := nxyaml.LoadState(state, mapSecrets{"orbis.db": "pw"}, templating.Host{Name: "orbis", OS: "windows"})

	if err != nil || len(res) != 4 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if _, ok := res[0].(modules.WinFile); !ok {
		t.Fatalf("files run before edits, got %T", res[0])
	}
	env, ok := res[1].(modules.EnvFile)
	if !ok || env.Path != `C:\inetpub\orbis\api\.env` || !env.Windows || env.Set["DB_PASSWORD"] != "pw" {
		t.Fatalf("got %#v", res[1])
	}
	b, ok := res[3].(modules.Block)
	if !ok || b.Path != `C:\inetpub\orbis\.htaccess` || !b.Windows || b.Name != "security" || !b.Top || b.Content != "Options -Indexes\n" {
		t.Fatalf("got %#v", res[3])
	}
}

func TestLoadStateWindowsEditErrors(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"relative path": {"env_files:\n  - path: app/.env\n    set: {A: '1'}\n",
			`env_files app/.env: path must be an absolute Windows path`},
		"env file twice in another case": {"env_files:\n  - path: C:\\app\\.env\n    set: {A: '1'}\n  - path: c:\\APP\\.env\n    set: {B: '2'}\n",
			`duplicate env_files entry "c:\\APP\\.env" (Windows paths are case-insensitive; same as "C:\\app\\.env")`},
		"block twice in another case": {"blocks:\n  - {path: 'C:\\app\\.htaccess', name: cache, content: x}\n  - {path: 'c:\\app\\.HTACCESS', name: cache, content: y}\n",
			`duplicate block entry "c:\\app\\.HTACCESS#cache" (Windows paths are case-insensitive; same as "C:\\app\\.htaccess#cache")`},
		"env file without set": {"env_files:\n  - path: C:\\app\\.env\n",
			`env_files C:\app\.env: needs set`},
		"edit of a templated file": {"templates:\n  - {path: 'C:\\app\\.env', src: a.tmpl}\nenv_files:\n  - path: c:\\app\\.ENV\n    set: {A: '1'}\n",
			`env_files c:\app\.ENV: the path is also written by files or templates`},
	} {
		t.Run(name, func(t *testing.T) {
			state := writeState(t, tc.body)
			os.WriteFile(filepath.Join(filepath.Dir(state), "a.tmpl"), []byte("x"), 0o600)
			_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoadStateWindowsBlockNamesKeepTheirCase(t *testing.T) {
	// As on Linux, Cache and cache are two blocks; only the path ignores case.
	state := writeState(t, "blocks:\n  - {path: 'C:\\app\\.htaccess', name: Cache, content: x}\n  - {path: 'c:\\APP\\.htaccess', name: cache, content: y}\n")
	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})
	if err != nil || len(res) != 2 {
		t.Fatalf("res=%v err=%v", res, err)
	}
}
