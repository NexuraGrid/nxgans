package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	hasPodman = "command -v podman >/dev/null"
	// The docker-compose plugin is often only in a cli-plugins directory, which
	// PODMAN_COMPOSE_PROVIDER does not search, so its absolute path is looked up.
	dockerComposeCLI = `p=$(command -v docker-compose || { for d in /usr/local/libexec/docker/cli-plugins /usr/local/lib/docker/cli-plugins /usr/libexec/docker/cli-plugins /usr/lib/docker/cli-plugins; do if [ -x "$d/docker-compose" ]; then echo "$d/docker-compose"; exit 0; fi; done; exit 1; }) || { echo 'compose provider docker-compose not found on the host' >&2; exit 127; }; env PODMAN_COMPOSE_WARNING_LOGS=false PODMAN_COMPOSE_PROVIDER="$p" podman`
	podmanComposeCLI = `p=$(command -v podman-compose) || { echo 'compose provider podman-compose not found on the host' >&2; exit 127; }; env PODMAN_COMPOSE_WARNING_LOGS=false PODMAN_COMPOSE_PROVIDER="$p" podman`
	autoCLI          = "env PODMAN_COMPOSE_WARNING_LOGS=false podman"
)

func shopProvider(p string) modules.ComposeStack {
	s := shopWith("podman")
	s.Provider = p
	return s
}

// podmanReady answers the plan checks of a host where podman and the provider work.
func podmanReady(cli string, socket bool) *porttest.FakeTransport {
	f := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(cli+" compose version", ports.Output{Stdout: "Docker Compose version 5.7.1\n"})
	if socket {
		f.On(cli+" compose ls -q", ports.Output{})
	}
	return f
}

func TestComposeProviderDockerComposeRunsThroughPodmanWithItsPath(t *testing.T) {
	s := shopProvider("docker-compose")
	fake := podmanReady(dockerComposeCLI, true).On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("changes=%v err=%v", commands(changes), err)
	}
	want := up10(dockerComposeCLI + " compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml' up -d --remove-orphans")
	if changes[0].Commands[0] != want {
		t.Fatalf("got %q\nwant %q", changes[0].Commands[0], want)
	}
	if !reflect.DeepEqual(fake.Ran[1:4], []string{hasPodman, dockerComposeCLI + " compose version", dockerComposeCLI + " compose ls -q"}) {
		t.Fatalf("checks ran %v", fake.Ran)
	}
}

func TestComposeProviderPodmanComposeNeedsNoSocket(t *testing.T) {
	s := shopProvider("podman-compose")
	fake := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(podmanComposeCLI+" compose version", ports.Output{Stdout: "podman-compose version 1.6.0\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	want := up10(podmanComposeCLI + " compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml' up -d --remove-orphans")
	if err != nil || len(changes) != 1 || changes[0].Commands[0] != want {
		t.Fatalf("changes=%v err=%v", commands(changes), err)
	}
}

func TestComposeProviderMissingFailsInPlan(t *testing.T) {
	s := shopProvider("docker-compose")
	fake := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(dockerComposeCLI+" compose version", ports.Output{ExitCode: 127, Stderr: "compose provider docker-compose not found on the host\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := s.Plan(context.Background(), fake)

	if err == nil || err.Error() != "compose[shop]: compose provider docker-compose not found on the host (install it, or change compose_provider in the inventory)" {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeProviderUnusableFailsInPlan(t *testing.T) {
	s := shopProvider("podman-compose")
	fake := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(podmanComposeCLI+" compose version", ports.Output{ExitCode: 1, Stderr: "Traceback (most recent call last):\nModuleNotFoundError: No module named 'yaml'\nError: executing /usr/bin/podman-compose version: exit status 1\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := s.Plan(context.Background(), fake)

	if err == nil || err.Error() != "compose[shop]: compose provider podman-compose does not work on this host: ModuleNotFoundError: No module named 'yaml'" {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeProviderDockerComposeWithoutSocketFailsInPlan(t *testing.T) {
	s := shopProvider("docker-compose")
	fake := podmanReady(dockerComposeCLI, false).
		On(dockerComposeCLI+" compose ls -q", ports.Output{ExitCode: 1, Stderr: "failed to connect to the docker API at unix:///run/podman/podman.sock\nError: executing docker-compose ls -q: exit status 1\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := s.Plan(context.Background(), fake)

	if err == nil || err.Error() != "compose[shop]: docker-compose cannot reach the Podman API (systemctl enable --now podman.socket): failed to connect to the docker API at unix:///run/podman/podman.sock" {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeProviderAutoWithoutProviderFailsInPlan(t *testing.T) {
	s := shopWith("podman")
	fake := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(autoCLI+" compose version", ports.Output{ExitCode: 125, Stderr: "Error: looking up compose provider failed\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := s.Plan(context.Background(), fake)

	if err == nil || err.Error() != "compose[shop]: podman compose found no compose provider (install docker-compose or podman-compose): Error: looking up compose provider failed" {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeProviderAutoChecksTheSocketWhenItPicksDockerCompose(t *testing.T) {
	s := shopWith("podman")
	fake := podmanReady(autoCLI, false).
		On(autoCLI+" compose ls -q", ports.Output{ExitCode: 1, Stderr: "failed to connect to the docker API\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := s.Plan(context.Background(), fake)

	if err == nil || !strings.Contains(err.Error(), "docker-compose cannot reach the Podman API (systemctl enable --now podman.socket)") {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeProviderAutoWithPodmanComposeSkipsTheSocket(t *testing.T) {
	s := shopWith("podman")
	fake := porttest.NewFake().On(hasPodman, ports.Output{}).
		On(autoCLI+" compose version", ports.Output{Stdout: "podman version 6.2.0\npodman-compose version 1.6.0\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	if _, err := s.Plan(context.Background(), fake); err != nil {
		t.Fatal(err)
	}
}

// On a fresh host podman (and the provider) may be installed by packages in
// the same run, so plan cannot check them yet.
func TestComposeProviderCheckIsSkippedWhilePodmanIsNotInstalled(t *testing.T) {
	s := shopProvider("docker-compose")
	fake := porttest.NewFake().On(hasPodman, ports.Output{ExitCode: 1}).On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Summary != "create stack" {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
}

func TestComposeProviderAbsentStackThatDoesNotExistRunsNoCheck(t *testing.T) {
	s := modules.ComposeStack{Name: "shop", State: "absent", Runtime: "podman", Provider: "docker-compose"}
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("changes=%v err=%v", changes, err)
	}
}

func TestComposeProviderAbsentStackIsBroughtDownWithTheProvider(t *testing.T) {
	s := modules.ComposeStack{Name: "shop", State: "absent", Runtime: "podman", Provider: "docker-compose"}
	fake := podmanReady(dockerComposeCLI, true).On(readShopSpec, ports.Output{Stdout: "x"})

	changes, err := s.Plan(context.Background(), fake)

	want := []string{dockerComposeCLI + " compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml' down --remove-orphans", "rm -rf -- " + shopDir}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeProviderIsIgnoredForDocker(t *testing.T) {
	s := shopWith("docker")
	s.Provider = "docker-compose"
	changes, err := s.Plan(context.Background(), porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3}))
	if err != nil || len(changes) != 1 || changes[0].Commands[0] != up10(shopCompose+" up -d --remove-orphans") {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestValidComposeProvider(t *testing.T) {
	for _, p := range []string{"auto", "docker-compose", "podman-compose"} {
		if !modules.ValidComposeProvider(p) {
			t.Errorf("%s should be valid", p)
		}
	}
	if modules.ValidComposeProvider("nerdctl") {
		t.Error("nerdctl is not a compose provider")
	}
}
