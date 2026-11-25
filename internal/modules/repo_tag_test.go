package modules_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// A tag ref is fetched into refs/tags/<tag> of the clone, not only into
// FETCH_HEAD, so tools that read tags (git describe, Go's version stamping)
// see the release the tree is checked out at.

const (
	fetchTagV12 = deployGit + " -C '/srv/shop' fetch -q --depth 1 origin '+refs/tags/v1.2.0:refs/tags/v1.2.0'"
	localTagV12 = deployGit + " -C '/srv/shop' rev-parse -q --verify 'refs/tags/v1.2.0^{commit}'"
)

func tagRepoAt(head string) *porttest.FakeTransport {
	return porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{ExitCode: 3}).On(readShop, ports.Output{Stdout: head + "\n" + shopURL + "\n"}).
		On(lsV12, ports.Output{Stdout: shaC + "\trefs/tags/v1.2.0\n" + shaA + "\trefs/tags/v1.2.0^{}\n"})
}

func TestRepoTagUpdateFetchesTheTag(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := tagRepoAt(shaB).On(statusShop, ports.Output{})

	changes, err := r.Plan(context.Background(), fake)

	want := []string{fetchTagV12, deployGit + " -C '/srv/shop' checkout -q --detach '" + shaA + "'"}
	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, want) ||
		changes[0].Summary != "update bbbbbbbbbbbb -> aaaaaaaaaaaa (v1.2.0)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAtTagCommitWithoutTheTagFetchesIt(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := tagRepoAt(shaA).On(localTagV12, ports.Output{ExitCode: 1})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{fetchTagV12}) ||
		changes[0].Summary != "fetch tag v1.2.0 (missing in the clone)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAtTagCommitWithAnOldTagFetchesIt(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := tagRepoAt(shaA).On(localTagV12, ports.Output{Stdout: shaB + "\n"})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{fetchTagV12}) ||
		changes[0].Summary != "fetch tag v1.2.0 (points at bbbbbbbbbbbb in the clone)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAtTagWithTheTagHasNoChanges(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := tagRepoAt(shaA).On(localTagV12, ports.Output{Stdout: shaA + "\n"})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}
