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

func writeState(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state.yaml")
	if err := os.WriteFile(state, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return state
}

const perHostContainer = `
containers:
  - name: api
    image: "ghcr.io/org/api:{{ .Host.Vars.api_tag }}"
    ports: ["{{ .Host.Vars.port }}:8080"]
    env:
      APP_HOST: "{{ .Host.Name }}"
      DB_PASSWORD: '{{ secret (printf "%s.db.password" .Host.Name) }}'
`

func TestLoadStateRendersHostVarsAndSecretsPerHost(t *testing.T) {
	state := writeState(t, perHostContainer)
	secrets := fakeSecrets{"web1.db.password": "aaa", "web2.db.password": "bbb", "web3.db.password": "ccc"}
	hosts := []struct {
		name, tag, port, password string
	}{
		{"web1", "1.4.0", "8080", "aaa"},
		{"web2", "1.4.0", "9090", "bbb"},
		{"web3", "1.5.0", "8080", "ccc"},
	}
	for _, h := range hosts {
		res, err := nxyaml.LoadState(state, secrets, templating.Host{Name: h.name, Vars: map[string]string{"api_tag": h.tag, "port": h.port}})
		if err != nil {
			t.Fatalf("%s: %v", h.name, err)
		}
		c := res[0].(modules.Container)
		if c.Image != "ghcr.io/org/api:"+h.tag || c.Ports[0] != h.port+":8080" || c.Env["APP_HOST"] != h.name || c.Env["DB_PASSWORD"] != h.password {
			t.Fatalf("%s: got %+v", h.name, c)
		}
	}
}

func TestLoadStateRendersComposeEnvSecrets(t *testing.T) {
	state := writeState(t, "compose:\n  - name: shop\n    file: compose.yaml\n    env:\n      PG_PASSWORD: '{{ secret \"pg\" }}'\n")
	os.WriteFile(filepath.Join(filepath.Dir(state), "compose.yaml"), []byte("services: {}\n"), 0o600)

	res, err := nxyaml.LoadState(state, fakeSecrets{"pg": "s3cret"}, templating.Host{Name: "web1"})

	if err != nil || res[0].(modules.ComposeStack).Env["PG_PASSWORD"] != "s3cret" {
		t.Fatalf("res=%v err=%v", res, err)
	}
}

func TestLoadStateRefusesSecretsOutsideEnv(t *testing.T) {
	for _, body := range []string{
		"containers:\n  - name: api\n    image: 'img:{{ secret \"tag\" }}'\n",
		"containers:\n  - name: api\n    image: img\n    command: ['{{ secret \"tag\" }}']\n",
		"users:\n  - name: '{{ secret \"tag\" }}'\n",
	} {
		_, err := nxyaml.LoadState(writeState(t, body), fakeSecrets{"tag": "x"}, templating.Host{Name: "web1"})
		if err == nil || !strings.Contains(err.Error(), "secrets are only allowed in env values") {
			t.Fatalf("expected secret refused for:\n%s\nerr=%v", body, err)
		}
	}
}

func TestLoadStateMissingHostVarNamesTheField(t *testing.T) {
	_, err := nxyaml.LoadState(writeState(t, perHostContainer), fakeSecrets{"web1.db.password": "x"}, templating.Host{Name: "web1", Vars: map[string]string{"port": "1"}})
	if err == nil || !strings.Contains(err.Error(), "containers[0].image") || !strings.Contains(err.Error(), "api_tag") {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadStateRendersHostVarsOnWindows(t *testing.T) {
	state := writeState(t, "packages:\n  - name: Git.Git\n    version: '{{ .Host.Vars.git }}'\n")

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "win1", OS: "windows", Vars: map[string]string{"git": "2.47.0"}})

	if err != nil || res[0].(modules.WinPackage).Version != "2.47.0" {
		t.Fatalf("res=%v err=%v", res, err)
	}
}

func TestLoadStateRenderedNamesAreCheckedForDuplicates(t *testing.T) {
	state := writeState(t, "users:\n  - name: '{{ .Host.Vars.app }}'\n  - name: deploy\n")
	if _, err := nxyaml.LoadState(state, nil, templating.Host{Name: "web1", Vars: map[string]string{"app": "deploy"}}); err == nil {
		t.Fatal("expected duplicate user after rendering")
	}
}

func TestLoadStateKeepsLiteralsAndEscapedBraces(t *testing.T) {
	state := writeState(t, "containers:\n  - name: api\n    image: nginx:1.27\n    command: ['{{\"{{\"}}.Name}}']\n")

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "web1"})

	c := res[0].(modules.Container)
	if err != nil || c.Image != "nginx:1.27" || c.Command[0] != "{{.Name}}" {
		t.Fatalf("got %+v err=%v", c, err)
	}
}

func TestCheckStateAcceptsHostVarsWithoutRendering(t *testing.T) {
	if err := nxyaml.CheckState(writeState(t, perHostContainer)); err != nil {
		t.Fatal(err)
	}
	err := nxyaml.CheckState(writeState(t, "users:\n  - name: '{{ .Host.Vars.app '\n"))
	if err == nil || !strings.Contains(err.Error(), "users[0].name") {
		t.Fatalf("expected syntax error naming the field, err=%v", err)
	}
}

func TestStateAcceptsHostVarsInLocalFilePaths(t *testing.T) {
	state := writeState(t, `
templates:
  - path: /etc/app.conf
    src: "{{ .Host.Vars.f }}.tmpl"
compose:
  - name: shop
    file: "{{ .Host.Vars.f }}.compose.yaml"
repos:
  - path: /srv/app
    url: git@git.example.com:org/app.git
    owner: deploy
    deploy_key: "{{ .Host.Name }}.deploy_key"
    known_hosts: "{{ .Host.Vars.f }}.known_hosts"
`)
	dir := filepath.Dir(state)
	os.WriteFile(filepath.Join(dir, "app.tmpl"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "app.compose.yaml"), []byte("services: {}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "app.known_hosts"), []byte("git.example.com ssh-ed25519 AAAA\n"), 0o600)

	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
	res, err := nxyaml.LoadState(state, fakeSecrets{"web1.deploy_key": "k"}, templating.Host{Name: "web1", Vars: map[string]string{"f": "app"}})
	if err != nil || len(res) == 0 {
		t.Fatalf("res=%v err=%v", res, err)
	}
}
