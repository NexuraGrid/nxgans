package ssh_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// fakeServer accepts one public key and answers "exec" requests: the command
// "fail" exits 7 with stderr, anything else is echoed on stdout with exit 0.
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
				status := uint32(0)
				if cmd == "cat" {
					io.Copy(ch, ch) // echo stdin until the client closes it
				} else if cmd == "fail" {
					ch.Stderr().Write([]byte("boom"))
					status = 7
				} else {
					ch.Write([]byte(cmd))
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

	ok, err := tr.Run(context.Background(), "hello")
	if err != nil || ok.Stdout != "hello" || ok.ExitCode != 0 {
		t.Fatalf("got %+v err=%v", ok, err)
	}
	bad, err := tr.Run(context.Background(), "fail")
	if err != nil || bad.ExitCode != 7 || bad.Stderr != "boom" {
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
