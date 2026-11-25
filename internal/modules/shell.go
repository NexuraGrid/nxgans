// Package modules implements the resources nxgans can manage. Every module
// inspects and changes the host only through ports.Transport.
package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

const (
	StatePresent = "present"
	StateAbsent  = "absent"
	// StateStopped keeps a container or compose stack without running it.
	StateStopped = "stopped"
)

// getent exits with 2 when the requested key does not exist.
const getentNotFound = 2

var posixName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// q quotes s for safe use as a single POSIX shell word.
func q(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func validName(kind, name string) error {
	if !posixName.MatchString(name) {
		return fmt.Errorf("invalid %s name %q", kind, name)
	}
	return nil
}

func validState(state string) (string, error) {
	switch state {
	case "", StatePresent:
		return StatePresent, nil
	case StateAbsent:
		return StateAbsent, nil
	}
	return "", fmt.Errorf("invalid state %q (want present or absent)", state)
}

// validRunState is validState for containers and compose stacks, which can
// also be stopped.
func validRunState(state string) (string, error) {
	if state == StateStopped {
		return StateStopped, nil
	}
	if s, err := validState(state); err == nil {
		return s, nil
	}
	return "", fmt.Errorf("invalid state %q (want present, stopped or absent)", state)
}

// run executes cmd and fails on transport errors or unexpected exit codes.
func run(ctx context.Context, t ports.Transport, cmd string, okCodes ...int) (ports.Output, error) {
	out, err := t.Run(ctx, cmd)
	if err != nil {
		return out, err
	}
	if out.ExitCode == 0 {
		return out, nil
	}
	for _, c := range okCodes {
		if out.ExitCode == c {
			return out, nil
		}
	}
	return out, fmt.Errorf("%s: exited %d: %s", cmd, out.ExitCode, strings.TrimSpace(out.Stderr))
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, i := range items {
		s[i] = true
	}
	return s
}
