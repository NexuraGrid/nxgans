package modules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const statusShop = deployGit + " -C '/srv/shop' status --porcelain --untracked-files=no"

func shopAt(head, remote string) *porttest.FakeTransport {
	return porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readShop, ports.Output{Stdout: head + "\n" + shopURL + "\n"}).On(readExclude, ports.Output{ExitCode: 3}).
		On(lsMain, ports.Output{Stdout: remote + "\trefs/heads/main\n"})
}

func TestRepoWithHostEditsRefusesToUpdate(t *testing.T) {
	fake := shopAt(shaA, shaB).On(statusShop, ports.Output{Stdout: " M config/app.php\nD  public/index.php\n"})

	_, err := shopRepo.Plan(context.Background(), fake)

	want := "repo[/srv/shop]: modified on the host: config/app.php, public/index.php (commit, stash or discard them by hand; nxgans never discards host edits)"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestRepoCleanTreeIsUpdated(t *testing.T) {
	fake := shopAt(shaA, shaB).On(statusShop, ports.Output{})
	changes, err := shopRepo.Plan(context.Background(), fake)
	if err != nil || len(changes) != 1 || !strings.Contains(changes[0].Summary, "update") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAtRefIgnoresHostEdits(t *testing.T) {
	fake := shopAt(shaA, shaA).On(statusShop, ports.Output{Stdout: " M config/app.php\n"})
	changes, err := shopRepo.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	for _, cmd := range fake.Ran {
		if cmd == statusShop {
			t.Fatalf("status must only run before a checkout")
		}
	}
}

func TestRepoRenamedOnHostListsBothPaths(t *testing.T) {
	fake := shopAt(shaA, shaB).On(statusShop, ports.Output{Stdout: "R  old.php -> new.php\n"})
	_, err := shopRepo.Plan(context.Background(), fake)
	if err == nil || !strings.Contains(err.Error(), "modified on the host: old.php -> new.php") {
		t.Fatalf("got %v", err)
	}
}

func TestRepoHostEditsListsAtMostTenFiles(t *testing.T) {
	var status strings.Builder
	for i := 0; i < 12; i++ {
		status.WriteString(" M f" + string(rune('a'+i)) + "\n")
	}
	_, err := shopRepo.Plan(context.Background(), shopAt(shaA, shaB).On(statusShop, ports.Output{Stdout: status.String()}))
	if err == nil || !strings.Contains(err.Error(), "fj and 2 more (commit") {
		t.Fatalf("got %v", err)
	}
}
