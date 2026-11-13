// Package become wraps a transport so every command runs as root via sudo.
package become

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// ErrAuth means sudo refused to run: a password is needed but none was
// given, or the given password was rejected.
var ErrAuth = errors.New("sudo authentication failed")

// authFailed is the exit code the wrapper uses for sudo authentication
// problems, together with a marker on stderr, so they are never mistaken for
// the managed command's own exit code.
const (
	authFailed   = 125
	markerNoPass = "nxgans-become: password required"
	markerBadPw  = "nxgans-become: password rejected"
)

// Sudo decorates a Transport so commands run as root.
//
// Without Password it uses "sudo -n" (never prompts). With Password, the
// remote shell reads the password from the first line of stdin with the
// read builtin, pipes it with the printf builtin to "sudo -S -v" (so it never
// appears on a command line), and then runs the command with "sudo -n",
// which reuses the validated credentials. The command itself only receives
// the rest of stdin, so the password can never end up in an uploaded file,
// even when a NOPASSWD rule makes sudo skip the prompt.
type Sudo struct {
	Inner    ports.Transport
	Password string
}

func (s Sudo) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return s.RunInput(ctx, cmd, nil)
}

func (s Sudo) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	if strings.ContainsAny(s.Password, "\n\r") {
		return ports.Output{}, fmt.Errorf("%w: the password cannot contain a line break", ErrAuth)
	}
	var out ports.Output
	var err error
	if s.Password == "" {
		out, err = s.Inner.RunInput(ctx, s.wrapNoPassword(cmd), stdin)
	} else {
		input := append([]byte(s.Password+"\n"), stdin...)
		out, err = s.Inner.RunInput(ctx, s.wrapPassword(cmd), input)
	}
	if err != nil || out.ExitCode != authFailed {
		return out, err
	}
	switch {
	case strings.Contains(out.Stderr, markerNoPass):
		return out, fmt.Errorf("%w: sudo needs a password on this host (run with --ask-become-pass)", ErrAuth)
	case strings.Contains(out.Stderr, markerBadPw):
		return out, fmt.Errorf("%w: the sudo password was rejected", ErrAuth)
	}
	return out, nil // the command itself exited 125
}

func (s Sudo) Close() error { return s.Inner.Close() }

// Verify checks the sudo credentials once. Call it right after connecting so
// a wrong password costs a single failed attempt per host instead of one per
// resource (pam_faillock commonly locks an account after three).
func (s Sudo) Verify(ctx context.Context) error {
	_, err := s.Run(ctx, "true")
	return err
}

func (s Sudo) wrapNoPassword(cmd string) string {
	return "sudo -n true 2>/dev/null || { echo '" + markerNoPass + "' >&2; exit 125; }; " +
		"sudo -n sh -c " + quote(cLocale+cmd)
}

func (s Sudo) wrapPassword(cmd string) string {
	// No exec on the last sudo: credentials validated by "sudo -v" are tied
	// to the parent process when there is no terminal, so both sudo calls
	// must be children of the same shell.
	return "IFS= read -r nxgans_pw || exit 125; " +
		"printf '%s\\n' \"$nxgans_pw\" | sudo -S -p '' -v 2>/dev/null || { unset nxgans_pw; echo '" + markerBadPw + "' >&2; exit 125; }; " +
		"unset nxgans_pw; " +
		"sudo -n sh -c " + quote(cLocale+cmd)
}

// cLocale is set again inside sudo because env_reset may drop or replace the
// caller's LC_ALL, and modules parse command output that locales translate.
const cLocale = "LC_ALL=C; export LC_ALL\n"

func quote(cmd string) string {
	return "'" + strings.ReplaceAll(cmd, "'", `'\''`) + "'"
}
