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

func TestLoadInventoryContainerRuntime(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, `
defaults:
  container_runtime: podman
hosts:
  - {name: a, address: 10.0.0.1}
  - {name: b, address: 10.0.0.2, container_runtime: nerdctl}
`))
	if err != nil {
		t.Fatal(err)
	}
	if hosts[0].ContainerRuntime != "podman" || hosts[1].ContainerRuntime != "nerdctl" {
		t.Fatalf("got %q %q", hosts[0].ContainerRuntime, hosts[1].ContainerRuntime)
	}
}

func TestLoadInventoryContainerRuntimeDefaultsToDocker(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1}\n"))
	if err != nil || hosts[0].ContainerRuntime != "docker" {
		t.Fatalf("hosts=%v err=%v", hosts, err)
	}
}

func TestLoadInventoryRejectsUnknownContainerRuntime(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: containerd}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: container_runtime must be docker, podman or nerdctl, got "containerd"`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadStatePassesTheHostRuntimeToContainersAndStacks(t *testing.T) {
	state := writeState(t, "containers:\n  - name: api\n    image: nginx\ncompose:\n  - name: shop\n    file: c.yaml\n")
	os.WriteFile(filepath.Join(filepath.Dir(state), "c.yaml"), []byte("services: {}\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "a", ContainerRuntime: "podman"})

	if err != nil {
		t.Fatal(err)
	}
	if res[0].(modules.Container).Runtime != "podman" || res[1].(modules.ComposeStack).Runtime != "podman" {
		t.Fatalf("got %+v", res)
	}
}
