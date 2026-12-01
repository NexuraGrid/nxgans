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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Config describes how to reach one host.
type Config struct {
	Address        string
	Port           int
	User           string
	KeyFile        string        // private key (unencrypted) used for authentication; optional when Password is set or the agent holds a key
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
	// AgentSocket, when set (SSH_AUTH_SOCK), is an ssh-agent whose keys are
	// offered after the key file and before the password, also to the jump
	// host. An agent that cannot be reached or holds no keys is ignored.
	AgentSocket string
	// OS is "windows" for a Windows host: commands are PowerShell scripts,
	// run with powershell -EncodedCommand. Anything else runs POSIX sh.
	OS string
}

// Transport is an SSH connection to one host. Each Run opens a new session.
type Transport struct {
	client  *ssh.Client
	jump    *ssh.Client // bastion, closed with the transport
	windows bool        // commands are PowerShell scripts
	// psShell is set when OpenSSH's default shell on the Windows host is
	// PowerShell rather than cmd (see detectPowerShellShell).
	psShell bool
	// lost is closed once the host stopped answering keepalives and the
	// connection was closed; stop ends the keepalive loop on Close.
	lost      chan struct{}
	lostAfter time.Duration // how long the host went without answering
	stop      chan struct{}
	closeOnce sync.Once
}

var _ ports.Transport = (*Transport)(nil)

// Dial connects and authenticates. Unknown or changed host keys are rejected,
// also when the connection goes through a proxy command or a jump host.
func Dial(ctx context.Context, cfg Config) (_ *Transport, err error) {
	if cfg.ProxyCommand != "" && cfg.Jump != "" {
		return nil, errors.New("set either proxy_command or jump, not both")
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	// Agent keys sign through the agent connection, which stays open until
	// every handshake of this Dial (jump host included) is done.
	agentKeys, closeAgent := agentSigners(cfg.AgentSocket, timeout)
	defer closeAgent()
	auth, err := authMethods(cfg.KeyFile, cfg.Password, agentKeys)
	if err != nil {
		return nil, err
	}
	if _, keyErr := loadKey(cfg.KeyFile); keyErr != nil && len(agentKeys) > 0 && cfg.Password == "" {
		// Only the agent keys were offered: when none works, say why the key
		// file was not, as the error did before agent support.
		defer func() {
			if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
				err = fmt.Errorf("%w; %v (no key of ssh-agent was accepted)", err, keyErr)
			}
		}()
	}
	hostKeys, err := knownhosts.New(cfg.KnownHostsFile)
	if err != nil {
		return nil, fmt.Errorf("load known_hosts %s: %w", cfg.KnownHostsFile, err)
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
		client, err := handshake(ctx, conn, addr, cfg.User, auth(), hosts, timeout)
		if err != nil {
			return nil, fmt.Errorf("ssh handshake %s via proxy_command: %w%s", addr, err, conn.stderrNote())
		}
		return newTransport(ctx, client, nil, cfg.OS)

	case cfg.Jump != "":
		jumpUser, jumpAddr, err := parseJump(cfg.Jump, cfg.User)
		if err != nil {
			return nil, err
		}
		conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", jumpAddr)
		if err != nil {
			return nil, fmt.Errorf("dial jump host %s: %w", jumpAddr, err)
		}
		bastion, err := handshake(ctx, conn, jumpAddr, jumpUser, auth(), hosts, timeout)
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
		client, err := handshake(ctx, tunnel, addr, cfg.User, auth(), hosts, timeout)
		if err != nil {
			bastion.Close()
			return nil, fmt.Errorf("ssh handshake %s through jump host %s: %w", addr, jumpAddr, err)
		}
		return newTransport(ctx, client, bastion, cfg.OS)
	}

	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	client, err := handshake(ctx, conn, addr, cfg.User, auth(), hosts, timeout)
	if err != nil {
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}
	return newTransport(ctx, client, nil, cfg.OS)
}

// ErrPasswordRejected stops the login after the server rejected the password
// once: offering it again through the other method would count as a second
// failure for MaxAuthTries and fail2ban.
var ErrPasswordRejected = errors.New("the SSH password was rejected (it is sent only once per host, so a wrong one counts as a single failure)")

// authMethods returns a function giving the auth methods for one handshake:
// the key file first, then the agent keys (except the one equal to the key
// file, so it does not use up a second attempt), then the password (when set)
// through "password" and "keyboard-interactive" auth; many servers only enable
// the latter. The password is sent at most once per handshake: when the server
// rejects it and offers the other method, the login stops instead. Without a
// password or agent keys the key file is required and its errors are returned
// as they always were; otherwise an unreadable or unusable key file is skipped
// (see UnusableKey).
func authMethods(keyFile, password string, agentKeys []ssh.Signer) (func() []ssh.AuthMethod, error) {
	signer, err := loadKey(keyFile)
	signers := offeredKeys(signer, agentKeys)
	if err != nil && password == "" && len(signers) == 0 {
		return nil, err
	}
	var keys []ssh.AuthMethod
	if len(signers) > 0 {
		keys = append(keys, ssh.PublicKeys(signers...))
	}
	if password == "" {
		return func() []ssh.AuthMethod { return keys }, nil
	}
	return func() []ssh.AuthMethod {
		sent := false
		send := func() (string, error) {
			if sent {
				return "", ErrPasswordRejected
			}
			sent = true
			return password, nil
		}
		return append(slices.Clone(keys), ssh.PasswordCallback(send), ssh.KeyboardInteractive(answerWith(send)))
	}, nil
}

// offeredKeys is the key file (when loaded) then the agent keys, without the
// agent key equal to the key file.
func offeredKeys(file ssh.Signer, agentKeys []ssh.Signer) []ssh.Signer {
	var out []ssh.Signer
	if file != nil {
		out = append(out, file)
	}
	for _, k := range agentKeys {
		if file != nil && bytes.Equal(k.PublicKey().Marshal(), file.PublicKey().Marshal()) {
			continue
		}
		out = append(out, k)
	}
	return out
}

// agentSigners returns the keys of the ssh-agent at socket and a function
// closing its connection. No socket, an agent that cannot be reached and an
// empty agent give no keys.
func agentSigners(socket string, timeout time.Duration) ([]ssh.Signer, func()) {
	noop := func() {}
	if socket == "" {
		return nil, noop
	}
	conn, err := net.DialTimeout("unix", socket, timeout)
	if err != nil {
		return nil, noop
	}
	conn.SetDeadline(time.Now().Add(timeout))
	signers, err := agent.NewClient(conn).Signers()
	if err != nil || len(signers) == 0 {
		conn.Close()
		return nil, noop
	}
	conn.SetDeadline(time.Time{})
	return signers, func() { conn.Close() }
}

// loadKey reads and parses the private key at path.
func loadKey(path string) (ssh.Signer, error) {
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ssh key: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("parse ssh key %s: %w", path, err)
	}
	return signer, nil
}

// UnusableKey reports why the private key at path cannot be used: unreadable,
// passphrase-protected or not a private key. A missing file is not reported,
// since a host may log in with its password before it has a key.
func UnusableKey(path string) error {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err // the caller already shows the path
	}
	if err != nil {
		return err
	}
	_, err = ssh.ParsePrivateKey(key)
	return err
}

// answerWith answers every hidden keyboard-interactive prompt with the
// password from send. Prompts that echo (not a secret, such as a user name)
// get an empty answer so the password is never sent where it would be shown.
// A round without hidden prompts (a banner) sends nothing.
func answerWith(send func() (string, error)) ssh.KeyboardInteractiveChallenge {
	return func(_, _ string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range questions {
			if i < len(echos) && !echos[i] {
				pw, err := send()
				if err != nil {
					return nil, err
				}
				answers[i] = pw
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

// newTransport wraps an authenticated client. For a Windows host it first
// finds out which default shell OpenSSH uses there.
func newTransport(ctx context.Context, client, jump *ssh.Client, hostOS string) (*Transport, error) {
	t := &Transport{client: client, jump: jump, windows: hostOS == "windows",
		lost: make(chan struct{}), lostAfter: time.Duration(keepaliveCount) * keepaliveInterval, stop: make(chan struct{})}
	go t.keepalive(keepaliveInterval, keepaliveCount)
	if t.windows {
		ps, err := t.detectPowerShellShell(ctx)
		if err != nil {
			t.Close()
			return nil, fmt.Errorf("detect the default shell of the Windows host: %w", err)
		}
		t.psShell = ps
	}
	return t, nil
}

// detectPowerShellShell asks the default shell to echo %OS%: cmd expands it
// to Windows_NT, PowerShell prints it unchanged. It runs once per connection.
func (t *Transport) detectPowerShellShell(ctx context.Context) (bool, error) {
	out, err := t.run(ctx, "echo %OS%", nil)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out.Stdout) != "Windows_NT", nil
}

func (t *Transport) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return t.RunInput(ctx, cmd, nil)
}

func (t *Transport) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	line := portable(cmd)
	if t.windows {
		line = powershell(cmd)
		if t.psShell {
			// PowerShell's -c, which sshd uses to start the line, turns any
			// non-zero exit code of a native program into 1.
			line += "; exit $LASTEXITCODE"
		}
		if len(line) > maxCmdLine {
			return ports.Output{}, fmt.Errorf("run command: the PowerShell script is too long for cmd.exe (%d characters encoded, limit %d); send large content through stdin", len(line), maxCmdLine)
		}
	}
	return t.run(ctx, line, stdin)
}

// run sends line as it is to the host's default shell.
func (t *Transport) run(ctx context.Context, line string, stdin []byte) (ports.Output, error) {
	sess, err := t.client.NewSession()
	if err != nil {
		if t.isLost() {
			return ports.Output{}, t.lostErr()
		}
		return ports.Output{}, fmt.Errorf("open session: %w", err)
	}
	defer sess.Close()

	var stdout, stderr bytes.Buffer
	sess.Stdout, sess.Stderr = &stdout, &stderr
	if stdin != nil {
		sess.Stdin = bytes.NewReader(stdin)
	}

	done := make(chan error, 1)
	go func() { done <- sess.Run(line) }()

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
	case t.isLost():
		return out, t.lostErr()
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitStatus()
	default:
		return out, fmt.Errorf("run command: %w", err)
	}
	return out, nil
}

func (t *Transport) Close() error {
	var err error
	t.closeOnce.Do(func() {
		close(t.stop)
		// The bastion first: closing the client writes through it, which
		// would block forever on a dead network with its buffers full.
		if t.jump != nil {
			t.jump.Close()
		}
		err = t.client.Close()
	})
	return err
}

// keepalive asks the host for a reply every interval, like OpenSSH's
// ServerAliveInterval. A connection cut without a reset (a dead network, a
// stuck proxy) never ends on its own, and every command on it would hang.
// When no reply at all came for count intervals, the connection is closed,
// so what runs on it ends with lostErr. One request is out at a time (the
// library sends global requests one by one), and a late reply still counts:
// a slow link whose host answers is not lost.
func (t *Transport) keepalive(interval time.Duration, count int) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	limit := time.Duration(count) * interval
	last := time.Now()
	replied := make(chan struct{}, 1)
	pending := false
	for {
		select {
		case <-t.stop:
			return
		case <-replied:
			last, pending = time.Now(), false
			continue
		case <-ticker.C:
		}
		if time.Since(last) >= limit {
			close(t.lost)
			t.Close()
			return
		}
		if !pending {
			pending = true
			go func() {
				// Any reply, even a refusal, shows the host is there. An error
				// means the connection is closed: no reply comes, and Close or
				// the limit ends the loop.
				if _, _, err := t.client.SendRequest("keepalive@openssh.com", true, nil); err == nil {
					replied <- struct{}{}
				}
			}()
		}
	}
}

func (t *Transport) isLost() bool {
	select {
	case <-t.lost:
		return true
	default:
		return false
	}
}

func (t *Transport) lostErr() error {
	return fmt.Errorf("run command: connection lost: the host did not answer for %s", t.lostAfter)
}

// portable wraps cmd so it runs under POSIX sh whatever the user's login
// shell is (fish, csh, ...). SSH hands the command line to the login shell;
// base64 has no characters any shell treats specially, so the login shell
// passes the payload untouched and sh decodes and evaluates it. stdin is left
// free for RunInput. LC_ALL=C keeps tool output in English whatever the
// server language is, because modules parse it.
// powershell wraps a PowerShell script for a Windows host. OpenSSH on Windows
// starts commands with cmd.exe by default (or PowerShell when configured), so
// the line holds only the program, its flags and the script encoded as base64
// UTF-16LE: neither shell interprets anything in it. Under a PowerShell default
// shell RunInput appends "; exit $LASTEXITCODE" to keep the exit code. Progress bars are turned
// off (they would end up on stderr) and output is UTF-8.
// maxCmdLine is the longest line cmd.exe accepts (8191 characters).
const maxCmdLine = 8191

func powershell(cmd string) string {
	return "powershell " + strings.Join(pwsh.Args(cmd), " ")
}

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

// Keepalive timing, like OpenSSH's ServerAliveInterval 15 and
// ServerAliveCountMax 3: a connection whose host answers none of 3
// keepalives sent 15 s apart is lost.
var (
	keepaliveInterval = 15 * time.Second
	keepaliveCount    = 3
)
