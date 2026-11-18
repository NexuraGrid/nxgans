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

// A repo under a home directory: /home/inre belongs to the repo owner, so
// every command nxgans runs there runs as inre, never as root.
const (
	homeParents  = `for d in '/' '/home' '/home/inre' '/home/inre/apps'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	homeInspect  = `p='/home/inre/apps/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 4; fi; if [ ! -d "$p" ]; then exit 6; fi; if [ ! -d "$p/.git" ]; then exit 7; fi; stat -c %U -- "$p"`
	homeDelete   = `p='/home/inre/apps/shop'; if [ -L "$p" ] || [ ! -d "$p/.git" ]; then echo 'refusing to delete: not a git working tree' >&2; exit 1; fi; rm -rf -- "$p"`
	inreGit      = "runuser -u 'inre' -- " + gitEnv
	homeTree     = `p='/home/inre/apps/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -d "$p" ]; then exit 4; fi`
	homeEnv      = `p='/home/inre/apps/shop/.env'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
	homeExclude  = `p='/home/inre/apps/shop/.git/info/exclude'; if [ -e "$p" ]; then cat -- "$p"; else exit 3; fi`
	inreInTree   = inreGit + " -C '/home/inre/apps/shop' "
	homeOwnedDir = "root:root:755:/\nroot:root:755:/home\ninre:inre:750:/home/inre\ninre:inre:755:/home/inre/apps\n"
)

var (
	homeRepo      = modules.Repo{Path: "/home/inre/apps/shop", URL: shopURL, Ref: "main", Owner: "inre"}
	homeParentOut = ports.Output{Stdout: homeOwnedDir}
	asInre        = func(script string) string { return "runuser -u 'inre' -- sh -c " + shq(script) }
)

func TestRepoUnderOwnerHomeIsClonedAsTheOwner(t *testing.T) {
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asInre(homeInspect), ports.Output{ExitCode: 4}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := homeRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	want := []string{
		"runuser -u 'inre' -- mkdir -p -- '/home/inre/apps'",
		"runuser -u 'inre' -- mkdir -m 0755 -- '/home/inre/apps/shop'",
		inreGit + " init -q -- '/home/inre/apps/shop'",
		inreInTree + "remote add origin '" + shopURL + "'",
		inreInTree + "fetch -q --depth 1 origin 'refs/heads/main'",
		inreInTree + "checkout -q --detach '" + shaA + "'",
	}
	if !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %q", changes[0].Commands)
	}
}

func TestRepoUnderOwnerHomeAtWantedCommitHasNoChanges(t *testing.T) {
	read := `head=$(` + inreInTree + `rev-parse --verify -q 'HEAD^{commit}') || head=; url=$(` + inreInTree + `config --get remote.origin.url) || url=; printf '%s\n%s\n' "$head" "$url"`
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asInre(homeInspect), ports.Output{Stdout: "inre\n"}).
		On(asInre(homeExclude), ports.Output{ExitCode: 3}).On(read, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := homeRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}

func TestRepoUnderOwnerHomeIsDeletedAsTheOwner(t *testing.T) {
	gone := modules.Repo{Path: "/home/inre/apps/shop", Owner: "inre", State: "absent"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asInre(homeInspect), ports.Output{Stdout: "inre\n"}).
		On(asInre(homeExclude), ports.Output{ExitCode: 3}).
		On(inreInTree+"status --porcelain --untracked-files=all --ignored=matching", ports.Output{}).
		On("runuser -u 'inre' -- find '/home/inre/apps/shop' ! -user 'inre' -print -quit", ports.Output{}).
		On(inreInTree+"rev-parse --verify -q 'HEAD^{commit}'", ports.Output{Stdout: shaA + "\n"}).
		On(inreInTree+"stash list", ports.Output{}).On(inreInTree+"for-each-ref --format='%(refname)' refs/heads", ports.Output{}).
		On(inreInTree+"log -g --format=%gs HEAD", ports.Output{Stdout: "checkout: moving from master to FETCH_HEAD\n"})

	changes, err := gone.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{asInre(homeDelete)}) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoParentRules(t *testing.T) {
	cases := map[string]struct {
		stat string
		want string
	}{
		"another user":      {"root:root:755:/\nroot:root:755:/home\nbob:bob:755:/home/inre\n", "repo[/home/inre/apps/shop]: refusing: parent directory /home/inre is writable by user bob, so the path could be swapped for a symlink; make it owned by root or inre and not writable by others"},
		"owner, group w":    {"root:root:755:/\nroot:root:755:/home\ninre:inre:775:/home/inre\n", "parent directory /home/inre is writable by group inre"},
		"owner, everyone w": {"root:root:755:/\nroot:root:755:/home\ninre:inre:757:/home/inre\n", "parent directory /home/inre is writable by everyone"},
		"other below owner": {homeOwnedDir[:len(homeOwnedDir)-len("inre:inre:755:/home/inre/apps\n")] + "bob:bob:755:/home/inre/apps\n", "parent directory /home/inre/apps is writable by user bob"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fake := porttest.NewFake().On(homeParents, ports.Output{Stdout: c.stat})
			_, err := homeRepo.Plan(context.Background(), fake)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestTemplateInRepoUnderOwnerHomeIsWrittenAsTheOwner(t *testing.T) {
	tpl := modules.Template{Path: "/home/inre/apps/shop/.env", Mode: "0600", Content: []byte("A=1\n"), Source: "shop.env.tmpl", Repo: "/home/inre/apps/shop", RepoOwner: "inre"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asInre(homeTree), ports.Output{}).
		On("runuser -u 'inre' -- git -C '/home/inre/apps/shop' ls-files -- ':(literal).env'", ports.Output{}).
		On(asInre(homeEnv), ports.Output{ExitCode: 3})

	changes, err := tpl.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 || changes[0].Uploads[0].User != "inre" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

// Below the user's home, the directory is created as that user (it could swap
// anything there, so root must not do it).
func TestFileUnderOwnerHomeIsCreatedAsTheOwner(t *testing.T) {
	f := modules.File{Path: "/home/inre/apps/shop", Owner: "inre", State: "directory"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).
		On(`p='/home/inre/apps/shop'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`, ports.Output{ExitCode: 4})

	changes, err := f.Plan(context.Background(), fake)

	if want := []string{"runuser -u 'inre' -- mkdir -p -- '/home/inre/apps/shop'"}; err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}
