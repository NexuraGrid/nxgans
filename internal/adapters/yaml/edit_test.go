package yaml_test

import (
	"context"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

type mapSecrets map[string]string

func (m mapSecrets) Secret(_ context.Context, k string) (string, error) { return m[k], nil }

const editState = `
repos:
  - path: /srv/shop
    url: https://github.com/acme/shop.git
    ref: main
    owner: deploy
env_files:
  - path: /srv/shop/.env
    set:
      MAIL_HOST: smtp.example.com
      MAIL_PASSWORD: '{{ secret "mail.password" }}'
blocks:
  - path: /var/www/site/.htaccess
    name: cache
    position: top
    content: |
      ExpiresActive On
compose:
  - name: shop
    repo: /srv/shop
    file: docker-compose.yml
`

func TestLoadStateEditsRunAfterTemplatesAndBeforeCompose(t *testing.T) {
	res, err := nxyaml.LoadState(write(t, editState), mapSecrets{"mail.password": "p4ss"}, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res {
		ids = append(ids, r.ID())
	}
	got := strings.Join(ids, " ")
	if !strings.HasSuffix(got, "env-file[/srv/shop/.env] block[/var/www/site/.htaccess#cache] compose[shop]") {
		t.Fatalf("order: %s", got)
	}
	e := res[len(res)-3].(modules.EnvFile)
	if e.Set["MAIL_PASSWORD"] != "p4ss" || e.Set["MAIL_HOST"] != "smtp.example.com" || e.Repo != "/srv/shop" || e.RepoOwner != "deploy" {
		t.Fatalf("env file: %+v", e)
	}
	b := res[len(res)-2].(modules.Block)
	if b.Name != "cache" || b.Content != "ExpiresActive On\n" || !b.Top || b.Repo != "" {
		t.Fatalf("block: %+v", b)
	}
}

func TestLoadStateEditErrors(t *testing.T) {
	cases := map[string]string{
		`duplicate env_files entry "/a/.env"`:                               "env_files:\n  - {path: /a/.env, set: {A: '1'}}\n  - {path: /a/.env, set: {B: '2'}}\n",
		`env_files /a/.env: needs set`:                                      "env_files:\n  - {path: /a/.env}\n",
		`env_files /a/.env: the path is also written by files or templates`: "templates:\n  - {path: /a/.env, src: t.tmpl}\nenv_files:\n  - {path: /a/.env, set: {A: '1'}}\n",
		`duplicate block entry "/a/x#n"`:                                    "blocks:\n  - {path: /a/x, name: n, content: a}\n  - {path: /a/x, name: n, content: b}\n",
		`blocks /a/x: position must be top or bottom`:                       "blocks:\n  - {path: /a/x, name: n, content: a, position: middle}\n",
		`blocks /a/x: the path is also written by files or templates`:       "files:\n  - {path: /a/x, mode: '0644'}\nblocks:\n  - {path: /a/x, name: n, content: a}\n",
		`blocks /a/x: needs name`:                                           "blocks:\n  - {path: /a/x, content: a}\n",
	}
	for want, body := range cases {
		if err := nxyaml.CheckState(write(t, body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got err=%v", want, err)
		}
	}
}

func TestLoadStateSecretsAreRefusedInBlocksOutsideSetEnv(t *testing.T) {
	body := "blocks:\n  - {path: /a/x, name: n, content: '{{ secret \"k\" }}'}\n"
	_, err := nxyaml.LoadState(write(t, body), mapSecrets{"k": "v"}, templating.Host{})
	if err == nil || !strings.Contains(err.Error(), "a secret can only be the whole value of a SetEnv line") {
		t.Fatalf("got err=%v", err)
	}
}

func TestLoadStateEditsNeedWindowsPathsOnWindows(t *testing.T) {
	_, err := nxyaml.LoadState(write(t, "env_files:\n  - {path: /a/.env, set: {A: '1'}}\n"), nil, templating.Host{OS: nxyaml.OSWindows})
	if err == nil || !strings.Contains(err.Error(), "env_files /a/.env: path must be an absolute Windows path with a drive letter") {
		t.Fatalf("got err=%v", err)
	}
}
