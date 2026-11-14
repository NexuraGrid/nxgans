package ssh

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// tokenValue is what %h and %r may expand to. The command runs with sh -c, so
// shell characters in an address or user would run as commands (like
// OpenSSH since 9.6, CVE-2023-51385, they are refused).
var tokenValue = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._:@\[\]-]*$`)

// expandProxyCommand replaces the OpenSSH tokens %h, %p, %r and %%.
func expandProxyCommand(cmd, host string, port int, user string) (string, error) {
	for token, v := range map[string]string{"%h": host, "%r": user} {
		if strings.Contains(cmd, token) && !tokenValue.MatchString(v) {
			return "", fmt.Errorf("proxy_command: refusing to expand %s to %q: unsafe characters for a shell command", token, v)
		}
	}
	var b strings.Builder
	for i := 0; i < len(cmd); i++ {
		if cmd[i] != '%' {
			b.WriteByte(cmd[i])
			continue
		}
		if i+1 == len(cmd) {
			return "", errors.New("proxy_command: trailing %")
		}
		i++
		switch cmd[i] {
		case 'h':
			b.WriteString(host)
		case 'p':
			b.WriteString(strconv.Itoa(port))
		case 'r':
			b.WriteString(user)
		case '%':
			b.WriteByte('%')
		default:
			return "", fmt.Errorf("proxy_command: unknown token %%%c (use %%h, %%p, %%r or %%%%)", cmd[i])
		}
	}
	return b.String(), nil
}

// proxyConn is a net.Conn over the stdin/stdout of a local proxy command.
type proxyConn struct {
	cmd    *exec.Cmd
	r      *os.File // the command's stdout
	w      *os.File // the command's stdin
	stderr *capBuffer
	remote proxyAddr // the target "host:port", used for known_hosts matching
	once   sync.Once
}

// startProxy runs cmd with sh -c to reach addr ("host:port").
func startProxy(cmd, addr string) (*proxyConn, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	c := exec.Command("/bin/sh", "-c", cmd)
	stderr := &capBuffer{max: 4096}
	c.Stdin, c.Stdout, c.Stderr = inR, outW, stderr
	c.Env = proxyEnv(os.Environ())
	c.WaitDelay = time.Second // do not hang on children that keep stderr open
	ownProcessGroup(c)        // so Close also stops the command's children
	err = c.Start()
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, err
	}
	return &proxyConn{cmd: c, r: outR, w: inW, stderr: stderr, remote: proxyAddr(addr)}, nil
}

func (p *proxyConn) Read(b []byte) (int, error)  { return p.r.Read(b) }
func (p *proxyConn) Write(b []byte) (int, error) { return p.w.Write(b) }

// Close stops the proxy command.
func (p *proxyConn) Close() error {
	p.once.Do(func() {
		p.w.Close()
		p.r.Close()
		killProcessGroup(p.cmd)
		_ = p.cmd.Wait()
	})
	return nil
}

// stderrNote returns what the proxy printed on stderr, for error messages.
func (p *proxyConn) stderrNote() string {
	p.Close() // wait for the command so its stderr is complete
	if msg := strings.TrimSpace(p.stderr.String()); msg != "" {
		return " (proxy_command said: " + msg + ")"
	}
	return ""
}

func (p *proxyConn) LocalAddr() net.Addr  { return proxyAddr("proxy_command:0") }
func (p *proxyConn) RemoteAddr() net.Addr { return p.remote }
func (p *proxyConn) SetDeadline(t time.Time) error {
	return errors.Join(p.r.SetDeadline(t), p.w.SetDeadline(t))
}
func (p *proxyConn) SetReadDeadline(t time.Time) error  { return p.r.SetReadDeadline(t) }
func (p *proxyConn) SetWriteDeadline(t time.Time) error { return p.w.SetWriteDeadline(t) }

// proxyAddr is a "host:port" address reached through the proxy command.
type proxyAddr string

func (proxyAddr) Network() string  { return "proxy_command" }
func (a proxyAddr) String() string { return string(a) }

// capBuffer keeps the first max bytes written to it.
type capBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(b[:min(len(b), room)])
	}
	return len(b), nil
}

func (c *capBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

var (
	jumpUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,31}$`)
	jumpHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$|^\[[0-9A-Fa-f:.]+\]$`)
)

// parseJump parses "[user@]host[:port]"; IPv6 addresses go in brackets.
func parseJump(spec, defaultUser string) (user, addr string, err error) {
	bad := func() (string, string, error) {
		return "", "", fmt.Errorf("invalid jump %q (want [user@]host[:port])", spec)
	}
	user = defaultUser
	rest := spec
	if u, h, ok := strings.Cut(spec, "@"); ok {
		if !jumpUser.MatchString(u) {
			return bad()
		}
		user, rest = u, h
	}
	host, port := rest, "22"
	if i := strings.LastIndex(rest, ":"); i >= 0 && !strings.HasSuffix(rest, "]") {
		host, port = rest[:i], rest[i+1:]
	}
	if !jumpHost.MatchString(host) {
		return bad()
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return bad()
	}
	return user, net.JoinHostPort(strings.Trim(host, "[]"), port), nil
}

// secretEnv are nxgans variables holding passwords; the proxy command (for
// example cloudflared) has no use for them, so they are not passed on.
var secretEnv = []string{"NXGANS_SSH_PASS=", "NXGANS_BECOME_PASS="}

func proxyEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		secret := false
		for _, prefix := range secretEnv {
			secret = secret || strings.HasPrefix(kv, prefix)
		}
		if !secret {
			out = append(out, kv)
		}
	}
	return out
}
