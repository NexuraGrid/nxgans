// Command nxgans manages users, groups, file permissions and sudo rules on
// servers from a declarative YAML state.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr, dialSSH))
}

func dialSSH(ctx context.Context, h nxyaml.Host) (ports.Transport, error) {
	t, err := nxssh.Dial(ctx, nxssh.Config{Address: h.Address, Port: h.Port, User: h.User, KeyFile: h.KeyFile, KnownHostsFile: h.KnownHostsFile,
		ProxyCommand: h.ProxyCommand, Jump: h.Jump, Password: h.SSHPassword, AgentSocket: os.Getenv("SSH_AUTH_SOCK"), OS: h.OS})
	if err != nil {
		return nil, err
	}
	if h.Become {
		s := become.Sudo{Inner: t, Password: h.BecomePassword}
		if err := s.Verify(ctx); err != nil {
			t.Close()
			return nil, err
		}
		return s, nil
	}
	return t, nil
}
