// Package ssh implements ports.Transport over SSH (agentless mode).
package ssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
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
	KeyFile        string        // private key (unencrypted) used for authentication; optional when Password is set
	KnownHostsFile string        // host keys are always verified against this file
	Timeout        time.Duration // dial timeout; defaults to 10s
	// ProxyCommand, when set, is run locally with sh -c and its stdin/stdout
	// carry the SSH connection, like OpenSSH's ProxyCommand. %h, %p and %r
	// expand to the address, port and user; %% is a literal %.
	ProxyCommand string
	// Jump, when set, is a bastion "[user@]host[:port]" (like ssh -J). It is
	// reached with the same key and known_hosts file; its user defaults to User.
	Jump string
	// Password, when set, is offered after the key through "password" and
	// "keyboard-interactive" auth, also to the jump host. It lets a host log
	// in before its key is installed; it is never logged or written anywhere.
	Password string
}

// Transport is an SSH connection to one host. Each Run opens a new session.
type Transport struct {
	client *ssh.Client
	jump   *ssh.Client // bastion, closed with the transport
}

var _ ports.Transport = (*Transport)(nil)

// Dial connects and authenticates. Unknown or changed host keys are rejected,
// also when the connection goes through a proxy command or a jump host.
func Dial(ctx context.Context, cfg Config) (*Transport, error) {
	if cfg.ProxyCommand != "" && cfg.Jump != "" {
		return nil, errors.New("set either proxy_command or jump, not both")
	}
	auth, err := authMethods(cfg.KeyFile, cfg.Password)
	if err != nil {
		return nil, err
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
	// Key types read from known_hosts cannot tell @cert-authority lines from
	// host keys, and plain types would stop the server from sending its host
	// certificate, so keep the library defaults when the file uses a CA.
	hosts := hostCheck{verify: hostKeys, narrow: !hasCertAuthority(cfg.KnownHostsFile)}

	switch {
	case cfg.ProxyCommand != "":
		cmd, err := expandProxyCommand(cfg.ProxyCommand, cfg.Address, port, cfg.User)
		if err != nil {
			return nil, err
		}
		conn, err := startProxy(cmd, addr)
		if err != nil {
			return nil, fmt.Errorf("proxy_command: %w", err)
		}
		client, err := handshake(ctx, conn, addr, cfg.User, auth, hosts, timeout)
		if err != nil {
			return nil, fmt.Errorf("ssh handshake %s via proxy_command: %w%s", addr, err, conn.stderrNote())
		}
		return &Transport{client: client}, nil

	case cfg.Jump != "":
		jumpUser, jumpAddr, err := parseJump(cfg.Jump, cfg.User)
		if err != nil {
			return nil, err
		}
		conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", jumpAddr)
		if err != nil {
			return nil, fmt.Errorf("dial jump host %s: %w", jumpAddr, err)
		}
		bastion, err := handshake(ctx, conn, jumpAddr, jumpUser, auth, hosts, timeout)
		if err != nil {
			return nil, fmt.Errorf("ssh handshake with jump host %s: %w", jumpAddr, err)
		}
		dialCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		tunnel, err := bastion.DialContext(dialCtx, "tcp", addr)
		if err != nil {
			bastion.Close()
			return nil, fmt.Errorf("dial %s through jump host %s: %w", addr, jumpAddr, err)
		}
		client, err := handshake(ctx, tunnel, addr, cfg.User, auth, hosts, timeout)
		if err != nil {
			bastion.Close()
			return nil, fmt.Errorf("ssh handshake %s through jump host %s: %w", addr, jumpAddr, err)
		}
		return &Transport{client: client, jump: bastion}, nil
	}

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	client, err := handshake(ctx, conn, addr, cfg.User, auth, hosts, timeout)
	if err != nil {
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}
	return &Transport{client: client}, nil
}

// authMethods returns the key first, then the password (when set) through
// "password" and "keyboard-interactive" auth; many servers only enable the
// latter. Without a password the key is required and its errors are returned
// as they always were; with one, an unreadable or unusable key is skipped.
func authMethods(keyFile, password string) ([]ssh.AuthMethod, error) {
	var auth []ssh.AuthMethod
	key, err := os.ReadFile(keyFile)
	if err != nil {
		err = fmt.Errorf("read ssh key: %w", err)
	} else {
		var signer ssh.Signer
		if signer, err = ssh.ParsePrivateKey(key); err != nil {
			err = fmt.Errorf("parse ssh key %s: %w", keyFile, err)
		} else {
			auth = append(auth, ssh.PublicKeys(signer))
		}
	}
	if password == "" {
		return auth, err
	}
	return append(auth, ssh.Password(password), ssh.KeyboardInteractive(answerWith(password))), nil
}

// answerWith answers every hidden keyboard-interactive prompt with the
// password. Prompts that echo (not a secret, such as a user name) get an
// empty answer so the password is never sent where it would be shown.
func answerWith(password string) ssh.KeyboardInteractiveChallenge {
	return func(_, _ string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			if i < len(echos) && !echos[i] {
				answers[i] = password
			}
		}
		return answers, nil
	}
}

// handshake runs the SSH handshake on conn, verifying the host key of addr.
// ClientConfig.Timeout does not bound NewClientConn, and SSH channels (jump
// hosts) have no deadlines, so the handshake is bounded by closing conn when
// the timeout expires or the context is cancelled. conn is closed on error.
func handshake(ctx context.Context, conn net.Conn, addr, user string, auth []ssh.AuthMethod, hosts hostCheck, timeout time.Duration) (*ssh.Client, error) {
	timer := time.AfterFunc(timeout, func() { conn.Close() })
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User:              user,
		Auth:              auth,
		HostKeyCallback:   hosts.verify,
		HostKeyAlgorithms: hosts.algorithms(addr, conn.RemoteAddr()),
		Timeout:           timeout,
	})
	expired := !timer.Stop()
	stop()
	if err != nil {
		conn.Close()
		if expired {
			return nil, fmt.Errorf("timed out after %s: %w", timeout, err)
		}
		return nil, err
	}
	if expired { // the timer fired right after a successful handshake
		c.Close()
		return nil, fmt.Errorf("timed out after %s", timeout)
	}
	return ssh.NewClient(c, chans, reqs), nil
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

func (t *Transport) Close() error {
	err := t.client.Close()
	if t.jump != nil {
		t.jump.Close()
	}
	return err
}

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

// probeKey is never trusted; it only makes knownhosts list the keys it knows.
var probeKey = func() ssh.PublicKey {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		panic(err)
	}
	return signer.PublicKey()
}()

// knownAlgorithms returns the host key algorithms of the keys known_hosts
// has for addr, so the server is asked for a key type we can verify instead
// of failing with "key mismatch" when it prefers another type. The host key
// is still verified by hostKeys; nil keeps the library defaults.
func knownAlgorithms(hostKeys ssh.HostKeyCallback, addr string, remote net.Addr) []string {
	var keyErr *knownhosts.KeyError
	if err := hostKeys(addr, remote, probeKey); !errors.As(err, &keyErr) || len(keyErr.Want) == 0 {
		return nil
	}
	var algos []string
	seen := map[string]bool{}
	add := func(a string) {
		if !seen[a] {
			seen[a] = true
			algos = append(algos, a)
		}
	}
	for _, k := range keyErr.Want {
		if k.Key.Type() == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA512)
			add(ssh.KeyAlgoRSASHA256)
		}
		add(k.Key.Type())
	}
	return algos
}

// hostCheck verifies host keys against known_hosts. When narrow is set, the
// server is asked only for key types known_hosts has for the host.
type hostCheck struct {
	verify ssh.HostKeyCallback
	narrow bool
}

func (h hostCheck) algorithms(addr string, remote net.Addr) []string {
	if !h.narrow {
		return nil
	}
	return knownAlgorithms(h.verify, addr, remote)
}

// hasCertAuthority reports whether the known_hosts file has an
// @cert-authority line. Key types read from known_hosts cannot tell CA keys
// from host keys, and narrowing to plain types would stop the server from
// sending its host certificate, so such files keep the library defaults.
func hasCertAuthority(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "@cert-authority") {
			return true
		}
	}
	return false
}
