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

func stoppedWeb() modules.Container {
	c := web
	c.State = "stopped"
	return c
}

func createCmd(c modules.Container) string {
	return strings.Replace(runCmd(c), "docker run -d ", "docker create ", 1)
}

func TestContainerStoppedMissingIsCreatedNotStarted(t *testing.T) {
	c := stoppedWeb()
	changes, err := c.Plan(context.Background(), porttest.NewFake().On(lsWeb, ports.Output{}))

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if changes[0].Summary != "create container nginx:1.27, stopped" || !reflect.DeepEqual(changes[0].Commands, []string{createCmd(c)}) {
		t.Fatalf("got %q %v", changes[0].Summary, changes[0].Commands)
	}
	if len(changes[0].Uploads) != 1 || changes[0].Uploads[0].Path != "/etc/nxgans/containers/web.env" {
		t.Fatalf("env file not uploaded: %+v", changes[0].Uploads)
	}
}

func TestContainerStoppedRunningIsStopped(t *testing.T) {
	c := stoppedWeb()
	for status, want := range map[string][]string{
		"running":    {"docker stop -- 'web'"},
		"restarting": {"docker stop -- 'web'"},
		"paused":     {"docker unpause -- 'web'", "docker stop -- 'web'"},
	} {
		fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: c.SpecHash() + "|" + status + "\n"})
		changes, err := c.Plan(context.Background(), fake)
		if err != nil || len(changes) != 1 || changes[0].Summary != "stop container (was "+status+")" || !reflect.DeepEqual(changes[0].Commands, want) {
			t.Errorf("%s: got %+v err=%v", status, changes, err)
		}
	}
}

func TestContainerStoppedAndNotRunningHasNoChanges(t *testing.T) {
	c := stoppedWeb()
	for _, status := range []string{"exited", "created"} {
		fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: c.SpecHash() + "|" + status + "\n"})
		if changes, err := c.Plan(context.Background(), fake); err != nil || len(changes) != 0 {
			t.Errorf("%s: got %v err=%v", status, commands(changes), err)
		}
	}
}

func TestContainerStoppedSpecChangedIsRecreatedStopped(t *testing.T) {
	c := stoppedWeb()
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: "old|running\n"})

	changes, err := c.Plan(context.Background(), fake)

	want := []string{"docker rm -f -- 'web'", createCmd(c)}
	if err != nil || len(changes) != 1 || changes[0].Summary != "recreate container (spec changed) nginx:1.27, stopped" || !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

// The spec hash has no state: switching present <-> stopped never recreates.
func TestContainerSwitchingToStoppedKeepsTheContainer(t *testing.T) {
	if stoppedWeb().SpecHash() != web.SpecHash() {
		t.Fatal("state changed the spec hash")
	}
}

func TestContainerStoppedRefusesRestartAlways(t *testing.T) {
	c := stoppedWeb()
	c.Restart = "always"
	_, err := c.Plan(context.Background(), porttest.NewFake().On(lsWeb, ports.Output{}))
	if err == nil || err.Error() != `container[web]: state: stopped with restart: always is started again when the runtime restarts (use unless-stopped, on-failure or no)` {
		t.Fatalf("err=%v", err)
	}
}

func TestContainerRejectsUnknownState(t *testing.T) {
	c := web
	c.State = "paused"
	_, err := c.Plan(context.Background(), porttest.NewFake())
	if err == nil || err.Error() != `invalid state "paused" (want present, stopped or absent)` {
		t.Fatalf("err=%v", err)
	}
}

// Only containers and compose stacks accept stopped.
func TestOtherResourcesStillRejectStopped(t *testing.T) {
	_, err := modules.Package{Name: "nginx", State: "stopped"}.Plan(context.Background(), porttest.NewFake())
	if err == nil || !strings.Contains(err.Error(), `invalid state "stopped" (want present or absent)`) {
		t.Fatalf("err=%v", err)
	}
}

func stoppedShop() modules.ComposeStack {
	s := shop
	s.State = "stopped"
	return s
}

func TestComposeStoppedMissingStackIsCreatedNotStarted(t *testing.T) {
	s := stoppedShop()
	changes, err := s.Plan(context.Background(), porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3}))

	want := []string{
		shopCompose + " up --no-start --remove-orphans",
		shopCompose + " stop",
		"printf '%s' '" + s.SpecHash() + "' > '/opt/nxgans/compose/shop/.nxgans-spec'",
	}
	if err != nil || len(changes) != 1 || changes[0].Summary != "create stack, stopped" || !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeStoppedRunningServicesAreStopped(t *testing.T) {
	s := stoppedShop()
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).
		On(shopCompose+" ps --services --status running", ports.Output{Stdout: "web\ndb\n"})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Summary != "stop running services db,web" || !reflect.DeepEqual(changes[0].Commands, []string{shopCompose + " stop"}) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeStoppedWithNothingRunningHasNoChanges(t *testing.T) {
	s := stoppedShop()
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).
		On(shopCompose+" ps --services --status running", ports.Output{})
	if changes, err := s.Plan(context.Background(), fake); err != nil || len(changes) != 0 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeStoppedChangedStackIsRecreatedStopped(t *testing.T) {
	s := stoppedShop()
	changes, err := s.Plan(context.Background(), porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "old"}))
	if err != nil || len(changes) != 1 || changes[0].Summary != "update stack (compose file or env changed), stopped" ||
		changes[0].Commands[0] != shopCompose+" up --no-start --remove-orphans" || changes[0].Commands[1] != shopCompose+" stop" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeStoppedSpecHashHasNoState(t *testing.T) {
	if stoppedShop().SpecHash() != shop.SpecHash() {
		t.Fatal("state changed the spec hash")
	}
}

func TestComposeStoppedOnNerdctlUsesCreate(t *testing.T) {
	s := stoppedShop()
	s.Runtime = "nerdctl"
	changes, err := s.Plan(context.Background(), porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3}))
	want := shopNerdctl + " create 2>/dev/null || { echo 'compose create failed; its output is hidden because nerdctl prints env values (run it on the host to see why)' >&2; exit 1; }"
	if err != nil || len(changes) != 1 || changes[0].Commands[0] != want || changes[0].Commands[1] != shopNerdctl+" stop" {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeFromRepoStoppedNewCommitIsRebuiltStopped(t *testing.T) {
	s := repoStack
	s.State = "stopped"
	fake := repoStackHost(ports.Output{Stdout: s.SpecHash() + " " + strings.Repeat("a", 40)}, strings.Repeat("b", 40))

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !strings.HasSuffix(changes[0].Summary, ", stopped") ||
		changes[0].Commands[0] != repoStackCompose+" up --no-start --build --remove-orphans" || changes[0].Commands[1] != repoStackCompose+" stop" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeRejectsUnknownState(t *testing.T) {
	s := shop
	s.State = "paused"
	_, err := s.Plan(context.Background(), porttest.NewFake())
	if err == nil || err.Error() != `invalid state "paused" (want present, stopped or absent)` {
		t.Fatalf("err=%v", err)
	}
}
