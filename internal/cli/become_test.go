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

func becomeFiles(t *testing.T, become string) (inv, state string) {
	dir := t.TempDir()
	inv = filepath.Join(dir, "inventory.yaml")
	state = filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("defaults: {become: "+become+"}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n  - name: web2\n    address: 10.0.0.6\n"), 0o600)
	os.WriteFile(state, []byte("users:\n  - name: juan\n"), 0o600)
	return inv, state
}

func runCapture(t *testing.T, args ...string) (code int, out string, passwords []string) {
	t.Helper()
	fake := porttest.NewFake().On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1:1::/h:/bin/sh\n"})
	var o, e bytes.Buffer
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		passwords = append(passwords, h.BecomePassword)
		return fake, nil
	}
	code = cli.Run(context.Background(), args, &o, &e, dial)
	return code, o.String() + e.String(), passwords
}

func TestAskBecomePassPromptsOnceForAllHosts(t *testing.T) {
	inv, state := becomeFiles(t, "true")
	t.Setenv("NXGANS_BECOME_PASS", "")
	prompts := 0
	defer cli.SetPasswordPrompt(func(p string) (string, error) {
		prompts++
		if !strings.Contains(p, "BECOME password") {
			t.Errorf("prompt %q", p)
		}
		return "pw", nil
	})()

	code, out, pws := runCapture(t, "plan", "-i", inv, "-s", state, "--ask-become-pass")

	if code != 0 || prompts != 1 || len(pws) != 2 || pws[0] != "pw" || pws[1] != "pw" {
		t.Fatalf("code=%d prompts=%d passwords=%v out=%s", code, prompts, pws, out)
	}
}

func TestBecomePassFromEnvironmentNeedsNoPrompt(t *testing.T) {
	inv, state := becomeFiles(t, "true")
	t.Setenv("NXGANS_BECOME_PASS", "from-env")
	defer cli.SetPasswordPrompt(func(string) (string, error) { t.Fatal("must not prompt"); return "", nil })()

	code, out, pws := runCapture(t, "plan", "-i", inv, "-s", state)

	if code != 0 || pws[0] != "from-env" {
		t.Fatalf("code=%d passwords=%v out=%s", code, pws, out)
	}
}

func TestNoBecomeMeansNoPromptAndNoPassword(t *testing.T) {
	inv, state := becomeFiles(t, "false")
	t.Setenv("NXGANS_BECOME_PASS", "")
	defer cli.SetPasswordPrompt(func(string) (string, error) { t.Fatal("must not prompt"); return "", nil })()

	code, _, pws := runCapture(t, "plan", "-i", inv, "-s", state, "--ask-become-pass")

	if code != 0 || pws[0] != "" {
		t.Fatalf("code=%d passwords=%v", code, pws)
	}
}

func TestEmptyBecomePasswordIsUsageError(t *testing.T) {
	inv, state := becomeFiles(t, "true")
	t.Setenv("NXGANS_BECOME_PASS", "")
	defer cli.SetPasswordPrompt(func(string) (string, error) { return "", nil })()

	code, out, pws := runCapture(t, "plan", "-i", inv, "-s", state, "--ask-become-pass")

	if code != 2 || len(pws) != 0 {
		t.Fatalf("code=%d dialed=%d out=%s", code, len(pws), out)
	}
}
