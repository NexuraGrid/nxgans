package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

const commandState = `
repos:
  - path: /srv/shop
    url: https://github.com/acme/shop.git
    ref: main
    owner: deploy
compose:
  - name: shop
    repo: /srv/shop
    file: docker-compose.yml
commands:
  - name: migrate
    run: docker compose -p shop exec -T app php artisan migrate --force
    dir: /srv/shop
    on_change:
      - compose[shop]
  - name: seed
    run: ./seed.sh
    dir: /srv/shop
    user: deploy
    unless: test -f .seeded
  - name: warm
    run: curl -fsS http://127.0.0.1:3000/
    always: true
`

func TestLoadStateCommandsRunLastInOrder(t *testing.T) {
	res, err := nxyaml.LoadState(write(t, commandState), nil, templating.Host{})
	if err != nil {
		t.Fatal(err)
	}
	n := len(res)
	if res[n-4].ID() != "compose[shop]" || res[n-3].ID() != "command[migrate]" || res[n-2].ID() != "command[seed]" || res[n-1].ID() != "command[warm]" {
		t.Fatalf("order: %s %s %s %s", res[n-4].ID(), res[n-3].ID(), res[n-2].ID(), res[n-1].ID())
	}
	m := res[n-3].(modules.Command)
	s := res[n-2].(modules.Command)
	w := res[n-1].(modules.Command)
	if m.Dir != "/srv/shop" || len(m.OnChange) != 1 || m.OnChange[0] != "compose[shop]" ||
		s.User != "deploy" || s.Unless != "test -f .seeded" || !w.Always {
		t.Fatalf("got %+v %+v %+v", m, s, w)
	}
}

func TestLoadStateCommandErrors(t *testing.T) {
	cases := map[string]string{
		`duplicate command entry "a"`: "commands:\n  - {name: a, run: x, always: true}\n  - {name: a, run: y, always: true}\n",
		`commands a: on_change "repo[/nope]" is not a resource in this state (use the IDs plan prints, like repo[/srv/app] or compose[shop])`: "commands:\n  - {name: a, run: x, on_change: ['repo[/nope]']}\n",
		`commands a: on_change "command[b]" runs after it`: "commands:\n  - {name: a, run: x, on_change: ['command[b]']}\n  - {name: b, run: y, always: true}\n",
	}
	for want, body := range cases {
		if err := nxyaml.CheckState(write(t, body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got err=%v", want, err)
		}
	}
}

func TestLoadStateCommandCanFollowAnEarlierCommand(t *testing.T) {
	body := "commands:\n  - {name: a, run: x, always: true}\n  - {name: b, run: y, on_change: ['command[a]']}\n"
	if err := nxyaml.CheckState(write(t, body)); err != nil {
		t.Fatal(err)
	}
}

func TestLoadStateCommandSecretsAreRefused(t *testing.T) {
	body := "commands:\n  - {name: a, run: 'echo {{ secret \"k\" }}', always: true}\n"
	_, err := nxyaml.LoadState(write(t, body), mapSecrets{"k": "v"}, templating.Host{})
	if err == nil || !strings.Contains(err.Error(), "secrets are only allowed in env values") {
		t.Fatalf("got err=%v", err)
	}
}

func TestLoadStateCommandsAreRefusedOnWindows(t *testing.T) {
	_, err := nxyaml.LoadState(write(t, "commands:\n  - {name: a, run: x, always: true}\n"), nil, templating.Host{OS: nxyaml.OSWindows})
	if err == nil || !strings.Contains(err.Error(), "commands is not supported on windows hosts") {
		t.Fatalf("got err=%v", err)
	}
}
