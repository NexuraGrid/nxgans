package modules_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	testKey        = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\n"
	testKnownHosts = "git.acme.test ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample\n"
)

var shopKey = modules.RepoKey{Repo: "/srv/shop", Owner: "deploy", Key: []byte(testKey), KnownHosts: []byte(testKnownHosts)}

func shopKeyDir() string {
	sum := sha256.Sum256([]byte("/srv/shop"))
	return "/etc/nxgans/repos/" + hex.EncodeToString(sum[:8])
}

func keyInspect(dir string) string {
	return "for d in '/etc/nxgans' '/etc/nxgans/repos' '" + dir + `'; do if [ -d "$d" ] && [ ! -L "$d" ]; then stat -c '%U %a' -- "$d"; else echo missing; fi; done; ` +
		"for f in '" + dir + "/deploy_key' '" + dir + `/known_hosts'; do if [ -f "$f" ] && [ ! -L "$f" ]; then printf '%s ' "$(stat -c '%U %a' -- "$f")"; sha256sum < "$f" | cut -d' ' -f1; else echo missing; fi; done`
}

func keyParents(dir string) string {
	return "for d in '/' '/etc' '/etc/nxgans' '/etc/nxgans/repos' '" + dir + `'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
}

func hexSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func keyInstalled() ports.Output {
	return ports.Output{Stdout: "root 711\nroot 711\nroot 711\ndeploy 600 " + hexSum(testKey) + "\nroot 644 " + hexSum(testKnownHosts) + "\n"}
}

func TestRepoKeyMissingIsInstalled(t *testing.T) {
	dir := shopKeyDir()
	fake := porttest.NewFake().On(keyInspect(dir), ports.Output{Stdout: "root 700\nmissing\nmissing\nmissing\nmissing\n"}).
		On(keyParents(dir), ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\nroot:root:700:/etc/nxgans\n"})

	changes, err := shopKey.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if c.Resource != "repo-key[/srv/shop]" || c.Summary != "install deploy key for deploy" {
		t.Fatalf("got %+v", c)
	}
	wantUploads := []domain.Upload{
		{Path: dir + "/deploy_key", Content: []byte(testKey), Mode: 0o600},
		{Path: dir + "/known_hosts", Content: []byte(testKnownHosts), Mode: 0o644},
	}
	if !reflect.DeepEqual(c.Uploads, wantUploads) {
		t.Fatalf("got uploads %+v", c.Uploads)
	}
	wantCmds := []string{
		"chown -h root:root -- '/etc/nxgans' && chmod 0711 -- '/etc/nxgans'",
		"chown -h root:root -- '/etc/nxgans/repos' && chmod 0711 -- '/etc/nxgans/repos'",
		"chown -h root:root -- '" + dir + "' && chmod 0711 -- '" + dir + "'",
		"chown -h 'deploy' -- '" + dir + "/deploy_key'",
	}
	if !reflect.DeepEqual(c.Commands, wantCmds) {
		t.Fatalf("got %q", c.Commands)
	}
	for _, s := range append(append([]string{c.Summary}, c.Commands...), fake.Ran...) {
		if strings.Contains(s, "PRIVATE KEY") || strings.Contains(s, "b3BlbnNzaC1rZXktdjEAAAAA") {
			t.Fatalf("the key leaked into %q", s)
		}
	}
}

func TestRepoKeyInstalledHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(keyInspect(shopKeyDir()), keyInstalled())

	changes, err := shopKey.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %+v err=%v", changes, err)
	}
}

func TestRepoKeyIsReinstalledWhenAnythingDiffers(t *testing.T) {
	good := keyInstalled().Stdout
	cases := map[string]string{
		"rotated key":       strings.Replace(good, hexSum(testKey), hexSum("old"), 1),
		"loose mode":        strings.Replace(good, "deploy 600", "deploy 644", 1),
		"wrong owner":       strings.Replace(good, "deploy 600", "root 600", 1),
		"changed hosts":     strings.Replace(good, hexSum(testKnownHosts), hexSum("x"), 1),
		"dir not traversal": strings.Replace(good, "root 711\nroot 711\nroot 711", "root 711\nroot 711\nroot 700", 1),
	}
	for name, stdout := range cases {
		t.Run(name, func(t *testing.T) {
			dir := shopKeyDir()
			fake := porttest.NewFake().On(keyInspect(dir), ports.Output{Stdout: stdout}).
				On(keyParents(dir), ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\n"})
			changes, err := shopKey.Plan(context.Background(), fake)
			if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 2 {
				t.Fatalf("got %+v err=%v", changes, err)
			}
		})
	}
}

func TestRepoKeyRefusesWritableParent(t *testing.T) {
	dir := shopKeyDir()
	fake := porttest.NewFake().On(keyInspect(dir), ports.Output{Stdout: "missing\nmissing\nmissing\nmissing\nmissing\n"}).
		On(keyParents(dir), ports.Output{Stdout: "root:root:755:/\nroot:root:777:/etc\n"})

	_, err := shopKey.Plan(context.Background(), fake)

	if err == nil || !strings.Contains(err.Error(), "parent directory /etc is writable by everyone") {
		t.Fatalf("got %v", err)
	}
}

func TestRepoKeyOfPublicRepoRemovesLeftoverKey(t *testing.T) {
	dir := shopKeyDir()
	public := modules.RepoKey{Repo: "/srv/shop", Owner: "deploy"}
	probe := "if [ -e '" + dir + "' ] || [ -L '" + dir + "' ]; then exit 3; fi"

	none, err := public.Plan(context.Background(), porttest.NewFake().On(probe, ports.Output{}))
	if err != nil || len(none) != 0 {
		t.Fatalf("expected no changes, got %+v err=%v", none, err)
	}

	changes, err := public.Plan(context.Background(), porttest.NewFake().On(probe, ports.Output{ExitCode: 3}))
	if err != nil || len(changes) != 1 || !reflect.DeepEqual(changes[0].Commands, []string{"rm -rf -- '" + dir + "'"}) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestRepoKeyInvalidKeyIsRejectedWithoutQuotingIt(t *testing.T) {
	cases := map[string]modules.RepoKey{
		"not a private key":    {Repo: "/srv/shop", Owner: "deploy", Key: []byte("hunter2-secret\n"), KnownHosts: []byte(testKnownHosts)},
		"known_hosts is empty": {Repo: "/srv/shop", Owner: "deploy", Key: []byte(testKey), KnownHosts: []byte("\n")},
		"invalid user name":    {Repo: "/srv/shop", Owner: "-rf", Key: []byte(testKey), KnownHosts: []byte(testKnownHosts)},
	}
	for want, k := range cases {
		fake := porttest.NewFake()
		_, err := k.Plan(context.Background(), fake)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("got %v, want %q", err, want)
		}
		if len(fake.Ran) != 0 {
			t.Fatalf("ran %q before validating", fake.Ran)
		}
	}
}

func TestGitHubKnownHostsHasThePublishedKeys(t *testing.T) {
	for _, alg := range []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl", "ecdsa-sha2-nistp256 ", "ssh-rsa "} {
		if !strings.Contains(modules.GitHubKnownHosts, "github.com "+alg) {
			t.Fatalf("missing %q", alg)
		}
	}
}
