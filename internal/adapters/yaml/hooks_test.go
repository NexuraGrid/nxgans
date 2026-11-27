package yaml_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
)

// inventoryWith writes the inventory and, when notifiers is set, the
// notifiers.yaml next to it.
func inventoryWith(t *testing.T, inventory, notifiers string) string {
	t.Helper()
	dir := t.TempDir()
	if notifiers != "" {
		if err := os.WriteFile(filepath.Join(dir, "notifiers.yaml"), []byte(notifiers), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(dir, "inventory.yaml")
	if err := os.WriteFile(p, []byte(inventory), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func hostHooks(t *testing.T, hosts []nxyaml.Host) map[string][]hooks.Hook {
	t.Helper()
	m := map[string][]hooks.Hook{}
	for _, h := range hosts {
		m[h.Name] = h.Hooks
	}
	return m
}

// The example of S8a1: hooks select notifiers of the notifiers file by name,
// and a hook may still carry its sink inline; the most specific list wins.
func TestInventoryHooksSelectNotifiersOrCarryTheirSink(t *testing.T) {
	inv := inventoryWith(t, `notifiers: notifiers.yaml
hooks:
  - on: [failure]
    notify: [ops-slack, phone]
groups:
  web:
    hooks:
      - on: [success]
        ntfy: https://ntfy.sh/web-topic
  db: {}
hosts:
  - name: web1
    address: 10.0.0.5
    hooks:
      - on: [success, failure]
        webhook: https://example.com/hook   # inline, still allowed
  - name: web2
    address: 10.0.0.6
    groups: [db, web]
  - name: db1
    address: 10.0.0.7
    groups: [db]
  - name: quiet
    address: 10.0.0.8
    hooks: []
`, `ops-slack:
  slack: '{{ secret "slack.ops" }}'
phone:
  ntfy: https://ntfy.sh/my-topic
unused:
  command: [notify-send, nxgans]
`)
	hosts, err := nxyaml.LoadInventory(inv)
	if err != nil {
		t.Fatal(err)
	}
	top := []hooks.Hook{{On: []string{"failure"}, Sinks: []hooks.Sink{
		{Name: "ops-slack", Slack: `{{ secret "slack.ops" }}`},
		{Name: "phone", Ntfy: "https://ntfy.sh/my-topic"},
	}}}
	want := map[string][]hooks.Hook{
		"web1":  {{On: []string{"success", "failure"}, Sinks: []hooks.Sink{{Webhook: "https://example.com/hook"}}}},
		"web2":  {{On: []string{"success"}, Sinks: []hooks.Sink{{Ntfy: "https://ntfy.sh/web-topic"}}}},
		"db1":   top,
		"quiet": nil,
	}
	if got := hostHooks(t, hosts); !reflect.DeepEqual(got, want) {
		t.Fatalf("hooks:\n%#v\nwant\n%#v", got, want)
	}
}

// A hook may name notifiers and carry an inline sink at once.
func TestAHookMayNameNotifiersAndCarryASink(t *testing.T) {
	inv := inventoryWith(t, "notifiers: notifiers.yaml\nhosts:\n  - name: web1\n    address: 10.0.0.5\n    hooks:\n      - on: [failure]\n        notify: [phone]\n        command: [logger, nxgans]\n",
		"phone:\n  ntfy: https://ntfy.sh/my-topic\n")
	hosts, err := nxyaml.LoadInventory(inv)
	if err != nil {
		t.Fatal(err)
	}
	want := []hooks.Hook{{On: []string{"failure"}, Sinks: []hooks.Sink{{Name: "phone", Ntfy: "https://ntfy.sh/my-topic"}, {Command: []string{"logger", "nxgans"}}}}}
	if !reflect.DeepEqual(hosts[0].Hooks, want) {
		t.Fatalf("hooks = %#v", hosts[0].Hooks)
	}
}

func TestInventoryWithoutHooksLoadsAsBefore(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(inventoryWith(t, "hosts:\n  - name: web1\n    address: 10.0.0.5\n", ""))
	if err != nil || len(hosts) != 1 || hosts[0].Hooks != nil {
		t.Fatalf("hosts = %+v, err = %v", hosts, err)
	}
}

// Every mistake in hooks or in the notifiers file is a load error, and no
// message holds a URL (it may carry a token).
func TestInventoryHookErrors(t *testing.T) {
	const host = "hosts:\n  - name: web1\n    address: 10.0.0.5\n"
	for _, c := range []struct{ name, inventory, notifiers, want string }{
		{"unknown notifier", "notifiers: notifiers.yaml\nhooks:\n  - on: [failure]\n    notify: [pager]\n" + host, "phone:\n  ntfy: https://ntfy.sh/t\n",
			`hooks #1: notifier "pager" is not defined in notifiers.yaml`},
		{"notify without file", "hooks:\n  - on: [failure]\n    notify: [phone]\n" + host, "",
			`hooks #1: notify: phone needs a notifiers file (set notifiers: <path> in the inventory)`},
		{"missing file", "notifiers: notifiers.yaml\n" + host, "", "notifiers notifiers.yaml: open "},
		{"notifier without sink", "notifiers: notifiers.yaml\n" + host, "phone: {}\n",
			`notifiers.yaml: notifier "phone": set one of webhook, ntfy, slack or command`},
		{"notifier with two sinks", "notifiers: notifiers.yaml\n" + host, "phone:\n  ntfy: https://ntfy.sh/t\n  slack: https://hooks.slack.com/services/T0KEN\n",
			`notifiers.yaml: notifier "phone": set one of webhook, ntfy, slack or command, not 2`},
		{"duplicate notifier", "notifiers: notifiers.yaml\n" + host, "phone:\n  ntfy: https://ntfy.sh/a\nphone:\n  ntfy: https://ntfy.sh/b\n",
			`already defined`},
		{"unknown field in notifier", "notifiers: notifiers.yaml\n" + host, "phone:\n  ntfy: https://ntfy.sh/t\n  token: x\n", "field token not found"},
		{"invalid notifier name", "notifiers: notifiers.yaml\n" + host, "\"my phone\":\n  ntfy: https://ntfy.sh/t\n",
			`notifiers.yaml: invalid notifier name "my phone" (letters, digits, _ and -)`},
		{"hook without on", "hooks:\n  - webhook: https://example.com/h\n" + host, "", `hooks #1: on: needs success, failure or both`},
		{"hook with a bad on", "hooks:\n  - on: [done]\n    webhook: https://example.com/h\n" + host, "", `hooks #1: on: "done" is not success or failure`},
		{"hook without sink", "hooks:\n  - on: [failure]\n" + host, "", `hooks #1: set notify or one of webhook, ntfy, slack or command`},
		{"hook with two sinks", "hooks:\n  - on: [failure]\n    webhook: https://example.com/h\n    ntfy: https://ntfy.sh/t\n" + host, "",
			`hooks #1: set one of webhook, ntfy, slack or command, not 2`},
		{"group hook", "groups:\n  web:\n    hooks:\n      - on: [failure]\n" + host, "", `group web: hooks #1: set notify`},
		{"host hook", "hosts:\n  - name: web1\n    address: 10.0.0.5\n    hooks:\n      - on: [failure]\n        slack: ftp://example.com/T0KEN\n", "",
			`host web1: hooks #1: slack must be an http or https URL`},
		{"empty command", "hooks:\n  - on: [failure]\n    command: []\n" + host, "", `hooks #1: set notify or one of webhook`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := nxyaml.LoadInventory(inventoryWith(t, c.inventory, c.notifiers))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "T0KEN") || strings.Contains(err.Error(), "example.com") {
				t.Fatalf("the error shows a URL: %v", err)
			}
		})
	}
}

// A last group with hooks: [] turns the hooks of the earlier groups off.
func TestAnEmptyLastGroupTurnsHooksOff(t *testing.T) {
	inv := inventoryWith(t, "groups:\n  a:\n    hooks:\n      - on: [failure]\n        ntfy: https://ntfy.sh/a\n  off:\n    hooks: []\nhosts:\n  - name: web1\n    address: 10.0.0.5\n    groups: [a, off]\n", "")
	hosts, err := nxyaml.LoadInventory(inv)
	if err != nil || len(hosts[0].Hooks) != 0 {
		t.Fatalf("hooks = %#v, err = %v", hosts, err)
	}
}
