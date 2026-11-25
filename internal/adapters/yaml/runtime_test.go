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

func TestLoadInventoryComposeProvider(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, `
defaults:
  container_runtime: podman
  compose_provider: podman-compose
hosts:
  - {name: a, address: 10.0.0.1}
  - {name: b, address: 10.0.0.2, compose_provider: docker-compose}
  - {name: c, address: 10.0.0.3, container_runtime: docker}
  - {name: d, address: 10.0.0.4, container_runtime: podman, compose_provider: auto}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{hosts[0].ComposeProvider, hosts[1].ComposeProvider, hosts[2].ComposeProvider, hosts[3].ComposeProvider}
	// A provider inherited from defaults does not apply to a docker host.
	if strings.Join(got, ",") != "podman-compose,docker-compose,,auto" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadInventoryComposeProviderDefaultsToAuto(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: podman}\n"))
	if err != nil || hosts[0].ComposeProvider != "auto" {
		t.Fatalf("hosts=%v err=%v", hosts, err)
	}
}

func TestLoadInventoryRejectsUnknownComposeProvider(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: podman, compose_provider: nerdctl}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: compose_provider must be auto, docker-compose or podman-compose, got "nerdctl"`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadInventoryRejectsComposeProviderOnANonPodmanHost(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, compose_provider: docker-compose}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: compose_provider only applies to container_runtime: podman (this host uses docker)`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadStatePassesTheHostComposeProviderToStacks(t *testing.T) {
	state := writeState(t, "compose:\n  - name: shop\n    file: c.yaml\n")
	os.WriteFile(filepath.Join(filepath.Dir(state), "c.yaml"), []byte("services: {}\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "a", ContainerRuntime: "podman", ComposeProvider: "docker-compose"})

	if err != nil || res[0].(modules.ComposeStack).Provider != "docker-compose" {
		t.Fatalf("got %+v err=%v", res, err)
	}
}

func TestLoadStateReadsManualCommands(t *testing.T) {
	state := writeState(t, "commands:\n  - name: rebuild\n    run: docker compose up -d --build\n    manual: true\n")
	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "a"})
	if err != nil || !res[0].(modules.Command).Manual {
		t.Fatalf("got %+v err=%v", res, err)
	}
}

func TestLoadStateRejectsOnChangeOfAManualCommand(t *testing.T) {
	state := writeState(t, "commands:\n  - name: rebuild\n    run: \"true\"\n    manual: true\n  - name: after\n    run: \"true\"\n    on_change: [\"command[rebuild]\"]\n")
	_, err := nxyaml.LoadState(state, nil, templating.Host{Name: "a"})
	if err == nil || !strings.Contains(err.Error(), `commands after: on_change "command[rebuild]" is a manual command (it only runs with nxgans run, never in apply)`) {
		t.Fatalf("err=%v", err)
	}
}
