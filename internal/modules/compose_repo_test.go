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

// A stack built from the docker-compose.yml of the /srv/shop working tree.
const (
	repoStackCompose = "docker compose -p 'shop' -f '/srv/shop/docker-compose.yml' --env-file '/opt/nxgans/compose/shop/.env'"
	repoStackHead    = deployGit + " -C '/srv/shop' rev-parse --verify -q 'HEAD^{commit}'"
)

var repoStack = modules.ComposeStack{
	Name: "shop",
	Repo: &shopRepo,
	File: "docker-compose.yml",
	Env:  map[string]string{"POSTGRES_PASSWORD": "s3cret"},
}

func repoStackSpec() string {
	return "c=$(" + repoStackHead + ") && printf '%s %s' '" + repoStack.SpecHash() + "' \"$c\" > '/opt/nxgans/compose/shop/.nxgans-spec'"
}

func repoStackHost(spec ports.Output, remote string) *porttest.FakeTransport {
	return porttest.NewFake().On(readShopSpec, spec).On(lsMain, ports.Output{Stdout: remote + "\trefs/heads/main\n"})
}

func TestComposeFromRepoMissingStackIsBuiltAndStarted(t *testing.T) {
	fake := repoStackHost(ports.Output{ExitCode: 3}, shaA)

	changes, err := repoStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	want := []string{repoStackCompose + " up -d --build --remove-orphans", repoStackSpec()}
	if !reflect.DeepEqual(c.Commands, want) {
		t.Fatalf("got %q", c.Commands)
	}
	if c.Summary != "create stack from repo /srv/shop at aaaaaaaaaaaa" {
		t.Fatalf("got summary %q", c.Summary)
	}
	if len(c.Uploads) != 1 || c.Uploads[0].Path != "/opt/nxgans/compose/shop/.env" ||
		string(c.Uploads[0].Content) != "POSTGRES_PASSWORD='s3cret'\n" || c.Uploads[0].Mode != 0o600 {
		t.Fatalf("unexpected uploads: %+v", c.Uploads)
	}
	if strings.Contains(c.Summary+strings.Join(c.Commands, " "), "s3cret") {
		t.Fatal("secret leaked")
	}
}

func TestComposeFromRepoUpToDateAndRunningHasNoChanges(t *testing.T) {
	fake := repoStackHost(ports.Output{Stdout: repoStack.SpecHash() + " " + shaA}, shaA).
		On(repoStackCompose+" config --services", ports.Output{Stdout: "app\ndb\n"}).
		On(repoStackCompose+" ps --services --status running", ports.Output{Stdout: "db\napp\n"})

	changes, err := repoStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestComposeFromRepoNewCommitIsRebuilt(t *testing.T) {
	fake := repoStackHost(ports.Output{Stdout: repoStack.SpecHash() + " " + shaA}, shaB)

	changes, err := repoStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if changes[0].Summary != "rebuild stack: repo /srv/shop aaaaaaaaaaaa -> bbbbbbbbbbbb" {
		t.Fatalf("got summary %q", changes[0].Summary)
	}
	if !reflect.DeepEqual(changes[0].Commands, []string{repoStackCompose + " up -d --build --remove-orphans", repoStackSpec()}) {
		t.Fatalf("got %q", changes[0].Commands)
	}
}

func TestComposeFromRepoChangedEnvIsRebuilt(t *testing.T) {
	fake := repoStackHost(ports.Output{Stdout: "oldhash " + shaA}, shaA)

	changes, _ := repoStack.Plan(context.Background(), fake)

	if len(changes) != 1 || changes[0].Summary != "update stack (compose file or env changed)" ||
		changes[0].Commands[0] != repoStackCompose+" up -d --build --remove-orphans" {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeFromRepoStoppedServiceIsStartedWithoutBuild(t *testing.T) {
	fake := repoStackHost(ports.Output{Stdout: repoStack.SpecHash() + " " + shaA}, shaA).
		On(repoStackCompose+" config --services", ports.Output{Stdout: "app\ndb\n"}).
		On(repoStackCompose+" ps --services --status running", ports.Output{Stdout: "db\n"})

	changes, _ := repoStack.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{repoStackCompose + " up -d --remove-orphans"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestComposeFromRepoPinnedCommitNeedsNoNetwork(t *testing.T) {
	pinned := shopRepo
	pinned.Ref = shaB
	stack := repoStack
	stack.Repo = &pinned
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: stack.SpecHash() + " " + shaA})

	changes, err := stack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !strings.Contains(changes[0].Summary, "-> bbbbbbbbbbbb") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeFromRepoUnknownCommitIsRebuiltAfterTheRepo(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: repoStack.SpecHash() + " " + shaA}).
		On(lsMain, ports.Output{ExitCode: 127}) // git is installed later in the run

	changes, err := repoStack.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Summary != "rebuild stack (after the repo /srv/shop is updated)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestComposeFromRepoWithoutEnvWritesAnEmptyEnvFile(t *testing.T) {
	stack := repoStack
	stack.Env = nil
	fake := repoStackHost(ports.Output{ExitCode: 3}, shaA)

	changes, _ := stack.Plan(context.Background(), fake)

	if len(changes) != 1 || len(changes[0].Uploads) != 1 || len(changes[0].Uploads[0].Content) != 0 {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeFromRepoAbsentIsBroughtDown(t *testing.T) {
	stack := repoStack
	stack.State = modules.StateAbsent
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "x"})

	changes, _ := stack.Plan(context.Background(), fake)

	want := []string{repoStackCompose + " down --remove-orphans", "rm -rf -- " + shopDir}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestComposeFromRepoRejectsFileOutsideTheTree(t *testing.T) {
	for _, file := range []string{"", "../compose.yaml", "/srv/shop/compose.yaml", "a/../compose.yaml", "."} {
		stack := repoStack
		stack.File = file
		if _, err := stack.Plan(context.Background(), porttest.NewFake()); err == nil || !strings.Contains(err.Error(), "file") {
			t.Fatalf("file %q: got err=%v", file, err)
		}
	}
}

func TestComposeFromRepoAbsentStillNeedsItsFile(t *testing.T) {
	stack := repoStack
	stack.State = modules.StateAbsent
	stack.File = ""
	if _, err := stack.Plan(context.Background(), porttest.NewFake()); err == nil || !strings.Contains(err.Error(), "file") {
		t.Fatalf("got err=%v", err)
	}
}

func TestComposeUploadedFileKeepsItsSpecHash(t *testing.T) {
	// Adding repo stacks must not re-apply every existing stack.
	if got := shop.SpecHash(); got != "152b31606b031e01" {
		t.Fatalf("got %q", got)
	}
}
