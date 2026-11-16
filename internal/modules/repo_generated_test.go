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

const excludeBlock = "# BEGIN nxgans templates\n/.env\n/public/\\*.htaccess\n# END nxgans templates\n"

var (
	genRepo     = func() modules.Repo { r := shopRepo; r.Generated = []string{".env", "public/*.htaccess"}; return r }()
	readExclude = "runuser -u 'deploy' -- sh -c " + shq(`p='/srv/shop/.git/info/exclude'; if [ -e "$p" ]; then cat -- "$p"; else exit 3; fi`)
	lsGenerated = deployGit + " -C '/srv/shop' ls-files -- ':(literal).env' ':(literal)public/*.htaccess'"
	genAtShaA   = func(f *porttest.FakeTransport) *porttest.FakeTransport {
		return f.On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
			On(readShop, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
			On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"}).On(lsGenerated, ports.Output{})
	}
)

func lsTree(target, p string) string {
	return deployGit + " -C '/srv/shop' ls-tree " + shq(target) + " -- " + shq(p)
}

func guard(target, rel string) string {
	parts := strings.Split(rel, "/")
	parents := "p="
	if len(parts) > 1 {
		var ls []string
		for i := 1; i < len(parts); i++ {
			ls = append(ls, lsTree(target, strings.Join(parts[:i], "/")))
		}
		parents = "p=$(" + strings.Join(ls, " && ") + ")"
	}
	msg := rel + " (or a parent directory) is tracked by the repository at main; a template cannot write it"
	return parents + " && f=$(" + lsTree(target, rel) + ") || exit 1; if [ -n \"$f\" ] || printf '%s\\n' \"$p\" | grep -qv -e '^$' -e '^040000 tree '; then echo " + shq(msg) + " >&2; exit 1; fi"
}

func TestRepoCloneExcludesTemplatesAndGuardsCheckout(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := genRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 2 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	clone := cloneCmds("refs/heads/main", shaA)
	want := append(append(clone[:6:6], guard(shaA, ".env"), guard(shaA, "public/*.htaccess")), clone[6])
	if !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %q", changes[0].Commands)
	}
	up := changes[1].Uploads
	if len(up) != 1 || up[0].Path != "/srv/shop/.git/info/exclude" || up[0].User != "deploy" || up[0].Mode != 0o644 || string(up[0].Content) != excludeBlock {
		t.Fatalf("unexpected exclude upload %+v", up)
	}
}

func TestRepoKeepsOtherExcludeLinesAndReplacesItsBlock(t *testing.T) {
	old := "*.log\n# BEGIN nxgans templates\n/old.yaml\n# END nxgans templates\n"
	changes, err := genRepo.Plan(context.Background(), genAtShaA(porttest.NewFake()).On(readExclude, ports.Output{Stdout: old}))

	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if got := string(changes[0].Uploads[0].Content); got != "*.log\n"+excludeBlock {
		t.Fatalf("got %q", got)
	}
}

func TestRepoWithExcludeInPlaceHasNoChanges(t *testing.T) {
	changes, err := genRepo.Plan(context.Background(), genAtShaA(porttest.NewFake()).On(readExclude, ports.Output{Stdout: "*.log\n" + excludeBlock}))
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %+v err=%v", changes, err)
	}
}

func TestRepoWithoutTemplatesRemovesItsBlock(t *testing.T) {
	fake := genAtShaA(porttest.NewFake()).On(readExclude, ports.Output{Stdout: "*.log\n" + excludeBlock})
	changes, err := shopRepo.Plan(context.Background(), fake)
	if err != nil || len(changes) != 1 || string(changes[0].Uploads[0].Content) != "*.log\n" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoRefusesTemplateTrackedAtHead(t *testing.T) {
	fake := genAtShaA(porttest.NewFake()).On(lsGenerated, ports.Output{Stdout: ".env\n"}).On(readExclude, ports.Output{ExitCode: 3})
	_, err := genRepo.Plan(context.Background(), fake)
	if err == nil || !strings.Contains(err.Error(), ".env is tracked by the repository") {
		t.Fatalf("expected tracked refusal, got %v", err)
	}
}

func TestRepoWithoutTemplatesLeavesExcludeUntouched(t *testing.T) {
	for _, current := range []string{"*.log", "*.log\n", ""} {
		changes, err := shopRepo.Plan(context.Background(), genAtShaA(porttest.NewFake()).On(readExclude, ports.Output{Stdout: current}))
		if err != nil || len(changes) != 0 {
			t.Fatalf("%q: expected no changes, got %+v err=%v", current, changes, err)
		}
	}
}

func TestRepoRefusesExcludeBlockWithoutEnd(t *testing.T) {
	broken := "a\n# BEGIN nxgans templates\n/x\nb\n"
	_, err := genRepo.Plan(context.Background(), genAtShaA(porttest.NewFake()).On(readExclude, ports.Output{Stdout: broken}))
	if err == nil || !strings.Contains(err.Error(), "without \"# END nxgans templates\"") {
		t.Fatalf("expected refusal, got %v", err)
	}
}

func TestRepoTrackedAtHeadCanMoveToACommitThatDoesNotTrackIt(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readShop, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
		On(lsMain, ports.Output{Stdout: shaB + "\trefs/heads/main\n"}).
		On(lsGenerated, ports.Output{Stdout: ".env\n"}).On(readExclude, ports.Output{Stdout: excludeBlock}).On(statusShop, ports.Output{})

	changes, err := genRepo.Plan(context.Background(), fake)

	want := []string{
		deployGit + " -C '/srv/shop' fetch -q --depth 1 origin 'refs/heads/main'",
		guard(shaB, ".env"), guard(shaB, "public/*.htaccess"),
		deployGit + " -C '/srv/shop' checkout -q --detach '" + shaB + "'",
	}
	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoGuardChecksEachParent(t *testing.T) {
	want := "p=$(" + lsTree(shaA, "a") + " && " + lsTree(shaA, "a/b") + ") && f=$(" + lsTree(shaA, "a/b/c.env") + ") || exit 1"
	r := shopRepo
	r.Generated = []string{"a/b/c.env"}
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})
	changes, err := r.Plan(context.Background(), fake)
	if err != nil || !strings.HasPrefix(changes[0].Commands[5+1], want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}
