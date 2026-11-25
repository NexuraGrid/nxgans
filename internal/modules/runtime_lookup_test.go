package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The lookup is shell code: run it with a real sh. A docker-compose in PATH
// must be found (and the lookup must exit 0), not only one in a cli-plugins directory.
func TestProviderLookupFindsTheProviderInPath(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{ProviderDockerCompose, ProviderPodmanCompose} {
		bin := filepath.Join(dir, p)
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", providerLookup(p))
		cmd.Env = []string{"PATH=" + dir}
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != bin {
			t.Errorf("%s: out=%q err=%v", p, out, err)
		}
	}
}

func TestProviderLookupFailsWhenTheProviderIsMissing(t *testing.T) {
	for _, p := range []string{ProviderDockerCompose, ProviderPodmanCompose} {
		cmd := exec.Command("sh", "-c", providerLookup(p))
		cmd.Env = []string{"PATH=" + t.TempDir()}
		if out, err := cmd.Output(); err == nil && !strings.Contains(string(out), "cli-plugins") {
			t.Errorf("%s: want a failure, got out=%q", p, out)
		}
	}
}
