package yaml_test

import (
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// The examples/windows-modules project must keep loading: one state that
// includes five module files, with env_files and blocks on Windows hosts.
func TestWindowsModulesExampleLoads(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "examples", "windows-modules")
	state := filepath.Join(dir, "state.yaml")
	hosts, err := nxyaml.LoadInventory(filepath.Join(dir, "inventory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
	secrets := mapSecrets{}
	for _, h := range []string{"orbis-prod", "orbis-staging"} {
		for _, k := range []string{"db_password", "billing.payments_key", "contracts.worker_token", "helpdesk.mail_password"} {
			secrets[h+"."+k] = h + "-" + k
		}
	}
	if len(hosts) != 2 {
		t.Fatalf("hosts = %d", len(hosts))
	}
	for _, h := range hosts {
		res, err := nxyaml.LoadState(state, secrets, templating.Host{Name: h.Name, Address: h.Address, OS: h.OS, Vars: h.Vars})
		if err != nil {
			t.Fatalf("%s: %v", h.Name, err)
		}
		var envs, blocks int
		for _, r := range res {
			switch v := r.(type) {
			case modules.EnvFile:
				envs++
				if !v.Windows || !strings.HasPrefix(v.Path, `C:\xampp\htdocs\orbis\`) {
					t.Fatalf("%s: env file %#v", h.Name, v)
				}
			case modules.Block:
				blocks++
				if !v.Windows {
					t.Fatalf("%s: block %#v", h.Name, v)
				}
			default:
				t.Fatalf("%s: unexpected %T", h.Name, r)
			}
		}
		if envs != 7 || blocks != 9 {
			t.Fatalf("%s: %d env files and %d blocks, want 7 and 9", h.Name, envs, blocks)
		}
		root := res[0].(modules.EnvFile)
		if root.Path != `C:\xampp\htdocs\orbis\.env` || root.Set["DB_PASSWORD"] != h.Name+"-db_password" ||
			!strings.Contains(root.Set["APP_URL"], h.Vars["domain"]) {
			t.Fatalf("%s: shared env %#v", h.Name, root)
		}
	}
}
