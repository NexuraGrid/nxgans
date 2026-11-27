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
	shopPodman  = "env PODMAN_COMPOSE_WARNING_LOGS=false podman compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml'"
	shopNerdctl = "nerdctl compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml'"
	// podman-compose has no "ps --services --status"; both providers set these labels.
	podmanRunning = "podman ps -a --filter 'label=com.docker.compose.project=shop' --filter status=running --format '{{.Label \"com.docker.compose.service\"}}'"
	// nerdctl compose up logs "nerdctl run ... -e=KEY=value" on stderr.
	nerdctlUp = shopNerdctl + " up -d --remove-orphans 2>/dev/null || { echo 'compose up failed; its output is hidden because nerdctl prints env values (run it on the host to see why)' >&2; exit 1; }"
)

func shopWith(r string) modules.ComposeStack {
	s := shop
	s.Runtime = r
	return s
}

func TestComposePodmanUsesPodmanCompose(t *testing.T) {
	s := shopWith("podman")
	changes, err := s.Plan(context.Background(), podmanReady(autoCLI, true).On(readShopSpec, ports.Output{ExitCode: 3}))
	if err != nil || len(changes) != 1 || changes[0].Commands[0] != up10(shopPodman+" up -d --remove-orphans") {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposePodmanListsRunningServicesByLabel(t *testing.T) {
	s := shopWith("podman")
	fake := podmanReady(autoCLI, true).On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).
		On(shopPodman+" config --services", ports.Output{Stdout: "web\ndb\n"}).
		On(podmanRunning, ports.Output{Stdout: "web\n"})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{up10(shopPodman + " up -d --remove-orphans")}) || !strings.Contains(changes[0].Summary, "db") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeNerdctlHidesUpOutput(t *testing.T) {
	s := shopWith("nerdctl")
	changes, err := s.Plan(context.Background(), porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3}))
	if err != nil || len(changes) != 1 || changes[0].Commands[0] != up10(nerdctlUp) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeNerdctlStoppedServiceIsStarted(t *testing.T) {
	s := shopWith("nerdctl")
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).
		On(shopNerdctl+" config --services", ports.Output{Stdout: "db\nweb\n"}).
		On(shopNerdctl+" ps --services --status running", ports.Output{Stdout: "db\n"})

	changes, _ := s.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{up10(nerdctlUp)}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestComposeAbsentUsesTheRuntime(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "x"})
	changes, _ := modules.ComposeStack{Name: "shop", State: "absent", Runtime: "nerdctl"}.Plan(context.Background(), fake)
	want := []string{shopNerdctl + " down --remove-orphans", "rm -rf -- " + shopDir}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}
