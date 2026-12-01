package cli_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/runnerbin"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// detachHosts records what apply --detach asked of each host; refuse makes
// a host's probe fail.
type detachHosts struct {
	mu      sync.Mutex
	root    map[string]bool
	bundles map[string]bundle.Bundle
	runner  map[string]string
	picks   int
	refuse  map[string]error
}

func fakeDetach(t *testing.T) *detachHosts {
	d := &detachHosts{root: map[string]bool{}, bundles: map[string]bundle.Bundle{}, runner: map[string]string{}, refuse: map[string]error{}}
	t.Cleanup(cli.SetDetachSteps(cli.DetachSteps{
		Probe: func(_ context.Context, _ ports.Transport, host string, root bool) (launcher.Target, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if err := d.refuse[host]; err != nil {
				return launcher.Target{}, err
			}
			d.root[host] = root
			return launcher.Target{Host: host, Root: root, Home: "/home/" + host}, nil
		},
		Platform: func(context.Context, ports.Transport) (string, string, error) { return "linux", "arm64", nil },
		Pick: func(_ context.Context, s runnerbin.Source, goos, goarch string) (runnerbin.Binary, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.picks++
			return runnerbin.Binary{Data: []byte("bin"), Version: s.Version}, nil
		},
		Install: func(_ context.Context, _ ports.Transport, dir string, _ runnerbin.Binary) (string, string, error) {
			return dir + "/v9.9.9/nxgans", "v9.9.9", nil
		},
		Launch: func(_ context.Context, _ ports.Transport, tg launcher.Target, runner string, b bundle.Bundle, _ time.Time) (launcher.Job, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.bundles[tg.Host], d.runner[tg.Host] = b, runner
			return launcher.Job{ID: "20261127T130000Z-" + map[string]string{"web1": "aaaaaa", "web2": "bbbbbb", "win1": "cccccc"}[tg.Host]}, nil
		},
		WinProbe: func(_ context.Context, _ ports.Transport, host string) (launcher.Target, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if err := d.refuse[host]; err != nil {
				return launcher.Target{}, err
			}
			return launcher.Target{Host: host, Windows: true, Root: true}, nil
		},
		WinPlatform: func(context.Context, ports.Transport) (string, string, error) { return "windows", "amd64", nil },
		WinInstall: func(_ context.Context, _ ports.Transport, dir string, _ runnerbin.Binary) (string, string, error) {
			return dir + `\v9.9.9\nxgans.exe`, "v9.9.9", nil
		},
	}))
	return d
}

func TestApplyDetachLaunchesOneJobPerHost(t *testing.T) {
	inv, state := files(t)
	d := fakeDetach(t)
	code, out, dialed := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state)

	want := "web1: job 20261127T130000Z-aaaaaa launched; follow it with: nxgans jobs status -i " + inv + " --host web1 20261127T130000Z-aaaaaa\n" +
		"web2: job 20261127T130000Z-bbbbbb launched; follow it with: nxgans jobs status -i " + inv + " --host web2 20261127T130000Z-bbbbbb\n"
	if code != 0 || out != want || len(dialed) != 2 {
		t.Fatalf("code=%d dialed=%v\n%s", code, dialed, out)
	}
	b := d.bundles["web1"]
	if b.Version != "v9.9.9" || b.Host != "web1" || b.OS != "linux" || b.Timeout != 2*time.Hour || len(b.Resources) != 1 || b.Resources[0].ID() != "file[/var/www/app/.env]" {
		t.Fatalf("bundle %+v", b)
	}
	// The inventory's default user is root: a root job, binary under /var/lib.
	if !d.root["web1"] || d.runner["web1"] != "/var/lib/nxgans/bin/v9.9.9/nxgans" {
		t.Fatalf("root %v runner %s", d.root["web1"], d.runner["web1"])
	}
	if d.picks != 1 {
		t.Fatalf("the binary was picked %d times for one platform", d.picks)
	}
}

func TestApplyDetachRunsRootJobsOnlyForUserRootOrBecome(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n    user: root\n  - name: web2\n    address: 10.0.0.6\n    user: deploy\n    become: true\n  - name: web3\n    address: 10.0.0.7\n    user: deploy\n"), 0o600)
	os.WriteFile(state, []byte("files:\n  - path: /var/www/app/.env\n    owner: root\n"), 0o600)
	d := fakeDetach(t)
	t.Setenv("NXGANS_BECOME_PASS", "pw")
	if code, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state, "--timeout", "45m"); code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if !d.root["web1"] || !d.root["web2"] || d.root["web3"] || d.runner["web3"] != "/home/web3/.local/lib/nxgans/bin/v9.9.9/nxgans" || d.runner["web2"] != "/var/lib/nxgans/bin/v9.9.9/nxgans" || d.bundles["web2"].Timeout != 45*time.Minute {
		t.Fatalf("root %v runner %v bundle %+v", d.root, d.runner, d.bundles["web2"])
	}
}

// A host that cannot be launched is reported; the others still are, and
// the exit code is 1.
func TestApplyDetachReportsHostsThatCannotBeLaunched(t *testing.T) {
	inv, state := files(t)
	d := fakeDetach(t)
	d.refuse["web1"] = fmt.Errorf(`service mode needs linger for deploy on web1: ask an administrator to run "loginctl enable-linger deploy"`)
	code, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state)
	if code != 1 || !strings.Contains(out, "web1: not launched: service mode needs linger for deploy on web1: ask an administrator to run \"loginctl enable-linger deploy\"\n") ||
		!strings.Contains(out, "web2: job 20261127T130000Z-bbbbbb launched") {
		t.Fatalf("code=%d\n%s", code, out)
	}
	// An error naming the host first is not prefixed twice.
	d.refuse["web1"] = errors.New("web1: job 20261127T120000Z-cccccc is running (nxgans jobs status)")
	_, out, _ = run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state, "--host", "web1")
	if out != "web1: not launched: job 20261127T120000Z-cccccc is running (nxgans jobs status)\n" {
		t.Fatalf("%q", out)
	}
}

func TestApplyDetachReportsAHostThatCannotBeReached(t *testing.T) {
	inv, state := files(t)
	fakeDetach(t)
	var out strings.Builder
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		return nil, errors.New("dial tcp 10.0.0.5:22: no route to host")
	}
	code := cli.Run(context.Background(), []string{"apply", "--detach", "-i", inv, "-s", state, "--host", "web1"}, &out, &out, dial)
	if code != 1 || out.String() != "web1: not launched: connection failed: dial tcp 10.0.0.5:22: no route to host\n" {
		t.Fatalf("code=%d %q", code, out.String())
	}
}

func windowsFiles(t *testing.T) (string, string) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: win1\n    address: 10.0.0.9\n    user: admin\n    os: windows\n"), 0o600)
	os.WriteFile(state, []byte("{}\n"), 0o600)
	return inv, state
}

func TestApplyDetachLaunchesAWindowsJob(t *testing.T) {
	inv, state := windowsFiles(t)
	d := fakeDetach(t)
	code, out, dialed := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state, "--timeout", "30m")

	want := "win1: job 20261127T130000Z-cccccc launched; follow it with: nxgans jobs status -i " + inv + " --host win1 20261127T130000Z-cccccc\n"
	if code != 0 || out != want || len(dialed) != 1 {
		t.Fatalf("code=%d dialed=%v %q", code, dialed, out)
	}
	b := d.bundles["win1"]
	if b.OS != "windows" || b.Version != "v9.9.9" || b.Timeout != 30*time.Minute || d.runner["win1"] != `C:\ProgramData\nxgans\bin\v9.9.9\nxgans.exe` {
		t.Fatalf("bundle %+v runner %s", b, d.runner["win1"])
	}
	if _, linux := d.root["win1"]; linux {
		t.Fatal("the Linux probe ran for a Windows host")
	}
}

func TestApplyDetachReportsAWindowsHostThatCannotRunJobs(t *testing.T) {
	inv, state := windowsFiles(t)
	d := fakeDetach(t)
	d.refuse["win1"] = errors.New(`service mode on win1 needs an administrator: WIN1\deploy is not one (or its session is not elevated)`)
	code, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state)
	if code != 1 || out != "win1: not launched: service mode on win1 needs an administrator: WIN1\\deploy is not one (or its session is not elevated)\n" {
		t.Fatalf("code=%d %q", code, out)
	}
}

func TestDetachFlagsAreUsageErrorsOutsideApplyDetach(t *testing.T) {
	inv, state := files(t)
	fakeDetach(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"plan", "--detach"}, "error: --detach is only for apply"},
		{[]string{"run", "x", "--detach"}, "error: --detach is only for apply"},
		{[]string{"apply", "--timeout", "1h"}, "error: --timeout and --runner-binary need --detach"},
		{[]string{"apply", "--runner-binary", "/bin/sh"}, "error: --timeout and --runner-binary need --detach"},
		{[]string{"apply", "--detach", "--timeout", "0s"}, "error: --timeout must be more than zero"},
		{[]string{"apply", "--detach", "--timeout", "-5m"}, "error: --timeout must be more than zero"},
		{[]string{"apply", "--detach", "--runner-binary", "/no/such/nxgans"}, "error: --runner-binary /no/such/nxgans is not a file"},
		{[]string{"apply", "--detach", "-v"}, "error: -v does not apply to --detach: the job prints on the host (its log)"},
	} {
		code, out, dialed := run(t, porttest.NewFake(), append(tc.args, "-i", inv, "-s", state)...)
		if code != 2 || !strings.Contains(out, tc.want) || len(dialed) != 0 {
			t.Fatalf("%v: code=%d dialed=%v\n%s", tc.args, code, dialed, out)
		}
	}
	if code, _, _ := run(t, porttest.NewFake(), "tui", "--detach", "-i", inv, "-s", state); code != 2 {
		t.Fatalf("tui --detach: code=%d", code)
	}
}

// The binary given with --runner-binary reaches the steps.
func TestApplyDetachPassesTheGivenRunnerBinary(t *testing.T) {
	inv, state := files(t)
	fakeDetach(t)
	given := filepath.Join(t.TempDir(), "nxgans")
	os.WriteFile(given, []byte("given"), 0o755)
	var override string
	restore := cli.SetDetachSteps(cli.DetachSteps{
		Probe: func(_ context.Context, _ ports.Transport, host string, root bool) (launcher.Target, error) {
			return launcher.Target{Host: host}, nil
		},
		Platform: func(context.Context, ports.Transport) (string, string, error) { return "linux", "amd64", nil },
		Pick: func(_ context.Context, s runnerbin.Source, _, _ string) (runnerbin.Binary, error) {
			override = s.Override
			return runnerbin.Binary{}, nil
		},
		Install: func(context.Context, ports.Transport, string, runnerbin.Binary) (string, string, error) {
			return "/x", "v1", nil
		},
		Launch: func(context.Context, ports.Transport, launcher.Target, string, bundle.Bundle, time.Time) (launcher.Job, error) {
			return launcher.Job{ID: "20261127T130000Z-aaaaaa"}, nil
		},
	})
	defer restore()
	if code, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "--runner-binary", given, "-i", inv, "-s", state, "--host", "web1"); code != 0 || override != given {
		t.Fatalf("code=%d override=%q\n%s", code, override, out)
	}
}

// With no binary for the host's platform, the line is the spec's refusal.
func TestApplyDetachRefusesAHostWithoutABinaryForItsPlatform(t *testing.T) {
	inv, state := files(t)
	t.Setenv("NXGANS_BASE_URL", "http://127.0.0.1:1")
	t.Cleanup(cli.SetDetachSteps(cli.DetachSteps{
		Probe: func(_ context.Context, _ ports.Transport, host string, root bool) (launcher.Target, error) {
			return launcher.Target{Host: host, Root: root}, nil
		},
		Platform: func(context.Context, ports.Transport) (string, string, error) { return "linux", "riscv64", nil },
		Pick:     runnerbin.Pick,
	}))
	code, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state, "--host", "web1")
	if code != 1 || out != "web1: not launched: no nxgans "+cli.VersionNumber()+" binary for linux/riscv64: pass --runner-binary\n" {
		t.Fatalf("code=%d %q", code, out)
	}
}

// The follow-up command can be pasted: an inventory path with spaces is
// quoted.
func TestApplyDetachQuotesTheInventoryInTheFollowUpCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my servers")
	os.MkdirAll(dir, 0o700)
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
	os.WriteFile(state, []byte("{}\n"), 0o600)
	fakeDetach(t)
	_, out, _ := run(t, porttest.NewFake(), "apply", "--detach", "-i", inv, "-s", state)
	if !strings.Contains(out, "nxgans jobs status -i '"+inv+"' --host web1 ") {
		t.Fatalf("%q", out)
	}
}
