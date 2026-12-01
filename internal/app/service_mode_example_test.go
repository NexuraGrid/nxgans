package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
)

// The examples/service-mode project must keep loading as the cookbook
// (example 17) describes it: the most specific hook list wins, notifiers are
// picked by name, and their URLs come from the secrets file.
func TestServiceModeExampleLoads(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "service-mode")
	for _, s := range []string{"state.yaml", "rootless.state.yaml", "windows.state.yaml"} {
		if err := nxyaml.CheckState(filepath.Join(dir, s)); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	// A plain secrets file must be 0600: use a private copy of the example.
	example, err := os.ReadFile(filepath.Join(dir, "secrets.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(secrets, example, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := app.Open(app.Options{Inventory: filepath.Join(dir, "inventory.yaml"), State: filepath.Join(dir, "state.yaml"), SecretFiles: []string{secrets}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Hooks(s.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	slack := hooks.Sink{Name: "ops-slack", Slack: "https://hooks.slack.com/services/T0000/B0000/change-me"}
	phone := hooks.Sink{Name: "oncall-phone", Ntfy: "https://ntfy.sh/acme-oncall-change-me"}
	log := hooks.Sink{Name: "deploy-log", Command: []string{"logger", "-t", "nxgans-deploy"}}
	prod := []hooks.Hook{
		{On: []string{"failure"}, Sinks: []hooks.Sink{slack, phone}},
		{On: []string{"success"}, Sinks: []hooks.Sink{log}},
	}
	want := map[string][]hooks.Hook{
		"web1":     prod,
		"web2":     prod,
		"staging1": nil, // hooks: [] turns them off
		"build1":   {{On: []string{"failure"}, Sinks: []hooks.Sink{slack}}},
		"win1":     {{On: []string{"success", "failure"}, Sinks: []hooks.Sink{{Webhook: "https://hooks.example.com/nxgans/change-me"}}}},
	}
	if len(s.Hosts) != len(want) {
		t.Fatalf("hosts = %d, want %d", len(s.Hosts), len(want))
	}
	for i, h := range s.Hosts {
		if !reflect.DeepEqual(got[i], want[h.Name]) {
			t.Errorf("%s: hooks = %#v\nwant %#v", h.Name, got[i], want[h.Name])
		}
	}
	for _, h := range s.Hosts {
		switch h.Name {
		case "build1":
			if h.Become || h.User != "ci" {
				t.Errorf("build1 must be rootless as user ci: become=%v user=%s", h.Become, h.User)
			}
		case "win1":
			if h.OS != nxyaml.OSWindows || h.Become {
				t.Errorf("win1: os=%s become=%v", h.OS, h.Become)
			}
		default:
			if !h.Become {
				t.Errorf("%s: want become (root jobs)", h.Name)
			}
		}
	}
}
