package ssh_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
			go serve(conn, cfg)
		}
	}()
	return ln.Addr().String(), hostSigner.PublicKey()
}

func serve(conn net.Conn, cfg *gossh.ServerConfig) {
	_, chans, reqs, err := gossh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go gossh.DiscardRequests(reqs)
	for nc := range chans {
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
				c := exec.Command("/bin/sh", "-c", cmd)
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
	dir := t.TempDir()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := gossh.MarshalPrivateKey(priv, "")
	keyFile := filepath.Join(dir, "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	signer, _ := gossh.NewSignerFromKey(priv)

	addr, hostKey := fakeServer(t, signer.PublicKey())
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
