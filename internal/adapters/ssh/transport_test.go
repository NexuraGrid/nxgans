package ssh_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// received records the raw command strings the fake server got.
var received struct {
	sync.Mutex
	cmds []string
}

// fakeServer accepts one public key and runs every "exec" request with the
// local /bin/sh, like a real server whose login shell is sh.
func fakeServer(t *testing.T, clientKey gossh.PublicKey) (addr string, hostKey gossh.PublicKey) {
	t.Helper()
	return fakeServerShell(t, clientKey, shSh)
}

// shSh runs exec requests like a server whose login shell is sh.
var shSh = []string{"/bin/sh", "-c"}

// fakeServerShell is fakeServer with another login shell: every exec request
// runs as shell..., command (like sshd running "<shell> -c <command>").
func fakeServerShell(t *testing.T, clientKey gossh.PublicKey, shell []string) (addr string, hostKey gossh.PublicKey) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := gossh.NewSignerFromKey(hostPriv)
	cfg := &gossh.ServerConfig{PublicKeyCallback: func(_ gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
		if string(k.Marshal()) == string(clientKey.Marshal()) {
			return nil, nil
		}
		return nil, os.ErrPermission
	}}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveShell(conn, cfg, shell)
		}
	}()
	return ln.Addr().String(), hostSigner.PublicKey()
}

func serve(conn net.Conn, cfg *gossh.ServerConfig) { serveShell(conn, cfg, shSh) }

func serveShell(conn net.Conn, cfg *gossh.ServerConfig, shell []string) {
	_, chans, reqs, err := gossh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go gossh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" { // act as a bastion
			forward(nc)
			continue
		}
		ch, chReqs, _ := nc.Accept()
		go func() {
			for req := range chReqs {
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				req.Reply(true, nil)
				cmd := string(req.Payload[4:])
				received.Lock()
				received.cmds = append(received.cmds, cmd)
				received.Unlock()
				c := exec.Command(shell[0], append(slices.Clone(shell[1:]), cmd)...)
				c.Stdin, c.Stdout, c.Stderr = ch, ch, ch.Stderr()
				status := uint32(0)
				if err := c.Run(); err != nil {
					var ee *exec.ExitError
					if errors.As(err, &ee) {
						status = uint32(ee.ExitCode())
					} else {
						status = 255
					}
				}
				b := make([]byte, 4)
				binary.BigEndian.PutUint32(b, status)
				ch.SendRequest("exit-status", false, b)
				ch.Close()
			}
		}()
	}
}

func setup(t *testing.T, trustHost bool) nxssh.Config {
	t.Helper()
	return setupShell(t, trustHost, shSh)
}

// setupShell is setup with a server whose login shell is shell.
func setupShell(t *testing.T, trustHost bool, shell []string) nxssh.Config {
	t.Helper()
	dir := t.TempDir()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := gossh.MarshalPrivateKey(priv, "")
	keyFile := filepath.Join(dir, "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	signer, _ := gossh.NewSignerFromKey(priv)

	addr, hostKey := fakeServerShell(t, signer.PublicKey(), shell)
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)

	known := ""
	if trustHost {
		known = knownhosts.Line([]string{knownhosts.Normalize(addr)}, hostKey) + "\n"
	}
	knownFile := filepath.Join(dir, "known_hosts")
	os.WriteFile(knownFile, []byte(known), 0o600)
	return nxssh.Config{Address: host, Port: port, User: "admin", KeyFile: keyFile, KnownHostsFile: knownFile}
}

func TestRunReturnsStdoutAndExitCode(t *testing.T) {
	tr, err := nxssh.Dial(context.Background(), setup(t, true))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	ok, err := tr.Run(context.Background(), "echo hello")
	if err != nil || ok.Stdout != "hello\n" || ok.ExitCode != 0 {
		t.Fatalf("got %+v err=%v", ok, err)
	}
	bad, err := tr.Run(context.Background(), "echo boom >&2; exit 7")
	if err != nil || bad.ExitCode != 7 || bad.Stderr != "boom\n" {
		t.Fatalf("non-zero exit must be reported in Output, got %+v err=%v", bad, err)
	}
}

func TestDialRejectsUnknownHostKey(t *testing.T) {
	if _, err := nxssh.Dial(context.Background(), setup(t, false)); err == nil {
		t.Fatal("expected unknown host key to be rejected")
	}
}

func TestDialTimesOutWhenServerNeverAnswersHandshake(t *testing.T) {
	cfg := setup(t, true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // accept TCP, never speak SSH
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	cfg.Port, _ = strconv.Atoi(portStr)
	cfg.Timeout = 200 * time.Millisecond

	start := time.Now()
	if _, err := nxssh.Dial(context.Background(), cfg); err == nil {
		t.Fatal("expected handshake timeout")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("handshake not bounded by timeout: %v", time.Since(start))
	}
}

func TestRunInputSendsStdin(t *testing.T) {
	tr, err := nxssh.Dial(context.Background(), setup(t, true))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	out, err := tr.RunInput(context.Background(), "cat", []byte("secret"))
	if err != nil || out.Stdout != "secret" {
		t.Fatalf("got %+v err=%v", out, err)
	}
}

var wrapped = regexp.MustCompile(`^sh -c 'eval "\$\(echo ([A-Za-z0-9+/=]+) \| base64 -d\)"'$`)

func TestCommandsAreSentAsPortableShWrapper(t *testing.T) {
	tr, err := nxssh.Dial(context.Background(), setup(t, true))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	cmd := `if [ -e / ]; then printf '%s' "it's ok"; fi`

	out, err := tr.Run(context.Background(), cmd)

	if err != nil || out.Stdout != "it's ok" {
		t.Fatalf("got %+v err=%v", out, err)
	}
	received.Lock()
	last := received.cmds[len(received.cmds)-1]
	received.Unlock()
	m := wrapped.FindStringSubmatch(last)
	if m == nil {
		t.Fatalf("command must be wrapped so any login shell (fish, csh) passes it untouched, got %q", last)
	}
	if decoded, _ := base64.StdEncoding.DecodeString(m[1]); string(decoded) != "LC_ALL=C; export LC_ALL\n"+cmd || strings.ContainsAny(last, "\\;[") {
		t.Fatalf("payload mismatch or shell syntax outside the wrapper: %q", last)
	}
}

func TestCommandsRunWithCLocale(t *testing.T) {
	tr, err := nxssh.Dial(context.Background(), setup(t, true))
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	out, err := tr.Run(context.Background(), `printf '%s' "$LC_ALL"`)

	if err != nil || out.Stdout != "C" {
		t.Fatalf("remote output must not depend on the server language, got %+v err=%v", out, err)
	}
}

// forward serves a direct-tcpip (jump host) channel by dialing the target.
func forward(nc gossh.NewChannel) {
	var req struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := gossh.Unmarshal(nc.ExtraData(), &req); err != nil {
		nc.Reject(gossh.ConnectionFailed, err.Error())
		return
	}
	target := net.JoinHostPort(req.Host, strconv.Itoa(int(req.Port)))
	received.Lock()
	received.cmds = append(received.cmds, "direct-tcpip "+target)
	received.Unlock()
	up, err := net.Dial("tcp", target)
	if err != nil {
		nc.Reject(gossh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		up.Close()
		return
	}
	go gossh.DiscardRequests(reqs)
	go func() { io.Copy(ch, up); ch.Close() }()
	go func() { io.Copy(up, ch); up.Close() }()
}

// TestHelperProxy is not a real test: Dial runs the test binary as a
// proxy_command that pipes stdin/stdout to the TCP address in its arguments.
func TestHelperProxy(t *testing.T) {
	if os.Getenv("NXGANS_HELPER_PROXY") != "1" {
		t.Skip("helper process")
	}
	args := flagArgs()
	if len(args) != 3 {
		fmt.Fprintf(os.Stderr, "want host port user, got %q\n", args)
		os.Exit(2)
	}
	fmt.Fprintf(os.Stderr, "proxy for user %s\n", args[2])
	up, err := net.Dial("tcp", net.JoinHostPort(args[0], args[1]))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	go func() { io.Copy(up, os.Stdin); up.Close() }()
	io.Copy(os.Stdout, up)
	os.Exit(0)
}

// flagArgs returns the arguments after "--".
func flagArgs() []string {
	for i, a := range os.Args {
		if a == "--" {
			return os.Args[i+1:]
		}
	}
	return nil
}

// helperProxy returns a proxy_command running TestHelperProxy.
func helperProxy(t *testing.T) string {
	t.Setenv("NXGANS_HELPER_PROXY", "1")
	return "exec '" + os.Args[0] + "' -test.run=^TestHelperProxy$ -- %h %p %r"
}

func TestDialThroughProxyCommand(t *testing.T) {
	cfg := setup(t, true)
	cfg.ProxyCommand = helperProxy(t)

	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	out, err := tr.Run(context.Background(), "echo via-proxy")
	if err != nil || out.Stdout != "via-proxy\n" {
		t.Fatalf("got %+v err=%v", out, err)
	}
}

func TestDialThroughProxyCommandStillChecksHostKey(t *testing.T) {
	cfg := setup(t, false)
	cfg.ProxyCommand = helperProxy(t)
	if _, err := nxssh.Dial(context.Background(), cfg); err == nil {
		t.Fatal("expected unknown host key to be rejected through the proxy")
	}
}

func TestDialProxyCommandFailureShowsItsStderr(t *testing.T) {
	cfg := setup(t, true)
	cfg.ProxyCommand = "echo 'cloudflared: login required' >&2; exit 1"
	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "cloudflared: login required") || !strings.Contains(err.Error(), "proxy_command") {
		t.Fatalf("got %v", err)
	}
}

func TestDialProxyCommandIsBoundedByTimeout(t *testing.T) {
	cfg := setup(t, true)
	cfg.ProxyCommand = "sleep 30"
	cfg.Timeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := nxssh.Dial(context.Background(), cfg); err == nil {
		t.Fatal("expected a timeout")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("proxy handshake not bounded: %v", time.Since(start))
	}
}

// twoServers returns a config for a target whose key and the bastion's key
// are both trusted, and the bastion address.
func twoServers(t *testing.T, trustBastion bool) (nxssh.Config, string) {
	t.Helper()
	target := setup(t, true)
	key, _ := os.ReadFile(target.KeyFile)
	signer, _ := gossh.ParsePrivateKey(key)
	bastion, bastionKey := fakeServer(t, signer.PublicKey())
	if trustBastion {
		f, _ := os.OpenFile(target.KnownHostsFile, os.O_APPEND|os.O_WRONLY, 0o600)
		f.WriteString(knownhosts.Line([]string{knownhosts.Normalize(bastion)}, bastionKey) + "\n")
		f.Close()
	}
	return target, bastion
}

func TestDialThroughJumpHost(t *testing.T) {
	cfg, bastion := twoServers(t, true)
	cfg.Jump = "ops@" + bastion

	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	out, err := tr.Run(context.Background(), "echo via-jump")
	if err != nil || out.Stdout != "via-jump\n" {
		t.Fatalf("got %+v err=%v", out, err)
	}
	received.Lock()
	defer received.Unlock()
	want := "direct-tcpip " + net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port))
	if !slices.Contains(received.cmds, want) {
		t.Fatalf("the bastion did not forward to the target: %v", received.cmds)
	}
}

func TestDialJumpHostKeyIsChecked(t *testing.T) {
	cfg, bastion := twoServers(t, false)
	cfg.Jump = bastion
	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "jump host") {
		t.Fatalf("expected the unknown bastion key to be rejected, got %v", err)
	}
}

func TestDialRejectsBadJumpAndProxySettings(t *testing.T) {
	for _, mod := range []func(*nxssh.Config){
		func(c *nxssh.Config) { c.Jump = "a@b@c" },
		func(c *nxssh.Config) { c.Jump = "host:notaport" },
		func(c *nxssh.Config) { c.Jump = "-oProxyCommand=x" },
		func(c *nxssh.Config) { c.Jump = "bastion"; c.ProxyCommand = "nc %h %p" },
	} {
		cfg := setup(t, true)
		mod(&cfg)
		if _, err := nxssh.Dial(context.Background(), cfg); err == nil {
			t.Errorf("%+v: expected an error", cfg)
		}
	}
}

func TestDialUsesTheHostKeyTypeInKnownHosts(t *testing.T) {
	dir := t.TempDir()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := gossh.MarshalPrivateKey(priv, "")
	keyFile := filepath.Join(dir, "id")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	client, _ := gossh.NewSignerFromKey(priv)

	// The server has an ECDSA and an Ed25519 host key; only Ed25519 is trusted.
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecSigner, _ := gossh.NewSignerFromKey(ecKey)
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	edSigner, _ := gossh.NewSignerFromKey(edPriv)
	cfg := &gossh.ServerConfig{PublicKeyCallback: func(_ gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
		if string(k.Marshal()) == string(client.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, os.ErrPermission
	}}
	cfg.AddHostKey(ecSigner)
	cfg.AddHostKey(edSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn, cfg)
		}
	}()
	addr := ln.Addr().String()
	known := filepath.Join(dir, "known_hosts")
	os.WriteFile(known, []byte(knownhosts.Line([]string{knownhosts.Normalize(addr)}, edSigner.PublicKey())+"\n"), 0o600)
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)

	tr, err := nxssh.Dial(context.Background(), nxssh.Config{Address: host, Port: port, User: "admin", KeyFile: keyFile, KnownHostsFile: known})
	if err != nil {
		t.Fatalf("expected the trusted Ed25519 key to be negotiated: %v", err)
	}
	tr.Close()
}

func TestDialProxyCommandRefusesShellCharactersInTokens(t *testing.T) {
	cfg := setup(t, true)
	marker := filepath.Join(t.TempDir(), "pwned")
	cfg.ProxyCommand = "echo %h >/dev/null"
	cfg.Address = "example.com;touch " + marker
	_, err := nxssh.Dial(context.Background(), cfg)
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("a shell command in the address was executed")
	}
	if err == nil || !strings.Contains(err.Error(), "unsafe characters") {
		t.Fatalf("got %v", err)
	}
}

func TestDialProxyCommandFailureKillsItsChildren(t *testing.T) {
	cfg := setup(t, true)
	marker := filepath.Join(t.TempDir(), "still-running")
	// The subshell is a child of sh and survives when only sh is killed.
	cfg.ProxyCommand = "(sleep 1; touch '" + marker + "'); true"
	cfg.Timeout = 200 * time.Millisecond
	if _, err := nxssh.Dial(context.Background(), cfg); err == nil {
		t.Fatal("expected a timeout")
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a child of the proxy command kept running after Dial failed")
	}
}

func TestDialProxyCommandDoesNotInheritPasswords(t *testing.T) {
	cfg := setup(t, true)
	t.Setenv("NXGANS_SSH_PASS", "leak-ssh")
	t.Setenv("NXGANS_BECOME_PASS", "leak-sudo")
	cfg.ProxyCommand = `echo "env:${NXGANS_SSH_PASS}${NXGANS_BECOME_PASS}:end" >&2; exit 1`
	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "env::end") {
		t.Fatalf("the proxy command must not see nxgans passwords: %v", err)
	}
}
