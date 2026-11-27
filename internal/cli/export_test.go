package cli

import (
	"context"
	"time"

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
