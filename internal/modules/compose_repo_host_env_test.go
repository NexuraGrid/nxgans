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

// A repo stack without env uses the .env already on the host, next to its
// compose file, and only records a hash of it.
const (
	hostEnvCompose = "docker compose -p 'shop' -f '/srv/shop/deploy/compose.yaml'"
	hostEnvSum     = "if [ -f '/srv/shop/deploy/.env' ]; then sha256sum < '/srv/shop/deploy/.env' | cut -c1-16; else echo none; fi"
	envSumA        = "1111111111111111"
	envSumB        = "2222222222222222"
)

var hostEnvStack = modules.ComposeStack{Name: "shop", Repo: &shopRepo, File: "deploy/compose.yaml"}

func hostEnvRecord() string {
	return "c=$(" + repoStackHead + ") && e=$(" + hostEnvSum + ") && printf '%s %s %s' '" + hostEnvStack.SpecHash() +
		"' \"$c\" \"$e\" > '/opt/nxgans/compose/shop/.nxgans-spec'"
}

func hostEnvHost(spec string, remote, sum string) *porttest.FakeTransport {
	fake := porttest.NewFake().On(lsMain, ports.Output{Stdout: remote + "\trefs/heads/main\n"}).
		On(hostEnvSum, ports.Output{Stdout: sum + "\n"})
	if spec == "" {
		return fake.On(readShopSpec, ports.Output{ExitCode: 3})
	}
	return fake.On(readShopSpec, ports.Output{Stdout: spec})
}

func TestComposeFromRepoWithoutEnvUsesTheHostEnvFile(t *testing.T) {
	changes, err := hostEnvStack.Plan(context.Background(), hostEnvHost("", shaA, envSumA))

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	want := []string{
		"mkdir -p -m 0700 -- '/opt/nxgans/compose/shop'",
		"rm -f -- '/opt/nxgans/compose/shop/.env'",
		up10(hostEnvCompose + " up -d --build --remove-orphans"),
		hostEnvRecord(),
	}
	if !reflect.DeepEqual(c.Commands, want) || len(c.Uploads) != 0 {
		t.Fatalf("got %q uploads=%+v", c.Commands, c.Uploads)
	}
	if c.Summary != "create stack from repo /srv/shop at aaaaaaaaaaaa" {
		t.Fatalf("got summary %q", c.Summary)
	}
}

func TestComposeFromRepoHostEnvUnchangedHasNoChanges(t *testing.T) {
	fake := hostEnvHost(hostEnvStack.SpecHash()+" "+shaA+" "+envSumA, shaA, envSumA).
		On(hostEnvCompose+" config --services", ports.Output{Stdout: "app\n"}).
		On(hostEnvCompose+" ps --services --status running", ports.Output{Stdout: "app\n"})

	changes, err := hostEnvStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestComposeFromRepoHostEnvEditedIsReapplied(t *testing.T) {
	fake := hostEnvHost(hostEnvStack.SpecHash()+" "+shaA+" "+envSumA, shaA, envSumB)

	changes, err := hostEnvStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Summary != "update stack (/srv/shop/deploy/.env changed on the host)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if changes[0].Commands[2] != up10(hostEnvCompose+" up -d --build --remove-orphans") {
		t.Fatalf("got %q", changes[0].Commands)
	}
}

func TestComposeFromRepoHostEnvNewCommitIsRebuilt(t *testing.T) {
	fake := hostEnvHost(hostEnvStack.SpecHash()+" "+shaA+" "+envSumA, shaB, envSumA)

	changes, _ := hostEnvStack.Plan(context.Background(), fake)

	if len(changes) != 1 || changes[0].Summary != "rebuild stack: repo /srv/shop aaaaaaaaaaaa -> bbbbbbbbbbbb" {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeFromRepoHostEnvMissingFileIsTracked(t *testing.T) {
	fake := hostEnvHost(hostEnvStack.SpecHash()+" "+shaA+" "+envSumA, shaA, "none")

	changes, _ := hostEnvStack.Plan(context.Background(), fake)

	if len(changes) != 1 || !strings.Contains(changes[0].Summary, ".env changed on the host") {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeFromRepoSwitchingToEnvReapplies(t *testing.T) {
	// A stack recorded without env (three fields) and now given env.
	fake := repoStackHost(ports.Output{Stdout: repoStack.SpecHash() + " " + shaA + " " + envSumA}, shaA)

	changes, _ := repoStack.Plan(context.Background(), fake)

	if len(changes) != 1 || changes[0].Summary != "update stack (compose file or env changed)" {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeFromRepoEmptyEnvMapIsLikeNoEnv(t *testing.T) {
	empty := hostEnvStack
	empty.Env = map[string]string{}
	if empty.SpecHash() != hostEnvStack.SpecHash() {
		t.Fatal("env: {} and no env must be the same stack")
	}
}

func TestComposeFromRepoHostEnvAbsentUsesNoEnvFile(t *testing.T) {
	stack := hostEnvStack
	stack.State = modules.StateAbsent
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "x"})

	changes, _ := stack.Plan(context.Background(), fake)

	want := []string{hostEnvCompose + " down --remove-orphans", "rm -rf -- " + shopDir}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}
