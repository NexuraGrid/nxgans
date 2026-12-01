package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/runnerbin"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// defaultTimeout is a detached job's time limit when --timeout is not given.
const defaultTimeout = 2 * time.Hour

// siteURL is the installer site runner binaries are downloaded from, when the
// target's platform is not the operator's: NXGANS_BASE_URL, as install.sh.
var siteURL = func() string {
	if u := os.Getenv("NXGANS_BASE_URL"); u != "" {
		return u
	}
	return "https://nxgans.nexuragrid.com"
}

// detachSteps are the steps of launching one host's job; tests replace them.
type detachSteps struct {
	probe    func(ctx context.Context, t ports.Transport, host string, root bool) (launcher.Target, error)
	platform func(ctx context.Context, t ports.Transport) (goos, goarch string, err error)
	pick     func(ctx context.Context, s runnerbin.Source, goos, goarch string) (runnerbin.Binary, error)
	install  func(ctx context.Context, t ports.Transport, dir string, bin runnerbin.Binary) (path, version string, err error)
	launch   func(ctx context.Context, t ports.Transport, tg launcher.Target, runner string, b bundle.Bundle, now time.Time) (launcher.Job, error)
	// The same steps for a Windows host; launch serves both.
	winProbe    func(ctx context.Context, t ports.Transport, host string) (launcher.Target, error)
	winPlatform func(ctx context.Context, t ports.Transport) (goos, goarch string, err error)
	winInstall  func(ctx context.Context, t ports.Transport, dir string, bin runnerbin.Binary) (path, version string, err error)
}

var steps = detachSteps{
	probe:       launcher.Probe,
	platform:    runnerbin.Platform,
	pick:        runnerbin.Pick,
	install:     runnerbin.Install,
	launch:      launcher.Launch,
	winProbe:    launcher.WinProbe,
	winPlatform: runnerbin.WinPlatform,
	winInstall:  runnerbin.WinInstall,
}

type detachOptions struct {
	inventory    string
	timeout      time.Duration
	runnerBinary string
	parallel     int
}

// runDetach is "apply --detach": it launches one job per host, up to
// o.parallel at a time, and prints one line per host as it is launched. It
// exits ExitOK when every host was launched, ExitFailed otherwise.
func runDetach(ctx context.Context, hosts []nxyaml.Host, states [][]ports.Resource, hookLists [][]hooks.Hook, dial app.Dialer, o detachOptions, stdout io.Writer) int {
	src := runnerbin.Source{Version: versionNumber(), Override: o.runnerBinary, Own: os.Executable,
		LocalOS: runtime.GOOS, LocalArch: runtime.GOARCH, BaseURL: siteURL()}
	bins := &binaries{src: src, picked: map[string]pickResult{}}

	var mu sync.Mutex
	code := ExitOK
	slots := make(chan struct{}, max(o.parallel, 1))
	var wg sync.WaitGroup
	for i, h := range hosts {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			id, err := launchHost(ctx, h, states[i], hookLists[i], dial, bins, o)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				code = ExitFailed
				fmt.Fprintf(stdout, "%s: not launched: %s\n", h.Name, strings.TrimPrefix(err.Error(), h.Name+": "))
				return
			}
			fmt.Fprintf(stdout, "%s: job %s launched; follow it with: nxgans jobs status -i %s --host %s %s\n", h.Name, id, shellWord(o.inventory), shellWord(h.Name), id)
		}()
	}
	wg.Wait()
	return code
}

// launchHost connects to h, checks it can run a detached job, puts the
// runner binary there and launches the job of state.
func launchHost(ctx context.Context, h nxyaml.Host, state []ports.Resource, hs []hooks.Hook, dial app.Dialer, bins *binaries, o detachOptions) (string, error) {
	t, err := dial(ctx, h)
	if err != nil {
		return "", fmt.Errorf("connection failed: %w", err)
	}
	defer t.Close()
	probe := func() (launcher.Target, error) {
		// nxgans runs as root there with user root or become: a system unit.
		return steps.probe(ctx, t, h.Name, h.User == "root" || h.Become)
	}
	platform, install, dir, goos := steps.platform, steps.install, "", "linux"
	if h.OS == nxyaml.OSWindows {
		probe = func() (launcher.Target, error) { return steps.winProbe(ctx, t, h.Name) }
		platform, install, dir, goos = steps.winPlatform, steps.winInstall, runnerbin.WinDir, "windows"
	}
	tg, err := probe()
	if err != nil {
		return "", err
	}
	if dir == "" {
		dir = runnerbin.Dir(tg.Root, tg.Home)
	}
	targetOS, goarch, err := platform(ctx, t)
	if err != nil {
		return "", err
	}
	bin, err := bins.pick(ctx, targetOS, goarch)
	if err != nil {
		return "", err
	}
	runner, version, err := install(ctx, t, dir, bin)
	if err != nil {
		return "", err
	}
	// The runner reads only a bundle of its own version.
	b := bundle.Bundle{Version: version, Host: h.Name, OS: goos, Timeout: o.timeout, Resources: state, Hooks: hs}
	job, err := steps.launch(ctx, t, tg, runner, b, now())
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

// binaries picks the runner binary of each platform once for all hosts.
type binaries struct {
	src    runnerbin.Source
	mu     sync.Mutex
	picked map[string]pickResult
}

type pickResult struct {
	bin runnerbin.Binary
	err error
}

func (b *binaries) pick(ctx context.Context, goos, goarch string) (runnerbin.Binary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := goos + "/" + goarch
	r, ok := b.picked[key]
	if !ok {
		r.bin, r.err = steps.pick(ctx, b.src, goos, goarch)
		b.picked[key] = r
	}
	return r.bin, r.err
}

// jobGuard refuses to apply to a host whose detached job runs, so a plain
// apply or run never races it. Tests may replace it.
var jobGuard = func(ctx context.Context, h nxyaml.Host, t ports.Transport) error {
	holder, err := jobsOf(h).running(ctx, t)
	if err != nil {
		return fmt.Errorf("%s: %w", h.Name, err)
	}
	if holder != "" {
		return fmt.Errorf("%s: %w", h.Name, &jobdir.BusyError{Holder: holder})
	}
	return nil
}

// shellWord quotes s for a shell when it holds anything but plain path
// characters, so the printed command can be pasted as it is.
func shellWord(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./-+=:,@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
