// Package become wraps a transport so every command runs as root via sudo.
package become

import (
	"context"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Sudo decorates a Transport so commands run through "sudo -n sh -c".
// -n makes sudo fail instead of prompting, so a missing NOPASSWD rule surfaces
// as an error rather than a hung session.
type Sudo struct {
	Inner ports.Transport
}

func (s Sudo) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return s.Inner.Run(ctx, wrap(cmd))
}

func (s Sudo) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	return s.Inner.RunInput(ctx, wrap(cmd), stdin)
}

func wrap(cmd string) string {
	return "sudo -n sh -c '" + strings.ReplaceAll(cmd, "'", `'\''`) + "'"
}

func (s Sudo) Close() error { return s.Inner.Close() }
