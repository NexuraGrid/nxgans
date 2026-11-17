package cli

import (
	"context"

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
