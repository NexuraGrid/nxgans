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
	statusAllShop = deployGit + " -C '/srv/shop' status --porcelain --untracked-files=all --ignored=matching"
	deleteShop    = `p='/srv/shop'; if [ -L "$p" ] || [ ! -d "$p/.git" ]; then echo 'refusing to delete: not a git working tree' >&2; exit 1; fi; rm -rf -- "$p"`
	othersShop    = `find '/srv/shop' ! -user 'deploy' -print -quit`
	stashShop     = deployGit + " -C '/srv/shop' stash list"
	branchesShop  = deployGit + " -C '/srv/shop' for-each-ref --format='%(refname)' refs/heads"
	reflogShop    = deployGit + " -C '/srv/shop' log -g --format=%gs HEAD"
	headShop      = deployGit + " -C '/srv/shop' rev-parse --verify -q 'HEAD^{commit}'"
)

var goneShop = modules.Repo{Path: "/srv/shop", Owner: "deploy", State: "absent"}

func absentHost(status string) *porttest.FakeTransport {
	return porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{Stdout: excludeBlock}).On(statusAllShop, ports.Output{Stdout: status}).
		On(headShop, ports.Output{Stdout: shaA + "\n"}).On(othersShop, ports.Output{}).
		On(stashShop, ports.Output{}).On(branchesShop, ports.Output{}).
		On(reflogShop, ports.Output{Stdout: "checkout: moving from master to FETCH_HEAD\n"})
}

func TestRepoAbsentDeletesACleanTree(t *testing.T) {
	changes, err := goneShop.Plan(context.Background(), absentHost("!! .env\n!! public/*.htaccess\n"))

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{deleteShop}) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if changes[0].Summary != "delete working tree (at aaaaaaaaaaaa)" {
		t.Fatalf("summary %q", changes[0].Summary)
	}
}

func TestRepoAbsentMissingHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent)
	changes, err := goneShop.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAbsentRefusals(t *testing.T) {
	cases := map[string]struct {
		host *porttest.FakeTransport
		want string
	}{
		"host edits":       {absentHost(" M config/app.php\n!! .env\n"), "repo[/srv/shop]: modified on the host: config/app.php (copy them elsewhere or discard them by hand first; deleting the tree would lose them)"},
		"unreadable dir":   {absentHost("").On(statusAllShop, ports.Output{Stderr: "warning: could not open directory 'secret/': Permission denied\n"}), "git could not read the whole tree (warning: could not open directory 'secret/': Permission denied)"},
		"other user files": {absentHost("").On(othersShop, ports.Output{Stdout: "/srv/shop/storage/up.jpg\n"}), "has files owned by another user than deploy: /srv/shop/storage/up.jpg"},
		"stash":            {absentHost("").On(stashShop, ports.Output{Stdout: "stash@{0}: WIP on (no branch)\n"}), "has work saved only in git (a stash)"},
		"branch":           {absentHost("").On(branchesShop, ports.Output{Stdout: "refs/heads/hotfix\n"}), "has work saved only in git (branch hotfix)"},
		"local commit":     {absentHost("").On(reflogShop, ports.Output{Stdout: "checkout: moving from x to FETCH_HEAD\ncommit: hotfix\n"}), "has work saved only in git (a local commit)"},
		"revert":           {absentHost("").On(reflogShop, ports.Output{Stdout: "revert: Revert \"c2\"\ncheckout: moving from master to FETCH_HEAD\n"}), "has work saved only in git (a local commit)"},
		"am":               {absentHost("").On(reflogShop, ports.Output{Stdout: "am: c2\ncheckout: moving from master to FETCH_HEAD\n"}), "has work saved only in git (a local commit)"},
		"reset":            {absentHost("").On(reflogShop, ports.Output{Stdout: "reset: moving to HEAD~1\ncheckout: moving from master to FETCH_HEAD\n"}), "has work saved only in git (a local commit)"},
		"files not in git": {absentHost("?? notes.txt\n!! .env\n!! storage/\n"), "repo[/srv/shop]: has files that are not in git: notes.txt, storage/ (move them away or delete them by hand first)"},
		"not a git repo":   {porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 7}).On(shopParents, safeParent), "repo[/srv/shop]: exists and is not a git repository (move it away or choose another path)"},
		"other owner":      {porttest.NewFake().On(inspectShop, ports.Output{Stdout: "root\n"}).On(shopParents, safeParent), "owned by root, not deploy"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := goneShop.Plan(context.Background(), c.host)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestRepoAbsentListsAtMostTenFiles(t *testing.T) {
	var status strings.Builder
	for i := 0; i < 12; i++ {
		status.WriteString("?? f" + string(rune('a'+i)) + "\n")
	}
	_, err := goneShop.Plan(context.Background(), absentHost(status.String()))
	if err == nil || !strings.Contains(err.Error(), "fj and 2 more (move") {
		t.Fatalf("got %v", err)
	}
}

const listKeys = "if [ -d '/etc/nxgans/repos' ] && [ ! -L '/etc/nxgans/repos' ]; then ls -A -- '/etc/nxgans/repos'; fi"

func TestRepoKeysRemovesKeysOfReposNotInTheState(t *testing.T) {
	keep := modules.RepoKey{Repo: "/srv/shop"}.Dir()
	keepName := keep[strings.LastIndex(keep, "/")+1:]
	fake := porttest.NewFake().On(listKeys, ports.Output{Stdout: keepName + "\n0123456789abcdef\nnotes\n"}).
		On("for d in '/' '/etc' '/etc/nxgans' '/etc/nxgans/repos'; do if [ -e \"$d\" ] || [ -L \"$d\" ]; then stat -c '%U:%G:%a:%n' -- \"$d\" || exit 1; fi; done",
			ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\nroot:root:711:/etc/nxgans\nroot:root:711:/etc/nxgans/repos\n"})

	changes, err := modules.RepoKeys{Keep: []string{"/srv/shop"}}.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{"rm -rf -- '/etc/nxgans/repos/0123456789abcdef'"}) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if changes[0].Resource != "repo-keys[/etc/nxgans/repos]" || !strings.Contains(changes[0].Summary, "no longer in the state") {
		t.Fatalf("got %+v", changes[0])
	}
}

func TestRepoKeysWithNothingToRemoveHasNoChanges(t *testing.T) {
	changes, err := modules.RepoKeys{}.Plan(context.Background(), porttest.NewFake().On(listKeys, ports.Output{}))
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}
