package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func runSSHPass(t *testing.T, args ...string) (code int, out string, passwords []string) {
	t.Helper()
	fake := porttest.NewFake().On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1:1::/h:/bin/sh\n"})
	var o, e bytes.Buffer
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		passwords = append(passwords, h.SSHPassword)
		return fake, nil
	}
	code = cli.Run(context.Background(), args, &o, &e, dial)
	return code, o.String() + e.String(), passwords
}

func TestAskSSHPassPromptsOnceForAllHosts(t *testing.T) {
	inv, state := becomeFiles(t, "false")
	t.Setenv("NXGANS_SSH_PASS", "")
	prompts := 0
	defer cli.SetPasswordPrompt(func(p string) (string, error) {
		prompts++
		if p != "SSH password: " {
			t.Errorf("prompt %q", p)
		}
		return "pw", nil
	})()

	code, out, pws := runSSHPass(t, "plan", "-i", inv, "-s", state, "--ask-ssh-pass")

	if code != 0 || prompts != 1 || len(pws) != 2 || pws[0] != "pw" || pws[1] != "pw" {
		t.Fatalf("code=%d prompts=%d passwords=%v out=%s", code, prompts, pws, out)
	}
	if strings.Contains(out, "pw\n") {
		t.Fatalf("the password must not be printed: %s", out)
	}
}

func TestSSHPassFromEnvironmentNeedsNoPrompt(t *testing.T) {
	inv, state := becomeFiles(t, "false")
	t.Setenv("NXGANS_SSH_PASS", "from-env")
	defer cli.SetPasswordPrompt(func(string) (string, error) { t.Fatal("must not prompt"); return "", nil })()

	code, out, pws := runSSHPass(t, "plan", "-i", inv, "-s", state, "--ask-ssh-pass")

	if code != 0 || len(pws) != 2 || pws[0] != "from-env" || pws[1] != "from-env" {
		t.Fatalf("code=%d passwords=%v out=%s", code, pws, out)
	}
}

func TestNoSSHPassMeansNoPromptAndNoPassword(t *testing.T) {
	inv, state := becomeFiles(t, "false")
	t.Setenv("NXGANS_SSH_PASS", "")
	defer cli.SetPasswordPrompt(func(string) (string, error) { t.Fatal("must not prompt"); return "", nil })()

	code, _, pws := runSSHPass(t, "plan", "-i", inv, "-s", state)

	if code != 0 || len(pws) != 2 || pws[0] != "" || pws[1] != "" {
		t.Fatalf("code=%d passwords=%v", code, pws)
	}
}

func TestSSHPassWarnsOnceAboutAnUnusableKey(t *testing.T) {
	_, state := becomeFiles(t, "false")
	dir := t.TempDir()
	key := filepath.Join(dir, "id_bad")
	os.WriteFile(key, []byte("not a key"), 0o600)
	inv := filepath.Join(dir, "inventory.yaml")
	os.WriteFile(inv, []byte("defaults: {key: "+key+"}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n  - name: web2\n    address: 10.0.0.6\n"), 0o600)
	t.Setenv("NXGANS_SSH_PASS", "pw")
	t.Setenv("SSH_AUTH_SOCK", "")

	code, out, _ := runSSHPass(t, "plan", "-i", inv, "-s", state)

	want := "warning: ssh key " + key + " cannot be used ("
	if code != 0 || strings.Count(out, want) != 1 || !strings.Contains(out, "); hosts using it log in with the SSH password\n") {
		t.Fatalf("code=%d out=%s", code, out)
	}

	t.Setenv("SSH_AUTH_SOCK", "/run/agent.sock")
	_, out, _ = runSSHPass(t, "plan", "-i", inv, "-s", state)
	if !strings.Contains(out, "); hosts using it log in with the keys of ssh-agent (SSH_AUTH_SOCK), then the SSH password\n") {
		t.Fatalf("with an agent: out=%s", out)
	}
}

func TestNoKeyWarningWithoutPasswordOrWithAMissingKey(t *testing.T) {
	_, state := becomeFiles(t, "false")
	dir := t.TempDir()
	bad := filepath.Join(dir, "id_bad")
	os.WriteFile(bad, []byte("not a key"), 0o600)
	for _, c := range []struct{ key, pass string }{{bad, ""}, {filepath.Join(dir, "missing"), "pw"}} {
		inv := filepath.Join(dir, "inventory.yaml")
		os.WriteFile(inv, []byte("defaults: {key: "+c.key+"}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
		t.Setenv("NXGANS_SSH_PASS", c.pass)

		_, out, _ := runSSHPass(t, "plan", "-i", inv, "-s", state)

		if strings.Contains(out, "warning: ssh key") {
			t.Fatalf("key=%s pass=%q: unexpected warning: %s", c.key, c.pass, out)
		}
	}
}
