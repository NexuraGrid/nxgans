package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/app"
)

func hookFiles(t *testing.T, inventory, secrets string) app.Options {
	t.Helper()
	dir := t.TempDir()
	o := app.Options{Inventory: filepath.Join(dir, "inventory.yaml"), State: filepath.Join(dir, "state.yaml")}
	os.WriteFile(o.Inventory, []byte(inventory), 0o600)
	os.WriteFile(o.State, []byte("files: []\n"), 0o600)
	if secrets != "" {
		p := filepath.Join(dir, "secrets.yaml")
		os.WriteFile(p, []byte(secrets), 0o600)
		o.SecretFiles = []string{p}
	}
	return o
}

// Hook URLs and command arguments may come from secrets (S8e).
func TestHooksRenderSecretsInURLsAndCommands(t *testing.T) {
	o := hookFiles(t, `hooks:
  - on: [failure]
    slack: 'https://hooks.slack.com/services/{{ secret "slack.ops" }}'
  - on: [success]
    command: [notify, '{{ hostSecret "token" }}']
hosts:
  - name: web1
    address: 10.0.0.5
`, "slack:\n  ops: T000/B000/XYZ\nweb1:\n  token: tok-1\n")
	s, err := app.Open(o)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Hooks(s.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]hooks.Hook{{
		{On: []string{"failure"}, Sinks: []hooks.Sink{{Slack: "https://hooks.slack.com/services/T000/B000/XYZ"}}},
		{On: []string{"success"}, Sinks: []hooks.Sink{{Command: []string{"notify", "tok-1"}}}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hooks = %#v", got)
	}
	// The inventory as loaded keeps the template.
	if s.Hosts[0].Hooks[0].Sinks[0].Slack != `https://hooks.slack.com/services/{{ secret "slack.ops" }}` {
		t.Fatalf("loaded = %#v", s.Hosts[0].Hooks)
	}
}

// A missing secret, or a URL that is not one once rendered, names the host
// and the sink, never the value.
func TestHooksThatCannotBeRenderedNameTheHostAndSink(t *testing.T) {
	for name, c := range map[string]struct{ inventory, secrets, want string }{
		"missing secret": {"hooks:\n  - on: [failure]\n    webhook: '{{ secret \"hook.url\" }}'\nhosts:\n  - name: web1\n    address: 10.0.0.5\n",
			"other:\n  x: y\n", `host web1: hook #1 webhook: `},
		"invalid URL once rendered": {"hooks:\n  - on: [failure]\n    webhook: '{{ secret \"x.u\" }}'\nhosts:\n  - name: web1\n    address: 10.0.0.5\n",
			"x:\n  u: \"ht!tp://T0KEN/x\"\n", `host web1: hook #1: webhook must be an http or https URL`},
		"not a URL": {"hooks:\n  - on: [failure]\n    webhook: '{{ secret \"hook.url\" }}'\nhosts:\n  - name: web1\n    address: 10.0.0.5\n",
			"hook:\n  url: T0KEN-only\n", `host web1: hook #1: webhook must be an http or https URL`},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := app.Open(hookFiles(t, c.inventory, c.secrets))
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Hooks(s.Hosts)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "T0KEN") {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}
