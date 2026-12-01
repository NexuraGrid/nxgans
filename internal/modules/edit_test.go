package modules_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	rootEnvParents = "stat -c '%U:%G:%a:%n' -- '/' '/srv' '/srv/app'"
	rootEnvRead    = `p='/srv/app/.env'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	docsEnvRead    = `p='/home/lucia/Documentos/.env'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	appEnv         = "# app\nAPP_NAME=shop\nDB_PASS='old'\n"
)

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func writeCmd(path, old string) string {
	return "f='" + path + "'; t='" + path + ".nxgans-tmp'; [ \"$(sha256sum < \"$f\" | cut -d' ' -f1)\" = '" + sha(old) +
		"' ] || { echo \"$f changed after plan read it; run apply again\" >&2; exit 1; }; " +
		`rm -f -- "$t" && cp -p -- "$f" "$t" && cat > "$t" && mv -f -- "$t" "$f" || { rm -f -- "$t"; exit 1; }`
}

func rootEnvHost(read ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(rootEnvParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\nroot:root:755:/srv/app\n"}).
		On(rootEnvRead, read)
}

var rootEnv = modules.EnvFile{Path: "/srv/app/.env", Set: map[string]string{"DB_PASS": "n3w", "MAIL_HOST": "smtp"}}

func TestEnvFileSetsOnlyItsKeysAsRoot(t *testing.T) {
	changes, err := rootEnv.Plan(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv}))

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if c.Resource != "env-file[/srv/app/.env]" || c.Summary != "add MAIL_HOST, update DB_PASS" || len(c.Commands) != 0 {
		t.Fatalf("got %+v", c)
	}
	if len(c.Uploads) != 1 || string(c.Uploads[0].Content) != "# app\nAPP_NAME=shop\nDB_PASS=n3w\nMAIL_HOST=smtp\n" ||
		c.Uploads[0].Command != writeCmd("/srv/app/.env", appEnv) {
		t.Fatalf("got upload %+v", c.Uploads)
	}
	if strings.Contains(c.Summary, "n3w") {
		t.Fatal("value leaked into the summary")
	}
}

func TestEnvFileAlreadySetHasNoChanges(t *testing.T) {
	e := modules.EnvFile{Path: "/srv/app/.env", Set: map[string]string{"DB_PASS": "old"}}
	changes, err := e.Plan(context.Background(), rootEnvHost(ports.Output{Stdout: "81a4:root:root\n" + appEnv}))
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestEnvFileInAUsersFolderIsEditedAsThatUser(t *testing.T) {
	fake := porttest.NewFake().On(docsParents, ports.Output{Stdout: luciaParents}).
		On("runuser -u 'lucia' -- sh -c "+shq(docsEnvRead), ports.Output{Stdout: "81a4:lucia:lucia\nA=1\n"})
	e := modules.EnvFile{Path: "/home/lucia/Documentos/.env", Set: map[string]string{"B": "2"}}

	changes, err := e.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 ||
		changes[0].Uploads[0].Command != "runuser -u 'lucia' -- sh -c "+shq(writeCmd("/home/lucia/Documentos/.env", "A=1\n")) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestEnvFileInAUsersFolderOwnedBySomeoneElseIsRefused(t *testing.T) {
	fake := porttest.NewFake().On(docsParents, ports.Output{Stdout: luciaParents}).
		On("runuser -u 'lucia' -- sh -c "+shq(docsEnvRead), ports.Output{Stdout: "81a4:root:root\nA=1\n"})
	e := modules.EnvFile{Path: "/home/lucia/Documentos/.env", Set: map[string]string{"B": "2"}}

	if _, err := e.Plan(context.Background(), fake); err == nil || !strings.Contains(err.Error(), "owned by root, not lucia") {
		t.Fatalf("got err=%v", err)
	}
}

func TestEnvFileRefusesMissingSymlinkAndSpecialFiles(t *testing.T) {
	cases := map[string]ports.Output{
		"does not exist (env_files only edits an existing file; create it with templates)": {ExitCode: 3},
		"is a symbolic link":    {ExitCode: 5},
		"is not a regular file": {ExitCode: 6},
	}
	for msg, out := range cases {
		if _, err := rootEnv.Plan(context.Background(), rootEnvHost(out)); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: got err=%v", msg, err)
		}
	}
}

func TestEnvFileRefusesAGroupItsUserCannotKeep(t *testing.T) {
	fake := porttest.NewFake().On(docsParents, ports.Output{Stdout: luciaParents}).
		On("runuser -u 'lucia' -- sh -c "+shq(docsEnvRead), ports.Output{Stdout: "81a4:lucia:www-data\nA=1\n"}).
		On(luciaGroups, ports.Output{Stdout: "lucia adm sudo\n"})
	e := modules.EnvFile{Path: "/home/lucia/Documentos/.env", Set: map[string]string{"B": "2"}}

	_, err := e.Plan(context.Background(), fake)

	if err == nil || !strings.Contains(err.Error(), "group www-data, and lucia is not in it") {
		t.Fatalf("got err=%v", err)
	}
}

func TestEnvFileKeepsAGroupItsUserBelongsTo(t *testing.T) {
	fake := porttest.NewFake().On(docsParents, ports.Output{Stdout: luciaParents}).
		On("runuser -u 'lucia' -- sh -c "+shq(docsEnvRead), ports.Output{Stdout: "81a4:lucia:adm\nA=1\n"}).
		On(luciaGroups, ports.Output{Stdout: "lucia adm sudo\n"})
	e := modules.EnvFile{Path: "/home/lucia/Documentos/.env", Set: map[string]string{"B": "2"}}

	if changes, err := e.Plan(context.Background(), fake); err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestEnvFileRefusesAnUnsafeParent(t *testing.T) {
	fake := porttest.NewFake().On(rootEnvParents, ports.Output{Stdout: "root:root:755:/\nroot:root:777:/srv\nroot:root:755:/srv/app\n"})
	if _, err := rootEnv.Plan(context.Background(), fake); err == nil {
		t.Fatal("a world-writable parent must be refused")
	}
}

func TestEnvFileInsideARepoRefusesATrackedFile(t *testing.T) {
	e := modules.EnvFile{Path: "/srv/shop/.env", Set: map[string]string{"A": "1"}, Repo: "/srv/shop", RepoOwner: "deploy"}
	fake := porttest.NewFake().On(shopParents, safeParent).
		On("runuser -u 'deploy' -- git -C '/srv/shop' ls-files -- ':(literal).env'", ports.Output{Stdout: ".env\n"})

	if _, err := e.Plan(context.Background(), fake); err == nil || !strings.Contains(err.Error(), ".env is tracked by repo /srv/shop") {
		t.Fatalf("got err=%v", err)
	}
}

func TestEnvFileInsideARepoIsEditedAsItsOwner(t *testing.T) {
	e := modules.EnvFile{Path: "/srv/shop/.env", Set: map[string]string{"A": "1"}, Repo: "/srv/shop", RepoOwner: "deploy"}
	read := `p='/srv/shop/.env'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	fake := porttest.NewFake().On(shopParents, safeParent).
		On("runuser -u 'deploy' -- git -C '/srv/shop' ls-files -- ':(literal).env'", ports.Output{}).
		On("runuser -u 'deploy' -- sh -c "+shq(read), ports.Output{Stdout: "81a4:deploy:deploy\n"})

	changes, err := e.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || string(changes[0].Uploads[0].Content) != "A=1\n" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestBlockAddsAndUpdatesItsBlock(t *testing.T) {
	read := `p='/srv/app/.htaccess'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	host := func(content string) *porttest.FakeTransport {
		return porttest.NewFake().On(rootEnvParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\nroot:root:755:/srv/app\n"}).
			On(read, ports.Output{Stdout: "81a4:root:root\n" + content})
	}
	b := modules.Block{Path: "/srv/app/.htaccess", Name: "cache", Content: "ExpiresActive On\n"}

	added, err := b.Plan(context.Background(), host("RewriteEngine On\n"))
	if err != nil || len(added) != 1 || added[0].Summary != "add block cache" ||
		string(added[0].Uploads[0].Content) != "RewriteEngine On\n# BEGIN nxgans cache\nExpiresActive On\n# END nxgans cache\n" {
		t.Fatalf("got %+v err=%v", added, err)
	}
	updated, _ := b.Plan(context.Background(), host("# BEGIN nxgans cache\nold\n# END nxgans cache\n"))
	if len(updated) != 1 || updated[0].Summary != "update block cache" {
		t.Fatalf("got %+v", updated)
	}
	same, err := b.Plan(context.Background(), host("# BEGIN nxgans cache\nExpiresActive On\n# END nxgans cache\n"))
	if err != nil || len(same) != 0 {
		t.Fatalf("got %+v err=%v", same, err)
	}
}

func TestBlockRejectsBadNamesAndComments(t *testing.T) {
	for _, b := range []modules.Block{
		{Path: "/srv/app/.htaccess", Name: "a b", Content: "x"},
		{Path: "/srv/app/.htaccess", Name: "ok", Comment: "# x", Content: "x"},
	} {
		if _, err := b.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Errorf("%+v: expected an error", b)
		}
	}
}
