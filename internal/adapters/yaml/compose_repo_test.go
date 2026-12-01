package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

const repoStackState = `
repos:
  - path: /srv/notes
    url: https://github.com/acme/notes.git
    ref: main
    owner: lucia
compose:
  - name: notes
    repo: /srv/notes
    file: docker-compose.yml
    env: {POSTGRES_PASSWORD: s3cret}
`

func TestLoadStateComposeFromRepo(t *testing.T) {
	res, err := nxyaml.LoadState(write(t, repoStackState), nil, templating.Host{ContainerRuntime: "podman"})
	if err != nil {
		t.Fatal(err)
	}
	s := res[len(res)-1].(modules.ComposeStack)
	if s.Repo == nil || s.Repo.Path != "/srv/notes" || s.Repo.Ref != "main" || s.Repo.Owner != "lucia" ||
		s.File != "docker-compose.yml" || s.Compose != nil || s.Env["POSTGRES_PASSWORD"] != "s3cret" || s.Runtime != "podman" {
		t.Fatalf("compose not loaded: %+v", s)
	}
}

func TestLoadStateComposeFromRepoErrors(t *testing.T) {
	cases := map[string]string{
		"unknown repo": strings.Replace(repoStackState, "repo: /srv/notes", "repo: /srv/other", 1),
		"absent repo":  strings.Replace(repoStackState, "owner: lucia", "owner: lucia\n    state: absent", 1),
		"missing file": strings.Replace(repoStackState, "    file: docker-compose.yml\n", "", 1),
	}
	wants := map[string]string{
		"unknown repo": `compose stack "notes": repo /srv/other is not in repos`,
		"absent repo":  `compose stack "notes": repo /srv/notes has state: absent`,
		"missing file": `compose stack "notes" needs file`,
	}
	for name, body := range cases {
		_, err := nxyaml.LoadState(write(t, body), nil, templating.Host{})
		if err == nil || !strings.Contains(err.Error(), wants[name]) {
			t.Errorf("%s: got err=%v", name, err)
		}
	}
}

func TestCheckStateComposeFromRepoDoesNotReadALocalFile(t *testing.T) {
	if err := nxyaml.CheckState(write(t, repoStackState)); err != nil {
		t.Fatal(err)
	}
}

func TestLoadStateComposeFromRepoWithoutEnv(t *testing.T) {
	body := strings.Replace(repoStackState, "    env: {POSTGRES_PASSWORD: s3cret}\n", "", 1)
	res, err := nxyaml.LoadState(write(t, body), nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	if s := res[len(res)-1].(modules.ComposeStack); s.Repo == nil || len(s.Env) != 0 {
		t.Fatalf("got %+v", s)
	}
}
