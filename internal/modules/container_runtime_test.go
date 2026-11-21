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

// podman and nerdctl names have no leading "/"; nerdctl has no .State field.
const (
	lsWebPodman  = "podman container ls -a --filter 'name=^web$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'"
	lsWebNerdctl = "nerdctl container ls -a --filter 'name=^web$' --format '{{.Label \"nxgans.spec\"}}|{{.Status}}'"
)

func withRuntime(c modules.Container, r string) modules.Container {
	c.Runtime = r
	return c
}

func TestContainerPodmanUsesThePodmanCLI(t *testing.T) {
	c := withRuntime(web, "podman")
	fake := porttest.NewFake().On(lsWebPodman, ports.Output{Stdout: "oldhash|running\n"})

	changes, err := c.Plan(context.Background(), fake)

	cmds := commands(changes)
	want := []string{"podman rm -f -- 'web'", strings.Replace(runCmd(c), "docker run", "podman run", 1)}
	if err != nil || !reflect.DeepEqual(cmds, want) {
		t.Fatalf("got %v err=%v", cmds, err)
	}
}

func TestContainerPodmanStoppedIsStarted(t *testing.T) {
	c := withRuntime(web, "podman")
	fake := porttest.NewFake().On(lsWebPodman, ports.Output{Stdout: c.SpecHash() + "|exited\n"})
	changes, _ := c.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"podman start -- 'web'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerNerdctlReadsTheStatusColumn(t *testing.T) {
	c := withRuntime(web, "nerdctl")
	for status, want := range map[string][]string{
		"Up":                       nil,
		"Up 3 minutes":             nil,
		"Paused":                   {"nerdctl unpause -- 'web'"},
		"Exited (0) 5 seconds ago": {"nerdctl start -- 'web'"},
		"Created":                  {"nerdctl start -- 'web'"},
	} {
		fake := porttest.NewFake().On(lsWebNerdctl, ports.Output{Stdout: c.SpecHash() + "|" + status + "\n"})
		changes, err := c.Plan(context.Background(), fake)
		if err != nil || !reflect.DeepEqual(commands(changes), want) {
			t.Fatalf("%q: got %v err=%v", status, commands(changes), err)
		}
	}
	fake := porttest.NewFake().On(lsWebNerdctl, ports.Output{Stdout: c.SpecHash() + "|Exited (1) 2 hours ago\n"})
	changes, _ := c.Plan(context.Background(), fake)
	if len(changes) != 1 || changes[0].Summary != "start container (was exited)" {
		t.Fatalf("got %+v", changes)
	}
}

func TestContainerNerdctlCreatesWithTheNerdctlCLI(t *testing.T) {
	c := withRuntime(web, "nerdctl")
	fake := porttest.NewFake().On(lsWebNerdctl, ports.Output{})
	changes, err := c.Plan(context.Background(), fake)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{strings.Replace(runCmd(c), "docker run", "nerdctl run", 1)}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestContainerNerdctlRefusesEnvValuesWithTrailingWhitespace(t *testing.T) {
	c := withRuntime(web, "nerdctl")
	c.Env = map[string]string{"A": "value  "}
	_, err := c.Plan(context.Background(), porttest.NewFake())
	if err == nil || !strings.Contains(err.Error(), "env variable A ends with whitespace, which nerdctl's --env-file trims") {
		t.Fatalf("err=%v", err)
	}
	c.Env = map[string]string{"A": "x\vy\v"} // nerdctl trims every trailing space character
	if _, err := c.Plan(context.Background(), porttest.NewFake()); err == nil || !strings.Contains(err.Error(), "ends with whitespace") {
		t.Fatalf("expected trailing \\v refused, err=%v", err)
	}
	c.Env = map[string]string{"A": "value  "}
	c.Runtime = "docker" // docker keeps it
	fake := porttest.NewFake().On(lsWeb, ports.Output{})
	if _, err := c.Plan(context.Background(), fake); err != nil {
		t.Fatalf("docker: %v", err)
	}
}

func TestContainerAbsentUsesTheRuntime(t *testing.T) {
	c := modules.Container{Name: "web", State: "absent", Runtime: "podman"}
	fake := porttest.NewFake().On(lsWebPodman, ports.Output{Stdout: "x|running\n"})
	changes, _ := c.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"podman rm -f -- 'web'", "rm -f -- '/etc/nxgans/containers/web.env'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}
