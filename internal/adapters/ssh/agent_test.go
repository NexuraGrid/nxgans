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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// sshAgent serves a keyring holding keys on a unix socket and returns its
// path and a counter of the agent connections still open.
func sshAgent(t *testing.T, keys ...ed25519.PrivateKey) (string, *atomic.Int32) {
	t.Helper()
	kr := agent.NewKeyring()
	for _, k := range keys {
		if err := kr.Add(agent.AddedKey{PrivateKey: k}); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := os.MkdirTemp("", "agent") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	open := &atomic.Int32{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			open.Add(1)
			go func() { agent.ServeAgent(kr, conn); conn.Close(); open.Add(-1) }()
		}
	}()
	return sock, open
}

func newKey(t *testing.T) (ed25519.PrivateKey, gossh.PublicKey) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := gossh.NewSignerFromKey(priv)
	return priv, signer.PublicKey()
}

func TestDialUsesTheAgentWhenTheKeyFileIsMissing(t *testing.T) {
	priv, pub := newKey(t)
	sock, _ := sshAgent(t, priv)
	addr, hostKey := authServer(t, accepts{key: pub})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.AgentSocket = sock

	mustRun(t, cfg)
}

func TestDialUsesTheAgentForAPassphraseProtectedKeyFile(t *testing.T) {
	priv, pub := newKey(t)
	sock, _ := sshAgent(t, priv)
	block, err := gossh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("phrase"))
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "id_ed25519")
	os.WriteFile(keyFile, pem.EncodeToMemory(block), 0o600)
	addr, hostKey := authServer(t, accepts{key: pub})
	cfg := configFor(t, addr, hostKey, keyFile)
	cfg.AgentSocket = sock

	mustRun(t, cfg)
}

func TestDialOffersTheKeyFileThenTheAgentThenThePassword(t *testing.T) {
	keyFile, _ := clientKey(t, t.TempDir()) // not accepted by the server
	priv, pub := newKey(t)
	sock, _ := sshAgent(t, priv)
	tries := &atomic.Int32{}
	addr, hostKey := authServer(t, accepts{key: pub, password: "s3cret", tries: tries})
	cfg := configFor(t, addr, hostKey, keyFile)
	cfg.AgentSocket = sock
	cfg.Password = "s3cret"

	mustRun(t, cfg)
	if n := tries.Load(); n != 0 {
		t.Fatalf("the password was sent %d time(s) although the agent key was accepted", n)
	}
}

func TestDialUsesTheAgentThroughAJumpHost(t *testing.T) {
	priv, pub := newKey(t)
	sock, _ := sshAgent(t, priv)
	target, targetKey := authServer(t, accepts{key: pub})
	bastion, bastionKey := authServer(t, accepts{key: pub})
	cfg := configFor(t, target, targetKey, filepath.Join(t.TempDir(), "no-such-key"))
	trust(t, cfg.KnownHostsFile, bastion, bastionKey)
	cfg.Jump = "ops@" + bastion
	cfg.AgentSocket = sock

	mustRun(t, cfg)
}

func TestDialClosesTheAgentConnection(t *testing.T) {
	priv, pub := newKey(t)
	sock, open := sshAgent(t, priv)
	addr, hostKey := authServer(t, accepts{key: pub})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.AgentSocket = sock

	mustRun(t, cfg)
	for i := 0; i < 100 && open.Load() != 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if n := open.Load(); n != 0 {
		t.Fatalf("%d agent connection(s) left open", n)
	}
}

func TestDialWithAnUnreachableOrEmptyAgentKeepsTheKeyError(t *testing.T) {
	empty, _ := sshAgent(t)
	for name, sock := range map[string]string{
		"unreachable": filepath.Join(t.TempDir(), "no-such-socket"),
		"no keys":     empty,
	} {
		t.Run(name, func(t *testing.T) {
			_, pub := newKey(t)
			addr, hostKey := authServer(t, accepts{key: pub})
			cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
			cfg.AgentSocket = sock

			_, err := nxssh.Dial(context.Background(), cfg)
			if err == nil || !strings.HasPrefix(err.Error(), "read ssh key: ") || !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected the previous key error, got %v", err)
			}
		})
	}
}

func TestDialAuthFailureWithAgentKeysStillNamesTheKeyFileProblem(t *testing.T) {
	agentKey, _ := newKey(t)
	sock, _ := sshAgent(t, agentKey) // a key the server does not accept
	_, pub := newKey(t)
	addr, hostKey := authServer(t, accepts{key: pub})
	cfg := configFor(t, addr, hostKey, filepath.Join(t.TempDir(), "no-such-key"))
	cfg.AgentSocket = sock

	_, err := nxssh.Dial(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "unable to authenticate") ||
		!strings.Contains(err.Error(), "; read ssh key: ") || !strings.HasSuffix(err.Error(), " (no key of ssh-agent was accepted)") {
		t.Fatalf("err = %v", err)
	}
}
