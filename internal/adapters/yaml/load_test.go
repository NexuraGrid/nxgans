package yaml_test

import (
	"os"
	"path/filepath"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadStateOrdersResourcesSafely(t *testing.T) {
	p := write(t, `
groups:
  - name: old
    state: absent
  - name: docker
    not_members: [juan]
users:
  - name: juan
    groups: [developers]
files:
  - path: /var/www/app/.env
    owner: root
    group: www-data
    mode: 0640
sudoers:
  - name: restart-nginx
    user: juan
    nopasswd: true
    commands: [/usr/bin/systemctl restart nginx]
`)
	res, err := nxyaml.LoadState(p)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	want := []string{"group[docker]", "user[juan]", "membership[docker]", "file[/var/www/app/.env]", "sudoers[restart-nginx]", "group[old]"}
	if len(ids) != len(want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("got %v, want %v", ids, want)
		}
	}
	if f := res[3].(modules.File); f.Mode != "0640" {
		t.Fatalf("unquoted octal mode must be kept as written, got %q", f.Mode)
	}
}

func TestLoadStateRejectsUnknownFields(t *testing.T) {
	p := write(t, "users:\n  - name: juan\n    gruops: [x]\n")
	if _, err := nxyaml.LoadState(p); err == nil {
		t.Fatal("expected typo to be rejected")
	}
}

func TestLoadInventoryAppliesDefaults(t *testing.T) {
	p := write(t, `
defaults:
  user: admin
  key: /keys/id
  known_hosts: /keys/known
  become: true
hosts:
  - name: web1
    address: 10.0.0.5
  - name: web2
    address: 10.0.0.6
    user: deploy
    port: 2222
`)
	hosts, err := nxyaml.LoadInventory(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].User != "admin" || !hosts[0].Become || hosts[0].Port != 22 ||
		hosts[1].User != "deploy" || hosts[1].Port != 2222 || hosts[1].KeyFile != "/keys/id" {
		t.Fatalf("unexpected hosts: %+v", hosts)
	}
}

func TestLoadInventoryRequiresNameAndAddress(t *testing.T) {
	p := write(t, "hosts:\n  - name: web1\n")
	if _, err := nxyaml.LoadInventory(p); err == nil {
		t.Fatal("expected missing address error")
	}
}

func TestLoadStateRejectsDuplicateEntries(t *testing.T) {
	cases := []string{
		"users:\n  - name: juan\n  - name: juan\n    shell: /bin/sh\n",
		"groups:\n  - name: docker\n  - name: docker\n    state: absent\n",
		"files:\n  - path: /a\n    mode: \"0640\"\n  - path: /a\n    mode: \"0600\"\n",
		"sudoers:\n  - name: x\n    user: a\n    commands: [/bin/a]\n  - name: x\n    user: b\n    commands: [/bin/b]\n",
	}
	for _, body := range cases {
		if _, err := nxyaml.LoadState(write(t, body)); err == nil {
			t.Fatalf("expected duplicate to be rejected:\n%s", body)
		}
	}
}
