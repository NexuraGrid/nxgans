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
	statEnv     = "stat -c '%f:%U:%G:%a' -- '/var/www/app/.env'"
	statParents = "stat -c '%U:%G:%a:%n' -- '/' '/var' '/var/www' '/var/www/app'"
	safeParents = "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n"
)

// envHost returns a fake host whose .env stat answers with stat and whose
// parent directories are root-owned and not writable by anyone else.
func envHost(stat ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, stat).On(statParents, ports.Output{Stdout: safeParents})
}

func TestFileWithWrongOwnerAndModeIsFixed(t *testing.T) {
	fake := envHost(ports.Output{Stdout: "81a4:juan:juan:664\n"})
	f := modules.File{Path: "/var/www/app/.env", Owner: "root", Group: "www-data", Mode: "0640"}

	changes, err := f.Plan(context.Background(), fake)

	want := []string{"chown -h 'root':'www-data' -- '/var/www/app/.env'", "chmod 0640 -- '/var/www/app/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v, want %v", commands(changes), err, want)
	}
}

func TestFileInDesiredStateHasNoChanges(t *testing.T) {
	fake := envHost(ports.Output{Stdout: "81a4:root:www-data:640\n"})
	f := modules.File{Path: "/var/www/app/.env", Owner: "root", Group: "www-data", Mode: "640"}
	changes, err := f.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestFileOnlyChangesGroupWhenOwnerIsUnset(t *testing.T) {
	fake := envHost(ports.Output{Stdout: "81a4:juan:juan:640\n"})
	f := modules.File{Path: "/var/www/app/.env", Group: "www-data"}
	changes, _ := f.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"chgrp -h 'www-data' -- '/var/www/app/.env'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestFileMissingIsAnError(t *testing.T) {
	fake := porttest.NewFake().On(statEnv, ports.Output{ExitCode: 1, Stderr: "No such file or directory"})
	if _, err := (modules.File{Path: "/var/www/app/.env", Mode: "0640"}).Plan(context.Background(), fake); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestFileRefusesSymlink(t *testing.T) {
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "a1ff:root:root:777\n"})
	if _, err := (modules.File{Path: "/var/www/app/.env", Mode: "0640"}).Plan(context.Background(), fake); err == nil {
		t.Fatal("expected error for symlink")
	}
}

func TestFileRejectsRelativePathAndBadMode(t *testing.T) {
	for _, f := range []modules.File{{Path: "app/.env", Mode: "0640"}, {Path: "/x", Mode: "999"}} {
		if _, err := f.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Fatalf("expected validation error for %+v", f)
		}
	}
}

func TestFileRefusesWhenAParentDirectoryIsWritableByAnotherUser(t *testing.T) {
	cases := map[string]string{
		"owned by juan":  "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\njuan:juan:755:/var/www/app\n",
		"group-writable": "root:root:755:/\nroot:root:755:/var\nroot:deploy:775:/var/www\nroot:root:755:/var/www/app\n",
		"world-writable": "root:root:755:/\nroot:root:777:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n",
	}
	for name, parents := range cases {
		fake := porttest.NewFake().
			On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).
			On(statParents, ports.Output{Stdout: parents})
		f := modules.File{Path: "/var/www/app/.env", Owner: "root", Mode: "0640"}
		if _, err := f.Plan(context.Background(), fake); err == nil {
			t.Fatalf("%s: expected refusal, a symlink swap could redirect chown/chmod", name)
		}
	}
}

func TestFileAllowsRootGroupWritableParent(t *testing.T) {
	fake := porttest.NewFake().
		On(statEnv, ports.Output{Stdout: "81a4:root:www-data:640\n"}).
		On(statParents, ports.Output{Stdout: "root:root:775:/\nroot:root:755:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n"})
	if _, err := (modules.File{Path: "/var/www/app/.env", Mode: "0640"}).Plan(context.Background(), fake); err != nil {
		t.Fatalf("root group-writable parent is safe: %v", err)
	}
}

func TestFileRejectsNonCanonicalPath(t *testing.T) {
	for _, p := range []string{"/srv/juan/../site/.env", "/var/www//app/.env", "/var/www/app/./.env", "/var/www/app/"} {
		_, err := (modules.File{Path: p, Mode: "0640"}).Plan(context.Background(), porttest.NewFake())
		if err == nil || !strings.Contains(err.Error(), "must be canonical") {
			t.Fatalf("expected %q to be rejected as non-canonical, got %v", p, err)
		}
	}
}

const (
	statData    = `p='/srv/app/data'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`
	dataParents = `for d in '/' '/srv' '/srv/app'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
)

// dataHost returns a fake host where /srv exists (root-owned) and /srv/app
// does not; stat answers for /srv/app/data.
func dataHost(stat ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(statData, stat).On(dataParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/srv\n"})
}

func TestDirectoryMissingIsCreatedWithOwnerAndMode(t *testing.T) {
	fake := dataHost(ports.Output{ExitCode: 4})
	f := modules.File{Path: "/srv/app/data", State: "directory", Owner: "www-data", Group: "www-data", Mode: "750"}

	changes, err := f.Plan(context.Background(), fake)

	want := []string{"mkdir -p -m 0750 -- '/srv/app/data'", "chown -h 'www-data':'www-data' -- '/srv/app/data'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v, want %v", commands(changes), err, want)
	}
	if len(changes) != 1 || changes[0].Summary != "create directory" {
		t.Fatalf("one change expected, got %+v", changes)
	}
}

func TestDirectoryMissingWithoutFieldsIsCreated(t *testing.T) {
	changes, err := modules.File{Path: "/srv/app/data", State: "directory"}.Plan(context.Background(), dataHost(ports.Output{ExitCode: 4}))
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"mkdir -p -- '/srv/app/data'"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestDirectoryMissingOnlyGroupIsChgrp(t *testing.T) {
	changes, _ := modules.File{Path: "/srv/app/data", State: "directory", Group: "web"}.Plan(context.Background(), dataHost(ports.Output{ExitCode: 4}))
	if !reflect.DeepEqual(commands(changes), []string{"mkdir -p -- '/srv/app/data'", "chgrp -h 'web' -- '/srv/app/data'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestDirectoryExistingInDesiredStateHasNoChanges(t *testing.T) {
	fake := dataHost(ports.Output{Stdout: "41e8:www-data:www-data:750\n"})
	changes, err := modules.File{Path: "/srv/app/data", State: "directory", Owner: "www-data", Mode: "0750"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestDirectoryExistingWithWrongModeIsFixed(t *testing.T) {
	fake := dataHost(ports.Output{Stdout: "41ed:root:root:755\n"})
	changes, _ := modules.File{Path: "/srv/app/data", State: "directory", Mode: "0700"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"chmod 0700 -- '/srv/app/data'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestDirectoryStateRefusesARegularFileOrSymlink(t *testing.T) {
	for _, raw := range []string{"81a4", "a1ff"} {
		fake := dataHost(ports.Output{Stdout: raw + ":root:root:644\n"})
		_, err := modules.File{Path: "/srv/app/data", State: "directory"}.Plan(context.Background(), fake)
		if err == nil || !strings.Contains(err.Error(), "not a directory") {
			t.Errorf("%s: got %v", raw, err)
		}
	}
}

func TestDirectoryRefusesUnsafeExistingParent(t *testing.T) {
	fake := porttest.NewFake().On(statData, ports.Output{ExitCode: 4}).
		On(dataParents, ports.Output{Stdout: "root:root:755:/\nroot:root:777:/srv\n"})
	_, err := modules.File{Path: "/srv/app/data", State: "directory"}.Plan(context.Background(), fake)
	if err == nil || !strings.Contains(err.Error(), "parent directory /srv is writable by everyone") {
		t.Fatalf("got %v", err)
	}
}

func TestDirectoryBelowAUsersFolderIsCreatedAsThatUser(t *testing.T) {
	fake := porttest.NewFake().On(statData, ports.Output{ExitCode: 4}).
		On(dataParents, ports.Output{Stdout: "root:root:755:/\njuan:juan:755:/srv\n"})
	changes, err := modules.File{Path: "/srv/app/data", State: "directory"}.Plan(context.Background(), fake)
	if want := []string{"runuser -u 'juan' -- mkdir -p -- '/srv/app/data'"}; err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestFileRejectsUnknownState(t *testing.T) {
	for _, state := range []string{"absent", "present", "dir"} {
		if _, err := (modules.File{Path: "/srv/app/data", State: state, Mode: "0750"}).Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Errorf("state %q: expected an error", state)
		}
	}
}
