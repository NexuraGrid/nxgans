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
		"files":      "files:\n  - path: C:/x\n",
		"templates":  "templates:\n  - path: C:/x\n    src: a.tmpl\n",
		"sudoers":    "sudoers:\n  - name: ops\n    user: juan\n    commands: [/bin/true]\n",
		"appimages":  "appimages:\n  - name: tool\n    state: absent\n",
		"repos":      "repos:\n  - path: /srv/app\n    url: https://github.com/acme/app.git\n    ref: main\n    owner: deploy\n",
		"containers": "containers:\n  - name: web\n    image: nginx:1\n",
	}
	for section, body := range cases {
		os.WriteFile(state, []byte(body), 0o600)

		_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows"})

		want := section + " is not supported on windows hosts yet (only packages; use a separate state file for Windows hosts)"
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
