package cli

import (
	"context"

	"github.com/NexuraGrid/nxgans/internal/app"
)

// SetPasswordPrompt replaces the interactive password prompt in tests.
func SetPasswordPrompt(f func(prompt string) (string, error)) func() {
	old := promptPassword
	promptPassword = f
	return func() { promptPassword = old }
}

// SetTUI replaces the terminal UI in tests.
func SetTUI(f func(ctx context.Context, s *app.Session, dial Dialer) error) func() {
	old := startTUI
	startTUI = func(ctx context.Context, s *app.Session, dial app.Dialer) error { return f(ctx, s, dial) }
	return func() { startTUI = old }
}
