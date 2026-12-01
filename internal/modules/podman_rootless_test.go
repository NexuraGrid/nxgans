package modules_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// Rootless Podman: the podman commands run as lucia with its HOME, runtime
// directory and session bus; everything else still runs as root.
const (
	asPodmanLucia = `cd / && runuser -u 'lucia' -- env HOME="$(getent passwd 'lucia' | cut -d: -f6)" XDG_RUNTIME_DIR="/run/user/$(id -u 'lucia')" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$(id -u 'lucia')/bus"`
	checkLucia    = `u=$(id -u 'lucia' 2>/dev/null) || exit 3; echo "$u"; [ -d "/run/user/$u" ] || exit 4`
	luciaPodman   = asPodmanLucia + " podman"
	luciaAutoCLI  = asPodmanLucia + " PODMAN_COMPOSE_WARNING_LOGS=false podman"
	luciaShop     = luciaAutoCLI + " compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml'"
	lsWebLucia    = luciaPodman + " container ls -a --filter 'name=^web$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'"
	grantWebEnv   = "chmod 0711 -- '/etc/nxgans' '/etc/nxgans/containers' && chown -- 'lucia:' '/etc/nxgans/containers/web.env'"
	grantShop     = "chmod 0711 -- '/opt/nxgans' '/opt/nxgans/compose' && chmod 0755 -- '/opt/nxgans/compose/shop' && chown -- 'lucia:' '/opt/nxgans/compose/shop/compose.yaml' '/opt/nxgans/compose/shop/.env'"
	luciaRunning  = luciaPodman + " ps -a --filter 'label=com.docker.compose.project=shop' --filter status=running --format '{{.Label \"com.docker.compose.service\"}}'"
	rootlessUser  = "lucia"
)

func rootlessWeb() modules.Container {
	c := withRuntime(web, "podman")
	c.User = rootlessUser
	return c
}

func rootlessShop() modules.ComposeStack {
	s := shopWith("podman")
	s.User = rootlessUser
	return s
}

// luciaReady answers the rootless checks of a host where lucia is logged in.
func luciaReady() *porttest.FakeTransport {
	return porttest.NewFake().On(checkLucia, ports.Output{Stdout: "1000\n"})
}

func TestContainerRootlessRunsPodmanAsTheUserAndGivesItTheEnvFile(t *testing.T) {
	c := rootlessWeb()
	fake := luciaReady().On(lsWebLucia, ports.Output{})

	changes, err := c.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	run := strings.Replace(runCmd(c), "docker run", luciaPodman+" run", 1)
	if !reflect.DeepEqual(commands(changes), []string{grantWebEnv, run}) {
		t.Fatalf("got %v", commands(changes))
	}
	if u := changes[0].Uploads; len(u) != 1 || u[0].Path != "/etc/nxgans/containers/web.env" || u[0].Mode != 0o600 || u[0].User != "" {
		t.Fatalf("uploads %+v", u)
	}
}

func TestContainerRootlessStartsAndRemovesAsTheUser(t *testing.T) {
	c := rootlessWeb()
	changes, _ := c.Plan(context.Background(), luciaReady().On(lsWebLucia, ports.Output{Stdout: c.SpecHash() + "|exited\n"}))
	if !reflect.DeepEqual(commands(changes), []string{luciaPodman + " start -- 'web'"}) {
		t.Fatalf("got %v", commands(changes))
	}

	c.State = "absent"
	changes, _ = c.Plan(context.Background(), luciaReady().On(lsWebLucia, ports.Output{Stdout: "x|running\n"}))
	if !reflect.DeepEqual(commands(changes), []string{luciaPodman + " rm -f -- 'web'", "rm -f -- '/etc/nxgans/containers/web.env'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestContainerRootlessNeedsTheUsersRuntimeDirectory(t *testing.T) {
	fake := porttest.NewFake().On(checkLucia, ports.Output{Stdout: "1000\n", ExitCode: 4})
	_, err := rootlessWeb().Plan(context.Background(), fake)
	want := "container[web]: rootless Podman of lucia needs /run/user/1000, which exists only while lucia is logged in (run: loginctl enable-linger lucia)"
	if err == nil || err.Error() != want {
		t.Fatalf("err=%v", err)
	}
}

func TestContainerRootlessNeedsAnExistingUser(t *testing.T) {
	fake := porttest.NewFake().On(checkLucia, ports.Output{ExitCode: 3})
	_, err := rootlessWeb().Plan(context.Background(), fake)
	if err == nil || err.Error() != "container[web]: podman_user lucia does not exist on the host" {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeRootlessGivesTheUserItsFilesAndRunsComposeAsIt(t *testing.T) {
	s := rootlessShop()
	fake := podmanReady(luciaAutoCLI, true)
	fake.Responses[checkLucia] = ports.Output{Stdout: "1000\n"}
	fake.On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	want := []string{grantShop, up10(luciaShop + " up -d --remove-orphans"), "umask 077 && printf '%s' '" + s.SpecHash() + "' > '/opt/nxgans/compose/shop/.nxgans-spec' && chmod 0600 -- '/opt/nxgans/compose/shop/.nxgans-spec'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
	for _, u := range changes[0].Uploads {
		if u.Mode != 0o600 || u.User != "" {
			t.Fatalf("upload %+v", u)
		}
	}
}

func TestComposeRootlessListsRunningServicesAsTheUser(t *testing.T) {
	s := rootlessShop()
	fake := podmanReady(luciaAutoCLI, true).On(checkLucia, ports.Output{Stdout: "1000\n"}).
		On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).
		On(luciaShop+" config --services", ports.Output{Stdout: "web\ndb\n"}).
		On(luciaRunning, ports.Output{Stdout: "web\ndb\n"})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeRootlessSocketHintNamesTheUsersSocket(t *testing.T) {
	fake := podmanReady(luciaAutoCLI, false).On(checkLucia, ports.Output{Stdout: "1000\n"}).
		On(luciaAutoCLI+" compose ls -q", ports.Output{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon at unix:///run/user/1000/podman/podman.sock. Is the docker daemon running?\n"}).
		On(readShopSpec, ports.Output{ExitCode: 3})

	_, err := rootlessShop().Plan(context.Background(), fake)

	want := "compose[shop]: docker-compose cannot reach the Podman API of lucia (systemctl --user -M lucia@ enable --now podman.socket): Cannot connect to the Docker daemon at unix:///run/user/1000/podman/podman.sock. Is the docker daemon running?"
	if err == nil || err.Error() != want {
		t.Fatalf("err=%v", err)
	}
}

func TestComposeRootlessSwitchReappliesTheStack(t *testing.T) {
	if rootlessShop().SpecHash() == shopWith("podman").SpecHash() {
		t.Fatal("rootful and rootless stacks have the same spec hash")
	}
}

// A stack without podman_user keeps the hash of earlier versions, so hosts
// that do not use it see no change.
func TestComposeSpecHashWithoutPodmanUserIsUnchanged(t *testing.T) {
	b, _ := json.Marshal(struct {
		Compose []byte
		Env     map[string]string
	}{shop.Compose, shop.Env})
	sum := sha256.Sum256(b)
	if got := shop.SpecHash(); got != hex.EncodeToString(sum[:8]) {
		t.Fatalf("got %s", got)
	}
}

func TestComposeRootlessRepoStackWithHostEnvGrantsItsDirectory(t *testing.T) {
	s := hostEnvStack
	s.Runtime, s.User = "podman", rootlessUser
	fake := podmanReady(luciaAutoCLI, true).On(checkLucia, ports.Output{Stdout: "1000\n"})
	for cmd, out := range hostEnvHost("", shaA, envSumA).Responses {
		fake.On(cmd, out)
	}

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
	record := "umask 077 && c=$(" + repoStackHead + ") && e=$(" + hostEnvSum + ") && printf '%s %s %s' '" + s.SpecHash() +
		"' \"$c\" \"$e\" > '/opt/nxgans/compose/shop/.nxgans-spec' && chmod 0600 -- '/opt/nxgans/compose/shop/.nxgans-spec'"
	want := []string{
		"mkdir -p -m 0700 -- '/opt/nxgans/compose/shop'",
		"chmod 0711 -- '/opt/nxgans' '/opt/nxgans/compose' && chmod 0755 -- '/opt/nxgans/compose/shop'",
		"rm -f -- '/opt/nxgans/compose/shop/.env'",
		up10(asPodmanLucia + " PODMAN_COMPOSE_WARNING_LOGS=false podman compose -p 'shop' -f '/srv/shop/deploy/compose.yaml' up -d --build --remove-orphans"),
		record,
	}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q", commands(changes))
	}
}

// podman_user only applies to podman: on docker and nerdctl it changes no
// command and no spec hash.
func TestPodmanUserIsIgnoredByOtherRuntimes(t *testing.T) {
	for rt, ls := range map[string]string{"docker": lsWeb, "nerdctl": lsWebNerdctl} {
		a, b := shopWith(rt), shopWith(rt)
		b.User = rootlessUser
		if a.SpecHash() != b.SpecHash() {
			t.Fatalf("%s: podman_user changed the spec hash", rt)
		}
		c, d := withRuntime(web, rt), withRuntime(web, rt)
		d.User = rootlessUser
		pc, _ := c.Plan(context.Background(), porttest.NewFake().On(ls, ports.Output{}))
		pd, _ := d.Plan(context.Background(), porttest.NewFake().On(ls, ports.Output{}))
		if len(pc) == 0 || !reflect.DeepEqual(commands(pc), commands(pd)) {
			t.Fatalf("%s: got %v, want %v", rt, commands(pd), commands(pc))
		}
	}
}

func TestComposeRootlessStoppedAndAbsentRunAsTheUser(t *testing.T) {
	s := rootlessShop()
	s.State = "stopped"
	fake := podmanReady(luciaAutoCLI, true).On(checkLucia, ports.Output{Stdout: "1000\n"}).
		On(readShopSpec, ports.Output{Stdout: s.SpecHash()}).On(luciaRunning, ports.Output{Stdout: "web\n"})
	changes, err := s.Plan(context.Background(), fake)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{luciaShop + " stop"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}

	s.State = "absent"
	fake = podmanReady(luciaAutoCLI, true).On(checkLucia, ports.Output{Stdout: "1000\n"}).On(readShopSpec, ports.Output{Stdout: "x"})
	changes, err = s.Plan(context.Background(), fake)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{luciaShop + " down --remove-orphans", "rm -rf -- " + shopDir}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestContainerRootlessWithoutEnvGrantsNothing(t *testing.T) {
	c := rootlessWeb()
	c.Env = nil
	changes, err := c.Plan(context.Background(), luciaReady().On(lsWebLucia, ports.Output{}))
	run := luciaPodman + " run -d --name 'web' --label 'nxgans.spec=" + c.SpecHash() + "' --restart 'unless-stopped' -p '127.0.0.1:8080:80' -v '/srv/web/html:/usr/share/nginx/html:ro' -- 'nginx:1.27'"
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"rm -f -- '/etc/nxgans/containers/web.env'", run}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestComposeRootlessRepoStackWithEnvGrantsItsEnvFile(t *testing.T) {
	s := hostEnvStack
	s.Runtime, s.User, s.Env = "podman", rootlessUser, map[string]string{"A": "b"}
	fake := podmanReady(luciaAutoCLI, true).On(checkLucia, ports.Output{Stdout: "1000\n"}).
		On(lsMain, ports.Output{Stdout: shaA + "\trefs/heads/main\n"}).On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := s.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
	cmds := commands(changes)
	if cmds[0] != "chmod 0711 -- '/opt/nxgans' '/opt/nxgans/compose' && chmod 0755 -- '/opt/nxgans/compose/shop' && chown -- 'lucia:' '/opt/nxgans/compose/shop/.env'" ||
		!strings.HasPrefix(cmds[len(cmds)-1], "umask 077 && ") {
		t.Fatalf("got %q", cmds)
	}
}

// Back to rootful, the stack is re-applied (the hash drops the user) and its
// files are uploaded again: the upload replaces them with new root-owned files,
// so the former podman user keeps nothing it could edit.
func TestComposeBackToRootfulUploadsItsFilesAgain(t *testing.T) {
	s := shopWith("podman")
	fake := podmanReady(autoCLI, true).On(readShopSpec, ports.Output{Stdout: rootlessShop().SpecHash()})
	changes, err := s.Plan(context.Background(), fake)
	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 2 || strings.Contains(strings.Join(commands(changes), "\n"), "chown") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}
