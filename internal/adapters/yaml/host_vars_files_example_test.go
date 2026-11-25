package yaml_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// The examples/host-vars-files project must keep loading: connection data in
// the inventory, each host's variables in its vars_file, one shared state.
func TestHostVarsFilesExampleLoads(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "examples", "host-vars-files")
	state := filepath.Join(dir, "state.yaml")
	hosts, err := nxyaml.LoadInventory(filepath.Join(dir, "inventory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
	want := map[string]map[string]string{
		"web1": {"env": "prod", "api_port": "8080", "node": "single", "workers": "4", "region": "eu",
			"domain": "shop.example.eu", "api_tag": "1.8.2"},
		"web2": {"env": "prod", "api_port": "8080", "node": "a", "workers": "2", "region": "us",
			"domain": "shop.example.com", "api_tag": "1.8.2"},
		"web3": {"env": "prod", "api_port": "8080", "node": "b", "workers": "2", "region": "us",
			"domain": "shop.example.com", "api_tag": "1.8.2"},
		"staging1": {"env": "staging", "api_port": "9090", "node": "single", "workers": "2", "region": "eu",
			"domain": "staging.shop.example.eu", "api_tag": "pr-412"},
	}
	if len(hosts) != len(want) {
		t.Fatalf("hosts = %d, want %d", len(hosts), len(want))
	}
	secrets := mapSecrets{}
	for name := range want {
		secrets[name+".db_password"] = name + "-pw"
	}
	for _, h := range hosts {
		if !maps.Equal(h.Vars, want[h.Name]) {
			t.Fatalf("%s: vars = %v, want %v", h.Name, h.Vars, want[h.Name])
		}
		res, err := nxyaml.LoadState(state, secrets, templating.Host{Name: h.Name, Address: h.Address, OS: h.OS, Groups: h.Groups, Vars: h.Vars})
		if err != nil {
			t.Fatalf("%s: %v", h.Name, err)
		}
		var conf modules.Template
		var api modules.Container
		for _, r := range res {
			switch v := r.(type) {
			case modules.Template:
				conf = v
			case modules.Container:
				api = v
			}
		}
		if !strings.Contains(string(conf.Content), "server_name "+h.Vars["domain"]+";") ||
			!strings.Contains(string(conf.Content), "127.0.0.1:"+h.Vars["api_port"]+";") {
			t.Fatalf("%s: shop.conf =\n%s", h.Name, conf.Content)
		}
		if api.Image != "ghcr.io/acme/shop-api:"+h.Vars["api_tag"] || api.Env["NODE"] != h.Vars["node"] ||
			api.Env["DB_PASSWORD"] != h.Name+"-pw" || api.Ports[0] != "127.0.0.1:"+h.Vars["api_port"]+":8080" {
			t.Fatalf("%s: container %#v", h.Name, api)
		}
	}
}
