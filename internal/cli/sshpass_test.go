package cli_test

import (
	"bytes"
	"context"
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
