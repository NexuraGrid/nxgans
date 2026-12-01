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

// A repo under a home directory: /home/lucia belongs to the repo owner, so
// every command nxgans runs there runs as lucia, never as root.
const (
	homeParents  = `for d in '/' '/home' '/home/lucia' '/home/lucia/apps'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	homeInspect  = `p='/home/lucia/apps/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 4; fi; if [ ! -d "$p" ]; then exit 6; fi; if [ ! -d "$p/.git" ]; then exit 7; fi; stat -c %U -- "$p"`
	homeDelete   = `p='/home/lucia/apps/shop'; if [ -L "$p" ] || [ ! -d "$p/.git" ]; then echo 'refusing to delete: not a git working tree' >&2; exit 1; fi; rm -rf -- "$p"`
	luciaGit     = "runuser -u 'lucia' -- " + gitEnv
	homeTree     = `p='/home/lucia/apps/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -d "$p" ]; then exit 4; fi`
	homeEnv      = `p='/home/lucia/apps/shop/.env'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
	homeExclude  = `p='/home/lucia/apps/shop/.git/info/exclude'; if [ -e "$p" ]; then cat -- "$p"; else exit 3; fi`
	luciaInTree  = luciaGit + " -C '/home/lucia/apps/shop' "
	homeOwnedDir = "root:root:755:/\nroot:root:755:/home\nlucia:lucia:750:/home/lucia\nlucia:lucia:755:/home/lucia/apps\n"
)

var (
	homeRepo      = modules.Repo{Path: "/home/lucia/apps/shop", URL: shopURL, Ref: "main", Owner: "lucia"}
	homeParentOut = ports.Output{Stdout: homeOwnedDir}
	asLucia       = func(script string) string { return "runuser -u 'lucia' -- sh -c " + shq(script) }
)

func TestRepoUnderOwnerHomeIsClonedAsTheOwner(t *testing.T) {
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asLucia(homeInspect), ports.Output{ExitCode: 4}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := homeRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	want := []string{
		"runuser -u 'lucia' -- mkdir -p -- '/home/lucia/apps'",
		"runuser -u 'lucia' -- mkdir -m 0755 -- '/home/lucia/apps/shop'",
		luciaGit + " init -q -- '/home/lucia/apps/shop'",
		luciaInTree + "remote add origin '" + shopURL + "'",
		luciaInTree + "fetch -q --depth 1 origin 'refs/heads/main'",
		luciaInTree + "checkout -q --detach '" + shaA + "'",
	}
	if !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %q", changes[0].Commands)
	}
}

func TestRepoUnderOwnerHomeAtWantedCommitHasNoChanges(t *testing.T) {
	read := `head=$(` + luciaInTree + `rev-parse --verify -q 'HEAD^{commit}') || head=; url=$(` + luciaInTree + `config --get remote.origin.url) || url=; printf '%s\n%s\n' "$head" "$url"`
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asLucia(homeInspect), ports.Output{Stdout: "lucia\n"}).
		On(asLucia(homeExclude), ports.Output{ExitCode: 3}).On(read, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := homeRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}

func TestRepoUnderOwnerHomeIsDeletedAsTheOwner(t *testing.T) {
	gone := modules.Repo{Path: "/home/lucia/apps/shop", Owner: "lucia", State: "absent"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asLucia(homeInspect), ports.Output{Stdout: "lucia\n"}).
		On(asLucia(homeExclude), ports.Output{ExitCode: 3}).
		On(luciaInTree+"status --porcelain --untracked-files=all --ignored=matching", ports.Output{}).
		On("runuser -u 'lucia' -- find '/home/lucia/apps/shop' ! -user 'lucia' -print -quit", ports.Output{}).
		On(luciaInTree+"rev-parse --verify -q 'HEAD^{commit}'", ports.Output{Stdout: shaA + "\n"}).
		On(luciaInTree+"stash list", ports.Output{}).On(luciaInTree+"for-each-ref --format='%(refname)' refs/heads", ports.Output{}).
		On(luciaInTree+"log -g --format=%gs HEAD", ports.Output{Stdout: "checkout: moving from master to FETCH_HEAD\n"})

	changes, err := gone.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{asLucia(homeDelete)}) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoParentRules(t *testing.T) {
	cases := map[string]struct {
		stat string
		want string
	}{
		"another user":      {"root:root:755:/\nroot:root:755:/home\nbob:bob:755:/home/lucia\n", "repo[/home/lucia/apps/shop]: refusing: parent directory /home/lucia is writable by user bob, so the path could be swapped for a symlink; make it owned by root or lucia and not writable by others"},
		"owner, group w":    {"root:root:755:/\nroot:root:755:/home\nlucia:lucia:775:/home/lucia\n", "parent directory /home/lucia is writable by group lucia"},
		"owner, everyone w": {"root:root:755:/\nroot:root:755:/home\nlucia:lucia:757:/home/lucia\n", "parent directory /home/lucia is writable by everyone"},
		"other below owner": {homeOwnedDir[:len(homeOwnedDir)-len("lucia:lucia:755:/home/lucia/apps\n")] + "bob:bob:755:/home/lucia/apps\n", "parent directory /home/lucia/apps is writable by user bob"},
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
	tpl := modules.Template{Path: "/home/lucia/apps/shop/.env", Mode: "0600", Content: []byte("A=1\n"), Source: "shop.env.tmpl", Repo: "/home/lucia/apps/shop", RepoOwner: "lucia"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).On(asLucia(homeTree), ports.Output{}).
		On("runuser -u 'lucia' -- git -C '/home/lucia/apps/shop' ls-files -- ':(literal).env'", ports.Output{}).
		On(asLucia(homeEnv), ports.Output{ExitCode: 3})

	changes, err := tpl.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 || changes[0].Uploads[0].User != "lucia" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

// Below the user's home, the directory is created as that user (it could swap
// anything there, so root must not do it).
func TestFileUnderOwnerHomeIsCreatedAsTheOwner(t *testing.T) {
	f := modules.File{Path: "/home/lucia/apps/shop", Owner: "lucia", State: "directory"}
	fake := porttest.NewFake().On(homeParents, homeParentOut).
		On(`p='/home/lucia/apps/shop'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`, ports.Output{ExitCode: 4})

	changes, err := f.Plan(context.Background(), fake)

	if want := []string{"runuser -u 'lucia' -- mkdir -p -- '/home/lucia/apps/shop'"}; err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}
