package cli

import (
	"context"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/runnerbin"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/ports"

	"github.com/NexuraGrid/nxgans/internal/tui"
)

// SetPasswordPrompt replaces the interactive password prompt in tests.
func SetPasswordPrompt(f func(prompt string) (string, error)) func() {
	old := promptPassword
	promptPassword = f
	return func() { promptPassword = old }
}

// SetTUI replaces the terminal UI in tests.
func SetTUI(f func(ctx context.Context, cfg tui.Config) error) func() {
	old := startTUI
	startTUI = f
	return func() { startTUI = old }
}

// SetTerminal replaces the check that stdin is a terminal in tests.
func SetTerminal(f func() bool) func() {
	old := stdinTerminal
	stdinTerminal = f
	return func() { stdinTerminal = old }
}

// SetLocalTransport replaces the transport "nxgans runner" applies through.
func SetLocalTransport(t ports.Transport) func() {
	old := localTransport
	localTransport = func() ports.Transport { return t }
	return func() { localTransport = old }
}

// VersionNumber is the version a bundle must carry for this binary.
func VersionNumber() string { return versionNumber() }

// SetClock replaces the clock of the job times "nxgans runner" writes.
func SetClock(f func() time.Time) func() {
	old := now
	now = f
	return func() { now = old }
}

// DetachSteps replaces the steps of launching a detached job.
type DetachSteps struct {
	Probe    func(ctx context.Context, t ports.Transport, host string, root bool) (launcher.Target, error)
	Platform func(ctx context.Context, t ports.Transport) (string, string, error)
	Pick     func(ctx context.Context, s runnerbin.Source, goos, goarch string) (runnerbin.Binary, error)
	Install  func(ctx context.Context, t ports.Transport, dir string, bin runnerbin.Binary) (string, string, error)
	Launch   func(ctx context.Context, t ports.Transport, tg launcher.Target, runner string, b bundle.Bundle, now time.Time) (launcher.Job, error)

	WinProbe    func(ctx context.Context, t ports.Transport, host string) (launcher.Target, error)
	WinPlatform func(ctx context.Context, t ports.Transport) (string, string, error)
	WinInstall  func(ctx context.Context, t ports.Transport, dir string, bin runnerbin.Binary) (string, string, error)
}

// SetDetachSteps replaces the steps of apply --detach and returns a function
// restoring them.
func SetDetachSteps(d DetachSteps) func() {
	old := steps
	steps = detachSteps{probe: d.Probe, platform: d.Platform, pick: d.Pick, install: d.Install, launch: d.Launch,
		winProbe: d.WinProbe, winPlatform: d.WinPlatform, winInstall: d.WinInstall}
	return func() { steps = old }
}

// JobGuard is the check apply and run make for a running detached job.
var JobGuard = jobGuard

// SetJobGuard replaces that check and returns a function restoring it.
func SetJobGuard(f func(context.Context, nxyaml.Host, ports.Transport) error) func() {
	old := jobGuard
	jobGuard = f
	return func() { jobGuard = old }
}

// SetJobsWait paces "nxgans jobs wait" (poll interval, first retry delay and
// how long a host may stay unreachable) and returns a function restoring it.
func SetJobsWait(poll, retry, giveUp time.Duration) func() {
	old := jobsWait
	jobsWait.poll, jobsWait.retry, jobsWait.maxRetry, jobsWait.giveUp = poll, retry, retry, giveUp
	return func() { jobsWait = old }
}

// SetFireHooks replaces the delivery of hooks and returns a function
// restoring it.
func SetFireHooks(f func(context.Context, []hooks.Hook, hooks.Event) []error) func() {
	old := fireHooks
	fireHooks = f
	return func() { fireHooks = old }
}

// WatchCancelFile makes the runner watch for the cancel file, as it does on
// Windows, polling every poll.
func WatchCancelFile(poll time.Duration) func() {
	old := cancelWatch
	cancelWatch.on, cancelWatch.poll = true, poll
	return func() { cancelWatch = old }
}
