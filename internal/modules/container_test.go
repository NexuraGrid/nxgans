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

const lsWeb = "docker container ls -a --filter 'name=^/web$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'"

var web = modules.Container{
	Name:    "web",
	Image:   "nginx:1.27",
	Restart: "unless-stopped",
	Ports:   []string{"127.0.0.1:8080:80"},
	Volumes: []string{"/srv/web/html:/usr/share/nginx/html:ro"},
	Env:     map[string]string{"DB_PASSWORD": "s3cret", "APP_ENV": "prod"},
}

func runCmd(c modules.Container) string {
	return "docker run -d --name 'web' --label 'nxgans.spec=" + c.SpecHash() + "' --restart 'unless-stopped'" +
		" -p '127.0.0.1:8080:80' -v '/srv/web/html:/usr/share/nginx/html:ro'" +
		" --env-file '/etc/nxgans/containers/web.env' -- 'nginx:1.27'"
}

func TestContainerMissingIsCreatedWithEnvFileOverStdin(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{})

	changes, err := web.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if !reflect.DeepEqual(c.Commands, []string{runCmd(web)}) {
		t.Fatalf("got %v", c.Commands)
	}
	if len(c.Uploads) != 1 || c.Uploads[0].Path != "/etc/nxgans/containers/web.env" || c.Uploads[0].Mode != 0o600 ||
		string(c.Uploads[0].Content) != "APP_ENV=prod\nDB_PASSWORD=s3cret\n" {
		t.Fatalf("unexpected upload: %+v", c.Uploads)
	}
	if strings.Contains(c.Summary+strings.Join(c.Commands, " "), "s3cret") {
		t.Fatal("secret leaked into summary or command line")
	}
}

func TestContainerUpToDateAndRunningHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: web.SpecHash() + "|running\n"})
	changes, err := web.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestContainerUpToDateButStoppedIsStarted(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: web.SpecHash() + "|exited\n"})
	changes, _ := web.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"docker start -- 'web'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerWithChangedSpecIsRecreated(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: "oldhash|running\n"})
	changed := web
	changed.Image = "nginx:1.28"

	changes, _ := changed.Plan(context.Background(), fake)

	cmds := commands(changes)
	if len(cmds) != 2 || cmds[0] != "docker rm -f -- 'web'" || !strings.Contains(cmds[1], "-- 'nginx:1.28'") {
		t.Fatalf("got %v", cmds)
	}
}

func TestContainerSpecHashChangesWithEnvValue(t *testing.T) {
	other := web
	other.Env = map[string]string{"DB_PASSWORD": "rotated", "APP_ENV": "prod"}
	if web.SpecHash() == other.SpecHash() {
		t.Fatal("rotating a secret must recreate the container")
	}
}

func TestContainerWithoutEnvRemovesStaleEnvFileAndPassesCommand(t *testing.T) {
	fake := porttest.NewFake().On("docker container ls -a --filter 'name=^/job$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'", ports.Output{})
	c := modules.Container{Name: "job", Image: "busybox:1.36", Command: []string{"sleep", "3600"}}

	changes, _ := c.Plan(context.Background(), fake)

	want := []string{
		"rm -f -- '/etc/nxgans/containers/job.env'",
		"docker run -d --name 'job' --label 'nxgans.spec=" + c.SpecHash() + "' -- 'busybox:1.36' 'sleep' '3600'",
	}
	if !reflect.DeepEqual(commands(changes), want) || len(changes[0].Uploads) != 0 {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerAbsentIsRemovedWithItsEnvFile(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: "x|running\n"})
	c := modules.Container{Name: "web", State: "absent"}
	changes, _ := c.Plan(context.Background(), fake)
	want := []string{"docker rm -f -- 'web'", "rm -f -- '/etc/nxgans/containers/web.env'"}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerAbsentAndMissingHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{})
	changes, _ := modules.Container{Name: "web", State: "absent"}.Plan(context.Background(), fake)
	if len(changes) != 0 {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerRejectsInvalidSpec(t *testing.T) {
	base := modules.Container{Name: "web", Image: "nginx:1.27"}
	cases := map[string]func(c *modules.Container){
		"bad name":      func(c *modules.Container) { c.Name = "-web" },
		"no image":      func(c *modules.Container) { c.Image = "" },
		"image flag":    func(c *modules.Container) { c.Image = "--privileged" },
		"bad restart":   func(c *modules.Container) { c.Restart = "sometimes" },
		"bad port":      func(c *modules.Container) { c.Ports = []string{"80:80 --privileged"} },
		"relative dst":  func(c *modules.Container) { c.Volumes = []string{"/srv:data"} },
		"bad vol mode":  func(c *modules.Container) { c.Volumes = []string{"/srv:/data:exec"} },
		"env key":       func(c *modules.Container) { c.Env = map[string]string{"BAD-KEY": "x"} },
		"env newline":   func(c *modules.Container) { c.Env = map[string]string{"K": "a\nINJECT=1"} },
		"absent+image?": func(c *modules.Container) { c.State = "bogus" },
	}
	for name, mutate := range cases {
		c := base
		mutate(&c)
		if _, err := c.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestContainerEnvFileStaysLiteralForDockerRun(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{})
	c := web
	c.Env = map[string]string{"A": "pa$word #x"}
	changes, _ := c.Plan(context.Background(), fake)
	if string(changes[0].Uploads[0].Content) != "A=pa$word #x\n" {
		t.Fatalf("docker run --env-file reads values literally, got %q", changes[0].Uploads[0].Content)
	}
}

func TestContainerNameIsMatchedExactlyNotAsRegex(t *testing.T) {
	cmd := "docker container ls -a --filter 'name=^/a\\.b$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'"
	fake := porttest.NewFake().On(cmd, ports.Output{})
	if _, err := (modules.Container{Name: "a.b", Image: "busybox:1.36"}).Plan(context.Background(), fake); err != nil {
		t.Fatalf("expected escaped name filter: %v", err)
	}
}

func TestContainerPausedIsUnpaused(t *testing.T) {
	fake := porttest.NewFake().On(lsWeb, ports.Output{Stdout: web.SpecHash() + "|paused\n"})
	changes, _ := web.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"docker unpause -- 'web'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}
