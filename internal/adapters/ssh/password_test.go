package ssh_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// accepts says which client credentials a fake server takes; empty or nil
// disables that auth method on the server.
type accepts struct {
	key      gossh.PublicKey
	password string // "password" auth
	kbd      string // "keyboard-interactive" auth
}

// authServer is fakeServer with configurable auth methods.
func authServer(t *testing.T, a accepts) (addr string, hostKey gossh.PublicKey) {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := gossh.NewSignerFromKey(hostPriv)
	cfg := &gossh.ServerConfig{}
	if a.key != nil {
		cfg.PublicKeyCallback = func(_ gossh.ConnMetadata, k gossh.PublicKey) (*gossh.Permissions, error) {
			if string(k.Marshal()) == string(a.key.Marshal()) {
				return nil, nil
			}
			return nil, os.ErrPermission
		}
	}
	if a.password != "" {
		cfg.PasswordCallback = func(_ gossh.ConnMetadata, pw []byte) (*gossh.Permissions, error) {
			if string(pw) == a.password {
				return nil, nil
			}
			return nil, os.ErrPermission
		}
	}
	if a.kbd != "" {
		cfg.KeyboardInteractiveCallback = func(_ gossh.ConnMetadata, ask gossh.KeyboardInteractiveChallenge) (*gossh.Permissions, error) {
			ans, err := ask("", "", []string{"Password: "}, []bool{false})
			if err != nil {
				return nil, err
			}
			if len(ans) == 1 && ans[0] == a.kbd {
				return nil, nil
			}
			return nil, os.ErrPermission
		}
	}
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

// clientKey writes a fresh unencrypted key to dir and returns its path and
// public key.
func clientKey(t *testing.T, dir string) (string, gossh.PublicKey) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := gossh.MarshalPrivateKey(priv, "")
	keyFile := filepath.Join(dir, "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	signer, _ := gossh.NewSignerFromKey(priv)
	return keyFile, signer.PublicKey()
}

// trust appends the host key of addr to the known_hosts file.
func trust(t *testing.T, knownFile, addr string, hostKey gossh.PublicKey) {
	t.Helper()
	f, err := os.OpenFile(knownFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(knownhosts.Line([]string{knownhosts.Normalize(addr)}, hostKey) + "\n")
	f.Close()
}

// configFor returns a config for a trusted server at addr using keyFile.
func configFor(t *testing.T, addr string, hostKey gossh.PublicKey, keyFile string) nxssh.Config {
	t.Helper()
	knownFile := filepath.Join(t.TempDir(), "known_hosts")
	trust(t, knownFile, addr, hostKey)
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	return nxssh.Config{Address: host, Port: port, User: "admin", KeyFile: keyFile, KnownHostsFile: knownFile}
}

func mustRun(t *testing.T, cfg nxssh.Config) {
	t.Helper()
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	out, err := tr.Run(context.Background(), "echo logged-in")
	if err != nil || out.Stdout != "logged-in\n" {
		t.Fatalf("got %+v err=%v", out, err)
	}
}

func TestDialWithPasswordWhenKeyFileIsMissing(t *testing.T) {
	addr, hostKey := authServer(t, accepts{password: "s3cret"})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.Password = "s3cret"

	mustRun(t, cfg)
}

func TestDialWithPasswordThroughKeyboardInteractive(t *testing.T) {
	addr, hostKey := authServer(t, accepts{kbd: "s3cret"})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.Password = "s3cret"

	mustRun(t, cfg)
}

func TestDialPrefersKeyAndFallsBackToPassword(t *testing.T) {
	keyFile, pub := clientKey(t, t.TempDir())

	keyOnly, keyOnlyHost := authServer(t, accepts{key: pub})
	cfg := configFor(t, keyOnly, keyOnlyHost, keyFile)
	cfg.Password = "s3cret"
	mustRun(t, cfg)

	_, otherPub := clientKey(t, t.TempDir())
	pwOnly, pwOnlyHost := authServer(t, accepts{key: otherPub, password: "s3cret"})
	cfg = configFor(t, pwOnly, pwOnlyHost, keyFile)
	cfg.Password = "s3cret"
	mustRun(t, cfg)
}

func TestDialWrongPasswordIsAnAuthError(t *testing.T) {
	addr, hostKey := authServer(t, accepts{password: "s3cret", kbd: "s3cret"})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.Password = "wrong"
	cfg.Timeout = 2 * time.Second

	start := time.Now()
	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("expected an authentication error, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("wrong password not bounded by the timeout: %v", time.Since(start))
	}
}

func TestDialWithoutPasswordStillNeedsTheKeyFile(t *testing.T) {
	addr, hostKey := authServer(t, accepts{password: "s3cret"})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))

	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.HasPrefix(err.Error(), "read ssh key: ") || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the previous key error, got %v", err)
	}
}

func TestDialWithPasswordThroughJumpHost(t *testing.T) {
	target, targetKey := authServer(t, accepts{password: "s3cret"})
	bastion, bastionKey := authServer(t, accepts{password: "s3cret"})
	cfg := configFor(t, target, targetKey, filepath.Join(t.TempDir(), "no-such-key"))
	trust(t, cfg.KnownHostsFile, bastion, bastionKey)
	cfg.Jump = "ops@" + bastion
	cfg.Password = "s3cret"

	mustRun(t, cfg)
}
