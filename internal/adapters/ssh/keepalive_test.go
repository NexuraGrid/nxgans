package ssh_test

import (
	"context"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// freezer relays TCP to target until freeze is called; then it stops moving
// bytes in both directions without closing anything, like a network cut that
// no side notices.
type freezer struct {
	frozen chan struct{}
	once   sync.Once
}

func (f *freezer) freeze() { f.once.Do(func() { close(f.frozen) }) }

func freezableRelay(t *testing.T, target string) (string, *freezer) {
	t.Helper()
	f := &freezer{frozen: make(chan struct{})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				c.Close()
				return
			}
			t.Cleanup(func() { c.Close(); s.Close() })
			go f.pipe(s, c)
			go f.pipe(c, s)
		}
	}()
	return ln.Addr().String(), f
}

func (f *freezer) pipe(dst io.Writer, src io.Reader) {
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		select {
		case <-f.frozen:
			<-make(chan struct{}) // drop it and hang, like a dead network
		default:
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// relayed is setup with the connection going through a freezable relay.
func relayed(t *testing.T) (nxssh.Config, *freezer) {
	t.Helper()
	cfg := setup(t, true)
	server := net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port))
	addr, f := freezableRelay(t, server)
	host, port, _ := net.SplitHostPort(addr)
	// The relay serves the same host key on its own port.
	known, err := os.ReadFile(cfg.KnownHostsFile)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Replace(string(known), "]:"+strconv.Itoa(cfg.Port)+" ", "]:"+port+" ", 1)
	if err := os.WriteFile(cfg.KnownHostsFile, append(known, line...), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Address = host
	cfg.Port, _ = strconv.Atoi(port)
	return cfg, f
}

// A network cut while a command runs ends the command with an error once the
// host stops answering keepalives, instead of hanging forever.
func TestRunFailsWhenTheNetworkDies(t *testing.T) {
	t.Cleanup(nxssh.SetKeepalive(100*time.Millisecond, 3))
	cfg, f := relayed(t)
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	if _, err := tr.Run(context.Background(), "true"); err != nil {
		t.Fatalf("Run before the cut: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := tr.Run(context.Background(), "sleep 30")
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	f.freeze()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "connection lost: the host did not answer for 300ms") {
			t.Fatalf("Run after the cut = %v, want connection lost", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run still blocked 5 s after the network died")
	}
	// A later command fails at once with the same reason.
	if _, err := tr.Run(context.Background(), "true"); err == nil || !strings.Contains(err.Error(), "connection lost") {
		t.Fatalf("Run on a lost connection = %v, want connection lost", err)
	}
}

// slowRelay relays TCP to target, each direction delayed by delay, like a
// slow link whose round trip is longer than one keepalive interval.
func slowRelay(t *testing.T, target string, delay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", target)
			if err != nil {
				c.Close()
				return
			}
			t.Cleanup(func() { c.Close(); s.Close() })
			go delayed(s, c, delay)
			go delayed(c, s, delay)
		}
	}()
	return ln.Addr().String()
}

func delayed(dst io.WriteCloser, src io.Reader, delay time.Duration) {
	type chunk struct {
		b   []byte
		due time.Time
	}
	q := make(chan chunk, 1024)
	go func() {
		defer dst.Close()
		for c := range q {
			time.Sleep(time.Until(c.due))
			if _, err := dst.Write(c.b); err != nil {
				return
			}
		}
	}()
	defer close(q)
	for {
		buf := make([]byte, 32*1024)
		n, err := src.Read(buf)
		if n > 0 {
			q <- chunk{buf[:n], time.Now().Add(delay)}
		}
		if err != nil {
			return
		}
	}
}

// A host that answers every keepalive, only slower than one interval, is
// not lost: only count intervals without any answer are.
func TestKeepaliveKeepsASlowConnection(t *testing.T) {
	t.Cleanup(nxssh.SetKeepalive(100*time.Millisecond, 3))
	cfg := setup(t, true)
	server := net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port))
	_, port, _ := net.SplitHostPort(slowRelay(t, server, 60*time.Millisecond))
	known, err := os.ReadFile(cfg.KnownHostsFile)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Replace(string(known), "]:"+strconv.Itoa(cfg.Port)+" ", "]:"+port+" ", 1)
	if err := os.WriteFile(cfg.KnownHostsFile, append(known, line...), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Port, _ = strconv.Atoi(port)
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	out, err := tr.Run(context.Background(), "sleep 2; echo ok")
	if err != nil || strings.TrimSpace(out.Stdout) != "ok" {
		t.Fatalf("Run over a slow link = %q, %v; want ok", out.Stdout, err)
	}
}

// Keepalives do not end a long command on a live connection.
func TestKeepaliveKeepsALiveConnection(t *testing.T) {
	t.Cleanup(nxssh.SetKeepalive(50*time.Millisecond, 2))
	cfg, _ := relayed(t)
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	out, err := tr.Run(context.Background(), "sleep 1; echo ok")
	if err != nil || strings.TrimSpace(out.Stdout) != "ok" {
		t.Fatalf("Run = %q, %v; want ok", out.Stdout, err)
	}
}
