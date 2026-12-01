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

func TestLoadInventoryPodmanUser(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, `
defaults:
  container_runtime: podman
  podman_user: lucia
hosts:
  - {name: a, address: 10.0.0.1}
  - {name: b, address: 10.0.0.2, user: deploy, become: true, podman_user: ana}
  - {name: c, address: 10.0.0.3, container_runtime: docker}
  - {name: d, address: 10.0.0.4}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{hosts[0].PodmanUser, hosts[1].PodmanUser, hosts[2].PodmanUser, hosts[3].PodmanUser}
	// A podman_user inherited from defaults does not apply to a docker host.
	if strings.Join(got, ",") != "lucia,ana,,lucia" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadInventoryWithoutPodmanUserIsRootful(t *testing.T) {
	hosts, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: podman}\n"))
	if err != nil || hosts[0].PodmanUser != "" {
		t.Fatalf("hosts=%v err=%v", hosts, err)
	}
}

func TestLoadInventoryRejectsPodmanUserOnANonPodmanHost(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, podman_user: lucia}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: podman_user only applies to container_runtime: podman (this host uses docker)`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadInventoryRejectsPodmanUserWithoutRoot(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, user: lucia, container_runtime: podman, podman_user: lucia}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: podman_user needs root on the host to run podman as lucia (connect as root or set become: true)`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadInventoryRejectsAnInvalidPodmanUser(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: podman, podman_user: \"in re\"}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: invalid podman_user "in re"`) {
		t.Fatalf("err=%v", err)
	}
}

func TestLoadStatePassesThePodmanUserToContainersAndStacks(t *testing.T) {
	state := writeState(t, "containers:\n  - name: api\n    image: nginx\ncompose:\n  - name: shop\n    file: c.yaml\n")
	os.WriteFile(filepath.Join(filepath.Dir(state), "c.yaml"), []byte("services: {}\n"), 0o600)

	res, err := nxyaml.LoadState(state, nil, templating.Host{Name: "a", ContainerRuntime: "podman", PodmanUser: "lucia"})

	if err != nil {
		t.Fatal(err)
	}
	if res[0].(modules.Container).User != "lucia" || res[1].(modules.ComposeStack).User != "lucia" {
		t.Fatalf("got %+v", res)
	}
}

func TestLoadInventoryRejectsPodmanUserRoot(t *testing.T) {
	_, err := nxyaml.LoadInventory(write(t, "hosts:\n  - {name: a, address: 10.0.0.1, container_runtime: podman, podman_user: root}\n"))
	if err == nil || !strings.Contains(err.Error(), `host a: podman_user: root is root's Podman, the default (remove podman_user)`) {
		t.Fatalf("err=%v", err)
	}
}
