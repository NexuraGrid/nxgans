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
	shopURL     = "https://github.com/acme/shop.git"
	inspectShop = `p='/srv/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 4; fi; if [ ! -d "$p" ]; then exit 6; fi; if [ ! -d "$p/.git" ]; then exit 7; fi; stat -c %U -- "$p"`
	shopParents = `for d in '/' '/srv'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	gitEnv      = "env GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=https git"
	deployGit   = "runuser -u 'deploy' -- " + gitEnv
	readShop    = `head=$(` + deployGit + ` -C '/srv/shop' rev-parse --verify -q 'HEAD^{commit}') || head=; url=$(` + deployGit + ` -C '/srv/shop' config --get remote.origin.url) || url=; printf '%s\n%s\n' "$head" "$url"`
	lsMain      = gitEnv + " ls-remote -- '" + shopURL + "' 'refs/tags/main' 'refs/tags/main^{}' 'refs/heads/main'"
	lsV12       = gitEnv + " ls-remote -- '" + shopURL + "' 'refs/tags/v1.2.0' 'refs/tags/v1.2.0^{}' 'refs/heads/v1.2.0'"
	shaA        = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaB        = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	shaC        = "cccccccccccccccccccccccccccccccccccccccc"
)

var (
	shopRepo   = modules.Repo{Path: "/srv/shop", URL: shopURL, Ref: "main", Owner: "deploy"}
	safeParent = ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\n"}
)

func cloneCmds(refspec, target string) []string {
	return []string{
		"mkdir -p -- '/srv'",
		"mkdir -m 0755 -- '/srv/shop'",
		"chown -h 'deploy' -- '/srv/shop'",
		deployGit + " init -q -- '/srv/shop'",
		deployGit + " -C '/srv/shop' remote add origin '" + shopURL + "'",
		deployGit + " -C '/srv/shop' fetch -q --depth 1 origin '" + refspec + "'",
		deployGit + " -C '/srv/shop' checkout -q --detach '" + target + "'",
	}
}

func TestRepoMissingIsClonedAtBranch(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := shopRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	if !reflect.DeepEqual(changes[0].Commands, cloneCmds("refs/heads/main", shaA)) {
		t.Fatalf("got %q", changes[0].Commands)
	}
	if changes[0].Resource != "repo[/srv/shop]" || changes[0].Summary != "clone "+shopURL+" at main (aaaaaaaaaaaa)" {
		t.Fatalf("got %+v", changes[0])
	}
}

func TestRepoAtWantedCommitHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{ExitCode: 3}).On(readShop, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := shopRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}

func TestRepoBranchMovedIsUpdated(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{ExitCode: 3}).On(readShop, ports.Output{Stdout: shaA + "\n" + shopURL + "\n"}).
		On(lsMain, ports.Output{Stdout: shaB + "\trefs/heads/main\n"}).On(statusShop, ports.Output{})

	changes, err := shopRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || changes[0].Summary != "update aaaaaaaaaaaa -> bbbbbbbbbbbb (main)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	want := []string{
		deployGit + " -C '/srv/shop' fetch -q --depth 1 origin 'refs/heads/main'",
		deployGit + " -C '/srv/shop' checkout -q --detach '" + shaB + "'",
	}
	if !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %q", changes[0].Commands)
	}
}

func TestRepoChangedURLIsSetBeforeFetching(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{ExitCode: 3}).On(readShop, ports.Output{Stdout: shaA + "\nhttps://github.com/old/shop.git\n"}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := shopRepo.Plan(context.Background(), fake)

	want := []string{deployGit + " -C '/srv/shop' remote set-url origin '" + shopURL + "'"}
	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, want) ||
		changes[0].Summary != "set origin https://github.com/old/shop.git -> "+shopURL {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoAnnotatedTagUsesItsCommit(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsV12, ports.Output{Stdout: shaC + "\trefs/tags/v1.2.0\n" + shaA + "\trefs/tags/v1.2.0^{}\n" + shaB + "\trefs/heads/v1.2.0\n"})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, cloneCmds("+refs/tags/v1.2.0:refs/tags/v1.2.0", shaA)) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoLightweightTagWinsOverBranch(t *testing.T) {
	r := shopRepo
	r.Ref = "v1.2.0"
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsV12, ports.Output{Stdout: shaB + "\trefs/heads/v1.2.0\n" + shaC + "\trefs/tags/v1.2.0\n"})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, cloneCmds("+refs/tags/v1.2.0:refs/tags/v1.2.0", shaC)) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoCommitRefNeedsNoNetworkToPlan(t *testing.T) {
	r := shopRepo
	r.Ref = shaB
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(readExclude, ports.Output{ExitCode: 3}).On(readShop, ports.Output{Stdout: shaB + "\n" + shopURL + "\n"})

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}

func TestRepoCommitRefIsClonedBySHA(t *testing.T) {
	r := shopRepo
	r.Ref = shaB
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent)

	changes, err := r.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, cloneCmds(shaB, shaB)) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestRepoWithoutGitStillPlansTheClone(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(lsMain, ports.Output{ExitCode: 127, Stderr: "sh: git: not found"})

	changes, err := shopRepo.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, cloneCmds("main", "FETCH_HEAD")) ||
		changes[0].Summary != "clone "+shopURL+" at main (git is not installed yet)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoPlanErrors(t *testing.T) {
	cases := []struct {
		name    string
		inspect ports.Output
		ls      ports.Output
		parent  ports.Output
		want    string
	}{
		{"ref not found", ports.Output{ExitCode: 4}, ports.Output{}, safeParent, `ref "main" not found`},
		{"owned by another user", ports.Output{Stdout: "root\n"}, ports.Output{}, safeParent, "owned by root, not deploy"},
		{"not a git repository", ports.Output{ExitCode: 7}, ports.Output{}, safeParent, "exists and is not a git repository"},
		{"not a directory", ports.Output{ExitCode: 6}, ports.Output{}, safeParent, "exists and is not a directory"},
		{"symlink", ports.Output{ExitCode: 5}, ports.Output{}, safeParent, "refusing to manage a symbolic link"},
		{"writable parent", ports.Output{ExitCode: 4}, ports.Output{}, ports.Output{Stdout: "root:root:755:/\nwww-data:www-data:755:/srv\n"}, "parent directory /srv is writable by user www-data"},
		{"ls-remote fails", ports.Output{ExitCode: 4}, ports.Output{ExitCode: 128, Stderr: "fatal: repository not found"}, safeParent, "repository not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := porttest.NewFake().On(inspectShop, c.inspect).On(shopParents, c.parent).On(lsMain, c.ls)
			_, err := shopRepo.Plan(context.Background(), fake)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "repo[/srv/shop]: ") {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestRepoInvalidFieldsAreRejected(t *testing.T) {
	cases := map[string]modules.Repo{
		"path must be absolute":            {Path: "srv/shop", URL: shopURL, Ref: "main", Owner: "deploy"},
		"path must be canonical":           {Path: "/srv/../shop", URL: shopURL, Ref: "main", Owner: "deploy"},
		"url must be an https:// URL":      {Path: "/srv/shop", URL: "ext::sh -c touch% /tmp/x", Ref: "main", Owner: "deploy"},
		"invalid ref":                      {Path: "/srv/shop", URL: shopURL, Ref: "../main", Owner: "deploy"},
		"ref is required":                  {Path: "/srv/shop", URL: shopURL, Owner: "deploy"},
		"owner is required":                {Path: "/srv/shop", URL: shopURL, Ref: "main"},
		"invalid user name":                {Path: "/srv/shop", URL: shopURL, Ref: "main", Owner: "-rf"},
		"state absent takes no deploy key": {Path: "/srv/shop", Owner: "deploy", State: "absent", Generated: []string{".env"}},
		"owner is required (git":           {Path: "/srv/shop", State: "absent"},
		"cannot be the root directory":     {Path: "/", URL: shopURL, Ref: "main", Owner: "deploy"},
		"invalid ref \"-x\"":               {Path: "/srv/shop", URL: shopURL, Ref: "-x", Owner: "deploy"},
		"invalid ref \"main.lock\"":        {Path: "/srv/shop", URL: shopURL, Ref: "main.lock", Owner: "deploy"},
		"invalid ref \"feature//x\"":       {Path: "/srv/shop", URL: shopURL, Ref: "feature//x", Owner: "deploy"},
		"invalid ref \"HEAD@{1}\"":         {Path: "/srv/shop", URL: shopURL, Ref: "HEAD@{1}", Owner: "deploy"},
	}
	for want, r := range cases {
		fake := porttest.NewFake()
		if _, err := r.Plan(context.Background(), fake); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%+v: got %v, want %q", r, err, want)
		}
		if len(fake.Ran) != 0 {
			t.Fatalf("%+v: ran %q before validating", r, fake.Ran)
		}
	}
}

const privURL = "git@github.com:acme/shop.git"

func privGit() string {
	dir := shopKeyDir()
	return "env GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=ssh GIT_SSH_COMMAND='ssh -F /dev/null -i " + dir +
		"/deploy_key -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=" +
		dir + "/known_hosts -o GlobalKnownHostsFile=/dev/null' git"
}

func privRepo() modules.Repo {
	k := shopKey
	return modules.Repo{Path: "/srv/shop", URL: privURL, Ref: "main", Owner: "deploy", Key: &k}
}

func privCloneCmds(refspec, target string) []string {
	g := "runuser -u 'deploy' -- " + privGit()
	return []string{
		"mkdir -p -- '/srv'",
		"mkdir -m 0755 -- '/srv/shop'",
		"chown -h 'deploy' -- '/srv/shop'",
		g + " init -q -- '/srv/shop'",
		g + " -C '/srv/shop' remote add origin '" + privURL + "'",
		g + " -C '/srv/shop' fetch -q --depth 1 origin '" + refspec + "'",
		g + " -C '/srv/shop' checkout -q --detach '" + target + "'",
	}
}

func TestPrivateRepoIsClonedWithItsDeployKey(t *testing.T) {
	ls := privGit() + " ls-remote -- '" + privURL + "' 'refs/tags/main' 'refs/tags/main^{}' 'refs/heads/main'"
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(keyInspect(shopKeyDir()), keyInstalled()).On(ls, ports.Output{Stdout: shaA + "\trefs/heads/main\n"})

	changes, err := privRepo().Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, privCloneCmds("refs/heads/main", shaA)) ||
		changes[0].Summary != "clone "+privURL+" at main (aaaaaaaaaaaa)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestPrivateRepoWithoutKeyOnHostFetchesTheRefByName(t *testing.T) {
	fake := porttest.NewFake().On(inspectShop, ports.Output{ExitCode: 4}).On(shopParents, safeParent).
		On(keyInspect(shopKeyDir()), ports.Output{Stdout: "missing\nmissing\nmissing\nmissing\nmissing\n"})

	changes, err := privRepo().Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, privCloneCmds("main", "FETCH_HEAD")) ||
		changes[0].Summary != "clone "+privURL+" at main (deploy key is installed first)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestPrivateRepoUpdateWithOutdatedKeyOnHost(t *testing.T) {
	g := "runuser -u 'deploy' -- " + privGit()
	read := `head=$(` + g + ` -C '/srv/shop' rev-parse --verify -q 'HEAD^{commit}') || head=; url=$(` + g + ` -C '/srv/shop' config --get remote.origin.url) || url=; printf '%s\n%s\n' "$head" "$url"`
	fake := porttest.NewFake().On(inspectShop, ports.Output{Stdout: "deploy\n"}).On(shopParents, safeParent).
		On(read, ports.Output{Stdout: shaA + "\n" + privURL + "\n"}).On(readExclude, ports.Output{ExitCode: 3}).
		On(g+" -C '/srv/shop' status --porcelain --untracked-files=no", ports.Output{}).
		On(keyInspect(shopKeyDir()), ports.Output{Stdout: strings.Replace(keyInstalled().Stdout, hexSum(testKey), hexSum("old"), 1)})

	changes, err := privRepo().Plan(context.Background(), fake)

	want := []string{g + " -C '/srv/shop' fetch -q --depth 1 origin 'main'", g + " -C '/srv/shop' checkout -q --detach 'FETCH_HEAD'"}
	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, want) ||
		changes[0].Summary != "update aaaaaaaaaaaa -> main (deploy key is installed first)" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestPrivateRepoURLRules(t *testing.T) {
	k := shopKey
	cases := map[string]modules.Repo{
		"url must be ssh":           {Path: "/srv/shop", URL: shopURL, Ref: "main", Owner: "deploy", Key: &k},
		"ssh urls need deploy_key":  {Path: "/srv/shop", URL: privURL, Ref: "main", Owner: "deploy"},
		"url must be ssh (git@host": {Path: "/srv/shop", URL: "git@-oProxyCommand=touch:x", Ref: "main", Owner: "deploy", Key: &k},
		"url must be ssh (git@":     {Path: "/srv/shop", URL: "ssh://git@host/-x 'y'", Ref: "main", Owner: "deploy", Key: &k},
	}
	for want, r := range cases {
		fake := porttest.NewFake()
		if _, err := r.Plan(context.Background(), fake); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: got %v, want %q", r.URL, err, want)
		}
		if len(fake.Ran) != 0 {
			t.Fatalf("ran %q before validating", fake.Ran)
		}
	}
	for _, ok := range []string{"git@github.com:acme/shop.git", "ssh://git@git.acme.test:2222/acme/shop.git"} {
		if host, valid := modules.RepoSSHHost(ok); !valid || host == "" {
			t.Fatalf("%q: got %q %v", ok, host, valid)
		}
	}
	if host, _ := modules.RepoSSHHost("git@github.com:acme/shop.git"); host != "github.com" {
		t.Fatalf("got %q", host)
	}
}
