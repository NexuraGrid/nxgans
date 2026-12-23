package modules_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// stubHost runs commands with the local sh, where only the given programs exist.
type stubHost struct {
	dir, sh string
	ran     int
}

func newStubHost(t *testing.T, programs map[string]string) *stubHost {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX sh")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	h := &stubHost{dir: t.TempDir(), sh: sh}
	for name, body := range programs {
		if err := os.WriteFile(filepath.Join(h.dir, name), []byte("#!"+sh+"\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *stubHost) Run(ctx context.Context, cmd string) (ports.Output, error) {
	h.ran++
	c := exec.CommandContext(ctx, h.sh, "-c", cmd)
	c.Env = []string{"PATH=" + h.dir}
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	out := ports.Output{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.ExitCode, err = exit.ExitCode(), nil
	}
	return out, err
}

func (h *stubHost) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return h.Run(ctx, cmd)
}

func (h *stubHost) Close() error { return nil }

// Every query program knows nginx (installed) and broken (the query fails).
var packageHosts = map[string]map[string]string{
	"apt": {"apt-get": "", "apt-cache": "echo found", "dpkg-query": `for n; do :; done
case "$n" in nginx) printf 'install ok installed|1.22.1-9';; gone) printf 'deinstall ok config-files|1.0';; broken) echo locked >&2; exit 2;; *) exit 1;; esac`},
	"dnf": {"dnf": "echo found", "rpm": `for n; do :; done
case "$n" in nginx) printf '1.22.1-9\n1.22.1-9\n';; broken) echo locked >&2; exit 2;; *) echo "package $n is not installed"; exit 1;; esac`},
	"pacman": {"pacman": `for n; do :; done
case "$n" in nginx) echo 'nginx 1.22.1-9';; broken) echo locked >&2; exit 2;; *) exit 1;; esac`},
	"apk": {"apk": `for n; do :; done
case "$n" in nginx) echo nginx;; broken) echo locked >&2; exit 2;; *) exit 1;; esac`},
	"none": {},
}

func planAll(t ports.Transport, resources []ports.Resource) []string {
	var got []string
	for _, r := range resources {
		changes, err := r.Plan(context.Background(), t)
		got = append(got, fmt.Sprintf("%s %+v err=%v", r.ID(), changes, err))
	}
	return got
}

// Reading the packages together must give exactly the plans, versions and
// errors of reading them one by one, on every package manager.
func TestPackagesObservedTogetherPlanTheSame(t *testing.T) {
	peers := []ports.Resource{
		modules.Package{Name: "nginx"},
		modules.Package{Name: "nginx", Version: "1.22.1-10"},
		modules.Package{Name: "nginx", State: "absent"},
		modules.Package{Name: "missing"},
		modules.Package{Name: "missing", State: "absent"},
		modules.Package{Name: "gone"},
		modules.Package{Name: "broken"},
		modules.Package{Name: "Upper"},
		modules.Package{Name: "bad; name"},
	}
	for manager, programs := range packageHosts {
		t.Run(manager, func(t *testing.T) {
			host := newStubHost(t, programs)
			want := planAll(host, peers)
			got := planAll(host, modules.Package{}.Observe(context.Background(), host, peers))
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("together:\n%q\none by one:\n%q", got, want)
			}
		})
	}
}

func TestInstalledPackagesObservedTogetherNeedOneCommand(t *testing.T) {
	host := newStubHost(t, packageHosts["apt"])
	var peers []ports.Resource
	for range 30 {
		peers = append(peers, modules.Package{Name: "nginx"})
	}
	planAll(host, modules.Package{}.Observe(context.Background(), host, peers))
	if host.ran != 1 {
		t.Fatalf("ran %d commands, want 1", host.ran)
	}
}

// The command travels as one argument, which Linux limits to 128 KiB.
func TestManyPackagesAreObservedInSeveralCommands(t *testing.T) {
	fake := porttest.NewFake()
	var peers []ports.Resource
	for i := range 1000 {
		peers = append(peers, modules.Package{Name: fmt.Sprintf("%0128d", i)})
	}
	if got := (modules.Package{}).Observe(context.Background(), fake, peers); len(got) != len(peers) {
		t.Fatalf("got %d resources, want %d", len(got), len(peers))
	}
	if len(fake.Ran) < 2 {
		t.Fatalf("ran %d commands, want several", len(fake.Ran))
	}
	for _, cmd := range fake.Ran {
		if len(cmd) > 48<<10 { // base64 twice (ssh and sudo) makes it 1.8 times longer
			t.Fatalf("a command has %d bytes", len(cmd))
		}
	}
}

// When reading together fails, each package reads its own state as before.
func TestPackagesFallBackWhenObservingFails(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	peers := []ports.Resource{modules.Package{Name: "nginx"}}
	got := modules.Package{}.Observe(context.Background(), fake, peers)
	changes, err := got[0].Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}
