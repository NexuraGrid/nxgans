// Package ssh implements ports.Transport over SSH (agentless mode).
package ssh

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Config describes how to reach one host.
type Config struct {
	Address        string
	Port           int
	User           string
	KeyFile        string        // private key (unencrypted) used for authentication
	KnownHostsFile string        // host keys are always verified against this file
	Timeout        time.Duration // dial timeout; defaults to 10s
}

// Transport is an SSH connection to one host. Each Run opens a new session.
type Transport struct {
	client *ssh.Client
}

var _ ports.Transport = (*Transport)(nil)

// Dial connects and authenticates. Unknown or changed host keys are rejected.
func Dial(ctx context.Context, cfg Config) (*Transport, error) {
	key, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("read ssh key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("parse ssh key %s: %w", cfg.KeyFile, err)
	}
	hostKeys, err := knownhosts.New(cfg.KnownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("load known_hosts %s: %w", cfg.KnownHostsFile, err)
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	port := cfg.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(cfg.Address, strconv.Itoa(port))

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	// ClientConfig.Timeout does not bound NewClientConn, so bound the handshake
	// with a deadline and abort it if the context is cancelled.
	_ = conn.SetDeadline(time.Now().Add(timeout))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: hostKeys,
		Timeout:         timeout,
	})
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return &Transport{client: ssh.NewClient(c, chans, reqs)}, nil
}

func (t *Transport) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return t.RunInput(ctx, cmd, nil)
}

func (t *Transport) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	sess, err := t.client.NewSession()
	if err != nil {
		return ports.Output{}, fmt.Errorf("open session: %w", err)
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout, sess.Stderr = &stdout, &stderr
	if stdin != nil {
		sess.Stdin = bytes.NewReader(stdin)
	}

	done := make(chan error, 1)
	go func() { done <- sess.Run(portable(cmd)) }()

	select {
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		return ports.Output{}, ctx.Err()
	case err = <-done:
	}

	out := ports.Output{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *ssh.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitStatus()
	default:
		return out, fmt.Errorf("run command: %w", err)
	}
	return out, nil
}

func (t *Transport) Close() error { return t.client.Close() }

// portable wraps cmd so it runs under POSIX sh whatever the user's login
// shell is (fish, csh, ...). SSH hands the command line to the login shell;
// base64 has no characters any shell treats specially, so the login shell
// passes the payload untouched and sh decodes and evaluates it. stdin is left
// free for RunInput. LC_ALL=C keeps tool output in English whatever the
// server language is, because modules parse it.
func portable(cmd string) string {
	payload := "LC_ALL=C; export LC_ALL\n" + cmd
	return `sh -c 'eval "$(echo ` + base64.StdEncoding.EncodeToString([]byte(payload)) + ` | base64 -d)"'`
}
