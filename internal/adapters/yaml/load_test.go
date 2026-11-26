package yaml_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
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
repos:
  - path: /var/www/app
    url: https://github.com/acme/app.git
    ref: v1.0.0
    owner: juan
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
	res, err := nxyaml.LoadState(p, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	want := []string{"group[docker]", "user[juan]", "membership[docker]", "repo-key[/var/www/app]", "repo[/var/www/app]", "file[/var/www/app/.env]", "sudoers[restart-nginx]", "group[old]"}
	if len(ids) != len(want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("got %v, want %v", ids, want)
		}
	}
	if r := res[4].(modules.Repo); r.URL != "https://github.com/acme/app.git" || r.Ref != "v1.0.0" || r.Owner != "juan" {
		t.Fatalf("got %+v", r)
	}
	if f := res[5].(modules.File); f.Mode != "0640" {
		t.Fatalf("unquoted octal mode must be kept as written, got %q", f.Mode)
	}
}

func TestLoadStateRejectsUnknownFields(t *testing.T) {
	p := write(t, "users:\n  - name: juan\n    gruops: [x]\n")
	if _, err := nxyaml.LoadState(p, nil, templating.Host{}); err == nil {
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
		"repos:\n  - path: /srv/a\n    ref: main\n  - path: /srv/a\n    ref: v1\n",
		"sudoers:\n  - name: x\n    user: a\n    commands: [/bin/a]\n  - name: x\n    user: b\n    commands: [/bin/b]\n",
	}
	for _, body := range cases {
		if _, err := nxyaml.LoadState(write(t, body), nil, templating.Host{}); err == nil {
			t.Fatalf("expected duplicate to be rejected:\n%s", body)
		}
	}
}

func TestLoadStatePackagesRunFirst(t *testing.T) {
	p := write(t, `
users:
  - name: juan
packages:
  - name: nginx
  - name: telnet
    state: absent
  - name: curl
    version: 7.88.1-10
`)
	res, err := nxyaml.LoadState(p, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 4 || res[0].ID() != "package[nginx]" || res[2].ID() != "package[curl]" || res[3].ID() != "user[juan]" {
		t.Fatalf("unexpected order: %v", res)
	}
	if c := res[2].(modules.Package); c.Version != "7.88.1-10" {
		t.Fatalf("version not loaded: %+v", c)
	}
}

func TestLoadStateFlatpaksRunRightAfterSystemPackages(t *testing.T) {
	p := write(t, `
users:
  - name: juan
packages:
  - name: org.mozilla.firefox
    manager: flatpak
  - name: flatpak
  - name: com.example.App
    manager: flatpak
    remote: mycorp
    state: absent
`)
	res, err := nxyaml.LoadState(p, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	want := []string{"package[flatpak]", "flatpak[org.mozilla.firefox]", "flatpak[com.example.App]", "user[juan]"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
	if f := res[2].(modules.Flatpak); f.Remote != "mycorp" || f.State != "absent" {
		t.Fatalf("fields not loaded: %+v", f)
	}
}

func TestLoadStateRejectsBadPackageManagerFields(t *testing.T) {
	for _, body := range []string{
		"packages:\n  - name: nginx\n    manager: snap\n",
		"packages:\n  - name: nginx\n    remote: flathub\n",
		"packages:\n  - name: org.mozilla.firefox\n    manager: flatpak\n    version: \"1.0\"\n",
		"packages:\n  - name: org.mozilla.firefox\n    manager: flatpak\n  - name: org.mozilla.firefox\n    manager: flatpak\n",
	} {
		if _, err := nxyaml.LoadState(write(t, body), nil, templating.Host{}); err == nil {
			t.Errorf("expected an error for:\n%s", body)
		}
	}
}

func TestLoadStateSystemManagerIsTheDefault(t *testing.T) {
	res, err := nxyaml.LoadState(write(t, "packages:\n  - name: nginx\n    manager: system\n"), nil, templating.Host{})
	if err != nil || len(res) != 1 || res[0].ID() != "package[nginx]" {
		t.Fatalf("got %v err=%v", res, err)
	}
}

func TestLoadStateAppImagesRunAfterPackages(t *testing.T) {
	p := write(t, `
users:
  - name: juan
appimages:
  - name: tool
    url: https://example.com/tool.AppImage
    sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  - name: old
    state: absent
packages:
  - name: curl
`)
	res, err := nxyaml.LoadState(p, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	want := []string{"package[curl]", "appimage[tool]", "appimage[old]", "user[juan]"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
	if a := res[1].(modules.AppImage); a.URL != "https://example.com/tool.AppImage" || len(a.SHA256) != 64 {
		t.Fatalf("fields not loaded: %+v", a)
	}
}

func TestLoadStateRejectsDuplicateAppImage(t *testing.T) {
	if _, err := nxyaml.LoadState(write(t, "appimages:\n  - name: tool\n    state: absent\n  - name: tool\n    state: absent\n"), nil, templating.Host{}); err == nil {
		t.Fatal("expected duplicate appimage to be rejected")
	}
}

func TestLoadStateRejectsDuplicatePackage(t *testing.T) {
	if _, err := nxyaml.LoadState(write(t, "packages:\n  - name: nginx\n  - name: nginx\n    state: absent\n"), nil, templating.Host{}); err == nil {
		t.Fatal("expected duplicate package to be rejected")
	}
}

func TestLoadStateDockerSections(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "stacks"), 0o700)
	os.WriteFile(filepath.Join(dir, "stacks", "shop.yaml"), []byte("services:\n  web:\n    image: nginx\n"), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte(`
compose:
  - name: shop
    file: stacks/shop.yaml
    env: {POSTGRES_PASSWORD: s3cret}
containers:
  - name: web
    image: nginx:1.27
    restart: unless-stopped
    ports: ["8080:80"]
    volumes: ["/srv/html:/usr/share/nginx/html:ro"]
    env: {APP_ENV: prod}
    command: [nginx, -g, daemon off;]
sudoers:
  - name: x
    user: juan
    commands: [/bin/true]
`), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].ID() != "sudoers[x]" || res[1].ID() != "container[web]" || res[2].ID() != "compose[shop]" {
		t.Fatalf("unexpected order: %v", res)
	}
	c := res[1].(modules.Container)
	if c.Image != "nginx:1.27" || c.Env["APP_ENV"] != "prod" || len(c.Command) != 3 || c.Ports[0] != "8080:80" {
		t.Fatalf("container not loaded: %+v", c)
	}
	s := res[2].(modules.ComposeStack)
	if string(s.Compose) != "services:\n  web:\n    image: nginx\n" || s.Env["POSTGRES_PASSWORD"] != "s3cret" {
		t.Fatalf("compose not loaded: %+v", s)
	}
}

func TestLoadStateComposeFileMustExist(t *testing.T) {
	_, err := nxyaml.LoadState(write(t, "compose:\n  - name: shop\n    file: nope.yaml\n"), nil, templating.Host{})
	if err == nil {
		t.Fatal("expected missing compose file error")
	}
}

func TestLoadStateRejectsDuplicateContainerAndStack(t *testing.T) {
	for _, body := range []string{
		"containers:\n  - name: web\n    image: a\n  - name: web\n    image: b\n",
		"compose:\n  - name: s\n    state: absent\n  - name: s\n    state: absent\n",
	} {
		if _, err := nxyaml.LoadState(write(t, body), nil, templating.Host{}); err == nil {
			t.Fatalf("expected duplicate rejected:\n%s", body)
		}
	}
}

type fakeSecrets map[string]string

func (f fakeSecrets) Secret(_ context.Context, k string) (string, error) {
	if v, ok := f[k]; ok {
		return v, nil
	}
	return "", ports.ErrSecretNotFound
}

func TestLoadStateRendersTemplatesWithVarsAndSecrets(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "templates"), 0o700)
	os.WriteFile(filepath.Join(dir, "templates", "app.env.tmpl"), []byte("APP_ENV={{ .Vars.env }}\nDB_PASSWORD={{ secret \"db.password\" }}\n"), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte(`
sudoers:
  - name: x
    user: juan
    commands: [/bin/true]
templates:
  - path: /var/www/app/.env
    src: templates/app.env.tmpl
    owner: root
    group: www-data
    mode: "0640"
    vars: {env: prod}
files:
  - path: /var/www/app
    owner: root
`), 0o600)

	res, err := nxyaml.LoadState(state, fakeSecrets{"db.password": "s3cret"}, templating.Host{})

	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].ID() != "file[/var/www/app]" || res[1].ID() != "template[/var/www/app/.env]" || res[2].ID() != "sudoers[x]" {
		t.Fatalf("unexpected order: %v", res)
	}
	tpl := res[1].(modules.Template)
	if string(tpl.Content) != "APP_ENV=prod\nDB_PASSWORD=s3cret\n" || tpl.Mode != "0640" || tpl.Source != "templates/app.env.tmpl" {
		t.Fatalf("template not rendered: %+v", tpl)
	}
}

func TestLoadStateTemplateMissingSecretFails(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte(`{{ secret "db.password" }}`), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)
	if _, err := nxyaml.LoadState(state, fakeSecrets{}, templating.Host{}); err == nil {
		t.Fatal("expected missing secret error")
	}
}

func TestLoadStateRejectsFileAndTemplateForSamePath(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte("x"), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("files:\n  - path: /etc/x\n    mode: \"0600\"\ntemplates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)
	if _, err := nxyaml.LoadState(state, nil, templating.Host{}); err == nil {
		t.Fatal("expected duplicate path rejected")
	}
}

func TestLoadInventoryMergesDefaultAndHostVars(t *testing.T) {
	p := write(t, `
defaults:
  vars: {env: prod, region: eu}
hosts:
  - name: web1
    address: 10.0.0.5
    vars: {region: us, server_name: web1.example.com}
  - name: web2
    address: 10.0.0.6
`)
	hosts, err := nxyaml.LoadInventory(p)
	if err != nil {
		t.Fatal(err)
	}
	w1, w2 := hosts[0].Vars, hosts[1].Vars
	if w1["env"] != "prod" || w1["region"] != "us" || w1["server_name"] != "web1.example.com" || w2["region"] != "eu" || len(w2) != 2 {
		t.Fatalf("web1=%v web2=%v", w1, w2)
	}
}

func TestLoadStateRendersTemplatesForTheGivenHost(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "vhost.tmpl"), []byte("ServerName {{ .Host.Vars.server_name }}\n"), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: vhost.tmpl\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "web1", Vars: map[string]string{"server_name": "web1.example.com"}})

	if err != nil || string(res[0].(modules.Template).Content) != "ServerName web1.example.com\n" {
		t.Fatalf("got %v err=%v", res, err)
	}
}

func TestLoadInventoryGroupVarsPrecedence(t *testing.T) {
	p := write(t, `
defaults:
  vars: {env: prod, tier: default, region: eu}
groups:
  web:
    vars: {tier: web, port: "80"}
  us:
    vars: {region: us, port: "8080"}
  plain: {}
hosts:
  - name: web1
    address: 10.0.0.5
    groups: [web, us]
    vars: {port: "9000"}
  - name: web2
    address: 10.0.0.6
    groups: [us, web, plain]
  - name: db1
    address: 10.0.0.7
`)
	hosts, err := nxyaml.LoadInventory(p)
	if err != nil {
		t.Fatal(err)
	}
	w1, w2, db := hosts[0], hosts[1], hosts[2]
	// defaults < groups in host order < host
	if w1.Vars["tier"] != "web" || w1.Vars["region"] != "us" || w1.Vars["port"] != "9000" || w1.Vars["env"] != "prod" {
		t.Fatalf("web1 vars %v", w1.Vars)
	}
	if w2.Vars["port"] != "80" || w2.Vars["region"] != "us" {
		t.Fatalf("web2: later group wins, got %v", w2.Vars)
	}
	if db.Vars["tier"] != "default" || len(db.Groups) != 0 || len(w2.Groups) != 3 || w1.Groups[0] != "web" {
		t.Fatalf("db=%v w1=%v w2=%v", db, w1.Groups, w2.Groups)
	}
}

func TestLoadInventoryRejectsUndefinedOrInvalidGroups(t *testing.T) {
	cases := map[string]string{
		"undefined": "hosts:\n  - name: a\n    address: 1.1.1.1\n    groups: [wbe]\n",
		"bad name":  "groups:\n  \"we b\": {}\nhosts:\n  - name: a\n    address: 1.1.1.1\n",
		"repeated":  "groups:\n  web: {}\nhosts:\n  - name: a\n    address: 1.1.1.1\n    groups: [web, web]\n",
	}
	for name, body := range cases {
		if _, err := nxyaml.LoadInventory(write(t, body)); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
	_, err := nxyaml.LoadInventory(write(t, cases["undefined"]))
	if !strings.Contains(err.Error(), `"wbe"`) || !strings.Contains(err.Error(), "groups:") {
		t.Fatalf("error should name the group and where to define it: %v", err)
	}
}

func TestLoadInventoryReportsFirstInvalidGroupDeterministically(t *testing.T) {
	p := write(t, "groups:\n  \"z z\": {}\n  \"a a\": {}\n  \"m m\": {}\nhosts:\n  - name: a\n    address: 1.1.1.1\n")
	for i := 0; i < 20; i++ {
		_, err := nxyaml.LoadInventory(p)
		if err == nil || !strings.Contains(err.Error(), `"a a"`) {
			t.Fatalf("run %d: got %v", i, err)
		}
	}
}

func TestLoadInventoryProxyCommandAndJump(t *testing.T) {
	p := write(t, `
defaults:
  proxy_command: cloudflared access ssh --hostname %h
hosts:
  - name: web
    address: ssh.example.com
  - name: db
    address: 10.0.0.5
    proxy_command: ""
    jump: ops@bastion.example.com:2200
  - name: direct
    address: 10.0.0.6
    proxy_command: none
`)
	hosts, err := nxyaml.LoadInventory(p)
	if err != nil {
		t.Fatal(err)
	}
	if hosts[0].ProxyCommand != "cloudflared access ssh --hostname %h" || hosts[0].Jump != "" {
		t.Fatalf("web: %+v", hosts[0])
	}
	if hosts[1].ProxyCommand != "" || hosts[1].Jump != "ops@bastion.example.com:2200" {
		t.Fatalf("db: a host jump replaces the default proxy_command: %+v", hosts[1])
	}
	if hosts[2].ProxyCommand != "" {
		t.Fatalf("direct: proxy_command none disables the default: %+v", hosts[2])
	}
}

func TestLoadInventoryRejectsProxyCommandWithJump(t *testing.T) {
	p := write(t, "hosts:\n  - name: web\n    address: x\n    proxy_command: nc %h %p\n    jump: bastion\n")
	if _, err := nxyaml.LoadInventory(p); err == nil || !strings.Contains(err.Error(), "proxy_command or jump") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadStateFilesDirectoryState(t *testing.T) {
	res, err := nxyaml.LoadState(write(t, "files:\n  - path: /srv/app\n    state: directory\n    mode: \"0755\"\n"), nil, templating.Host{})
	if err != nil || len(res) != 1 {
		t.Fatalf("got %v err=%v", res, err)
	}
	if f := res[0].(modules.File); f.State != "directory" || f.Mode != "0755" {
		t.Fatalf("fields not loaded: %+v", f)
	}
}

const deployKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE=\n-----END OPENSSH PRIVATE KEY-----"

func TestLoadStatePrivateGitHubRepoUsesItsDeployKey(t *testing.T) {
	p := write(t, "repos:\n  - path: /srv/app\n    url: git@github.com:acme/app.git\n    ref: main\n    owner: deploy\n    deploy_key: github.app\n")

	res, err := nxyaml.LoadState(p, fakeSecrets{"github.app": deployKey}, templating.Host{})

	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].ID() != "repo-key[/srv/app]" || res[1].ID() != "repo[/srv/app]" {
		t.Fatalf("got %v", res)
	}
	k := res[0].(modules.RepoKey)
	if string(k.Key) != deployKey+"\n" || string(k.KnownHosts) != modules.GitHubKnownHosts || k.Owner != "deploy" {
		t.Fatalf("got %+v", k)
	}
	if r := res[1].(modules.Repo); r.Key == nil || !reflect.DeepEqual(*r.Key, k) {
		t.Fatalf("repo does not use its key: %+v", r)
	}
}

func TestLoadStatePrivateRepoReadsKnownHostsFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "known_hosts"), []byte("[git.acme.test]:2222 ssh-ed25519 AAAA\n"), 0o600)
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(state, []byte("repos:\n  - path: /srv/app\n    url: ssh://git@git.acme.test:2222/acme/app.git\n    ref: main\n    owner: deploy\n    deploy_key: acme.app\n    known_hosts: known_hosts\n"), 0o600)

	res, err := nxyaml.LoadState(state, fakeSecrets{"acme.app": deployKey + "\n"}, templating.Host{})

	if err != nil {
		t.Fatal(err)
	}
	if k := res[0].(modules.RepoKey); string(k.KnownHosts) != "[git.acme.test]:2222 ssh-ed25519 AAAA\n" || string(k.Key) != deployKey+"\n" {
		t.Fatalf("got %+v", k)
	}
}

// A public repo still gets its own repo-key, which removes a key left by an
// earlier deploy_key of that same entry.
func TestLoadStatePublicRepoGetsKeyCleanup(t *testing.T) {
	p := write(t, "repos:\n  - path: /srv/app\n    url: https://github.com/acme/app.git\n    ref: main\n    owner: deploy\n")

	res, err := nxyaml.LoadState(p, nil, templating.Host{})

	if err != nil || len(res) != 2 {
		t.Fatalf("got %v err=%v", res, err)
	}
	if k := res[0].(modules.RepoKey); k.Key != nil || k.Repo != "/srv/app" {
		t.Fatalf("got %+v", k)
	}
	if r := res[1].(modules.Repo); r.Key != nil {
		t.Fatalf("got %+v", r)
	}
}

func TestLoadStatePrivateRepoErrors(t *testing.T) {
	repo := "repos:\n  - path: /srv/app\n    url: %s\n    ref: main\n    owner: deploy\n    deploy_key: acme.app\n"
	cases := []struct {
		name, url string
		secrets   ports.Secrets
		want      string
	}{
		{"no secrets file", "git@github.com:acme/app.git", nil, "deploy_key needs a secrets file (use --secrets)"},
		{"missing secret", "git@github.com:acme/app.git", fakeSecrets{}, `deploy_key "acme.app": secret not found`},
		{"https url", "https://github.com/acme/app.git", fakeSecrets{"acme.app": deployKey}, "url must be ssh"},
		{"unknown host", "git@git.acme.test:acme/app.git", fakeSecrets{"acme.app": deployKey}, "known_hosts is required for git.acme.test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := write(t, fmt.Sprintf(repo, c.url))
			_, err := nxyaml.LoadState(p, c.secrets, templating.Host{})
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "b3BlbnNzaC1rZXktdjE") {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestCheckStateAcceptsDeployKeyWithoutSecrets(t *testing.T) {
	p := write(t, "repos:\n  - path: /srv/app\n    url: git@github.com:acme/app.git\n    ref: main\n    owner: deploy\n    deploy_key: acme.app\n")
	if err := nxyaml.CheckState(p); err != nil {
		t.Fatal(err)
	}
}

func TestLoadStateTemplateInsideRepoIsWrittenAsItsOwner(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "env.tmpl"), []byte("A=1\n"), 0o600)
	os.WriteFile(state, []byte(`repos:
  - path: /srv/app
    url: https://github.com/acme/app.git
    ref: main
    owner: deploy
  - path: /srv/app/vendor/lib
    url: https://github.com/acme/lib.git
    ref: v1
    owner: lib
templates:
  - path: /srv/app/public/.htaccess
    src: env.tmpl
  - path: /srv/app/.env
    src: env.tmpl
  - path: /srv/app/vendor/lib/.env
    src: env.tmpl
  - path: /srv/application/.env
    src: env.tmpl
`), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{})

	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]ports.Resource{}
	for _, r := range res {
		byID[r.ID()] = r
	}
	if r := byID["repo[/srv/app]"].(modules.Repo); !reflect.DeepEqual(r.Generated, []string{".env", "public/.htaccess"}) {
		t.Fatalf("got %q", r.Generated)
	}
	if r := byID["repo[/srv/app/vendor/lib]"].(modules.Repo); !reflect.DeepEqual(r.Generated, []string{".env"}) {
		t.Fatalf("deepest repo must own the template, got %q", r.Generated)
	}
	if tp := byID["template[/srv/app/.env]"].(modules.Template); tp.Repo != "/srv/app" || tp.RepoOwner != "deploy" {
		t.Fatalf("got %+v", tp)
	}
	if tp := byID["template[/srv/app/vendor/lib/.env]"].(modules.Template); tp.Repo != "/srv/app/vendor/lib" || tp.RepoOwner != "lib" {
		t.Fatalf("got %+v", tp)
	}
	if tp := byID["template[/srv/application/.env]"].(modules.Template); tp.Repo != "" {
		t.Fatalf("a sibling path is not inside the repo, got %+v", tp)
	}
}

// Several states (one per project) may target the same host, so a state only
// touches the deploy keys of its own repos: keys of repos it does not list
// belong to another state and are left alone.
func TestLoadStateOnlyManagesTheKeysOfItsOwnRepos(t *testing.T) {
	p := write(t, "repos:\n  - path: /srv/app\n    url: https://github.com/acme/app.git\n    ref: main\n    owner: deploy\n  - path: /srv/old\n    owner: deploy\n    state: absent\n")
	res, err := nxyaml.LoadState(p, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	want := []string{"repo-key[/srv/app]", "repo[/srv/app]", "repo-key[/srv/old]", "repo[/srv/old]"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}
	// Removing an entry's own key stays explicit: no deploy_key, or state: absent.
	if k := res[0].(modules.RepoKey); k.Repo != "/srv/app" || k.Key != nil {
		t.Fatalf("got %+v", k)
	}
	if r := res[3].(modules.Repo); r.State != "absent" || r.Key != nil {
		t.Fatalf("got %+v", r)
	}

	for _, state := range []string{"repos: []\n", "users:\n  - name: juan\n"} {
		res, err := nxyaml.LoadState(write(t, state), nil, templating.Host{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			if strings.HasPrefix(r.ID(), "repo-key") {
				t.Fatalf("%q must not manage any deploy key, got %s", state, r.ID())
			}
		}
	}
}

func TestLoadStateAbsentRepoErrors(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "env.tmpl"), []byte("A=1\n"), 0o600)
	cases := map[string]string{
		"repos:\n  - path: /srv/app\n    owner: deploy\n    state: absent\n    deploy_key: acme.app\n":                               "deploy_key is not used with state: absent",
		"repos:\n  - path: /srv/app\n    owner: deploy\n    state: absent\ntemplates:\n  - path: /srv/app/.env\n    src: env.tmpl\n": "template for /srv/app/.env is inside repo /srv/app, which has state: absent",
	}
	for yaml, want := range cases {
		os.WriteFile(state, []byte(yaml), 0o600)
		if _, err := nxyaml.LoadState(state, nil, templating.Host{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want %q", err, want)
		}
	}
}

func TestLoadStateTemplateInsideGitDirIsNotGenerated(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "env.tmpl"), []byte("A=1\n"), 0o600)
	os.WriteFile(state, []byte("repos:\n  - path: /srv/app\n    url: https://github.com/acme/app.git\n    ref: main\n    owner: deploy\ntemplates:\n  - path: /srv/app/.git/hooks/post-checkout\n    src: env.tmpl\n"), 0o600)
	res, err := nxyaml.LoadState(state, nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if repo, ok := r.(modules.Repo); ok && len(repo.Generated) != 0 {
			t.Fatalf("a .git path must fail only its template, got %q", repo.Generated)
		}
		if tp, ok := r.(modules.Template); ok && tp.Repo != "/srv/app" {
			t.Fatalf("template must still know its repo to refuse itself, got %+v", tp)
		}
	}
}

func TestLoadStateLinksTemplatesToDirectoriesCreatedEarlier(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(filepath.Join(dir, "index.tmpl"), []byte("hi\n"), 0o600)
	os.WriteFile(state, []byte(`files:
  - path: /srv/demo/www/
    state: directory
    owner: root
    mode: "0755"
  - path: /etc/hosts
    owner: root
templates:
  - path: /srv/demo/www/index.html
    src: index.tmpl
  - path: /srv/demo/www/sub/page.html
    src: index.tmpl
  - path: /etc/hosts.d/x
    src: index.tmpl
`), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{})

	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]ports.Resource{}
	for _, r := range res {
		byID[r.ID()] = r
	}
	if tp := byID["template[/srv/demo/www/index.html]"].(modules.Template); tp.Dir != "/srv/demo/www" {
		t.Fatalf("the template's directory is created by a files entry, got %+v", tp)
	}
	if tp := byID["template[/srv/demo/www/sub/page.html]"].(modules.Template); tp.Dir != "" {
		t.Fatalf("only the template's own directory counts (sub is created by nobody), got %+v", tp)
	}
	if tp := byID["template[/etc/hosts.d/x]"].(modules.Template); tp.Dir != "" {
		t.Fatalf("a files entry without state: directory creates nothing, got %+v", tp)
	}
}

func TestLoadInventoryReadsHostVarsFile(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "hosts"), 0o700)
	os.WriteFile(filepath.Join(dir, "hosts", "web1.yaml"), []byte("server_name: web1.example.com\nregion: us\nport: 8080\n"), 0o600)
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte(`
defaults:
  vars: {env: prod, region: eu, server_name: default}
groups:
  web: {vars: {region: web, tier: web}}
hosts:
  - name: web1
    address: 10.0.0.5
    groups: [web]
    vars_file: hosts/web1.yaml
    vars: {port: "9000"}
`), 0o600)

	hosts, err := nxyaml.LoadInventory(inv)

	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"env": "prod", "region": "us", "tier": "web", "server_name": "web1.example.com", "port": "9000"}
	if !maps.Equal(hosts[0].Vars, want) {
		t.Fatalf("vars = %v, want %v", hosts[0].Vars, want)
	}
}

func TestLoadInventoryAcceptsEmptyHostVarsFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "web1.yaml"), nil, 0o600)
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - {name: web1, address: 10.0.0.5, vars_file: web1.yaml, vars: {a: b}}\n"), 0o600)

	hosts, err := nxyaml.LoadInventory(inv)

	if err != nil || !maps.Equal(hosts[0].Vars, map[string]string{"a": "b"}) {
		t.Fatalf("vars = %v, err = %v", hosts, err)
	}
}

func TestLoadInventoryRejectsBadHostVarsFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "list.yaml"), []byte("- a\n- b\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "value-list.yaml"), []byte("hola:\n  perros: [a, b]\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "twice.yaml"), []byte("hola.perro: flat\nhola:\n  perro: nested\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "merge.yaml"), []byte("base: &b {a: x}\nother:\n  <<: *b\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "dup.yaml"), []byte("a: x\na: y\n"), 0o600)
	for _, tc := range []struct{ file, want string }{
		{"merge.yaml", "vars_file merge.yaml: line 3: merge keys (<<) are not supported"},
		{"dup.yaml", "vars_file dup.yaml: line 2: a is already set on line 1"},
		{"missing.yaml", "host web1: vars_file missing.yaml"},
		{"list.yaml", "host web1: vars_file list.yaml: want a map of variables (key: value), got a list"},
		{"value-list.yaml", "vars_file value-list.yaml: line 2: hola.perros is a list; use one string per key"},
		{"twice.yaml", "vars_file twice.yaml: line 3: hola.perro is already set on line 1"},
	} {
		inv := filepath.Join(dir, "inventory.yaml")
		os.WriteFile(inv, []byte("hosts:\n  - {name: web1, address: 10.0.0.5, vars_file: "+tc.file+"}\n"), 0o600)

		_, err := nxyaml.LoadInventory(inv)

		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want %q", tc.file, err, tc.want)
		}
	}
}

func TestLoadInventoryJoinsNestedHostVarsFileWithDots(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "web1.yaml"), []byte(`
domain: shop.example.eu
hola:
  perro: "hola prueba"
  gato: 3
db:
  primary: {host: db1.internal, port: 5432}
  empty:
`), 0o600)
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - {name: web1, address: 10.0.0.5, vars_file: web1.yaml, vars: {hola.gato: inline}}\n"), 0o600)

	hosts, err := nxyaml.LoadInventory(inv)

	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"domain": "shop.example.eu", "hola.perro": "hola prueba", "hola.gato": "inline",
		"db.primary.host": "db1.internal", "db.primary.port": "5432", "db.empty": ""}
	if !maps.Equal(hosts[0].Vars, want) {
		t.Fatalf("vars = %v, want %v", hosts[0].Vars, want)
	}
}

func TestLoadInventoryRejectsVarThatIsValueAndMap(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "web1.yaml"), []byte("db:\n  host: db1\n"), 0o600)
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte("defaults: {vars: {db: x}}\nhosts:\n  - {name: web1, address: 10.0.0.5, vars_file: web1.yaml}\n"), 0o600)

	_, err := nxyaml.LoadInventory(inv)

	want := "host web1: variable db has a value and also db.host (a variable cannot be a value and a group of values; rename one)"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}
