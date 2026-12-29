package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func TestInitWritesAProjectThatValidates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")

	code, out, _ := run(t, porttest.NewFake(), "init", dir)
	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
	secrets := filepath.Join(dir, "secrets.yaml")
	code, out, _ = run(t, porttest.NewFake(), "validate", "-i", filepath.Join(dir, "inventory.yaml"), "-s", filepath.Join(dir, "state.yaml"), "--secrets", secrets)
	if code != 0 {
		t.Fatalf("the generated files must validate: code=%d out=%s", code, out)
	}
	if info, err := os.Stat(secrets); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("secrets mode: %v %v", info, err)
	}
	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(ignore) != "secrets.yaml\n" {
		t.Fatalf(".gitignore = %q", ignore)
	}
}

func TestInitNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "state.yaml"), []byte("mine\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("dist"), 0o644)

	code, out, _ := run(t, porttest.NewFake(), "init", dir)
	run(t, porttest.NewFake(), "init", dir) // twice: nothing is repeated

	state, _ := os.ReadFile(filepath.Join(dir, "state.yaml"))
	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if code != 0 || string(state) != "mine\n" || string(ignore) != "dist\nsecrets.yaml\n" || !strings.Contains(out, "kept    "+filepath.Join(dir, "state.yaml")) {
		t.Fatalf("code=%d state=%q ignore=%q out=%s", code, state, ignore, out)
	}
}

func TestInitIgnoresSecretsDespiteAComment(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("# never commit secrets.yaml\n"), 0o644)

	run(t, porttest.NewFake(), "init", dir)

	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if string(ignore) != "# never commit secrets.yaml\nsecrets.yaml\n" {
		t.Fatalf(".gitignore = %q", ignore)
	}
}

// git does not follow a .gitignore link, so the secrets would not be ignored.
func TestInitRefusesALinkedGitignore(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	os.WriteFile(outside, []byte("keep\n"), 0o644)
	if err := os.Symlink(outside, filepath.Join(dir, ".gitignore")); err != nil {
		t.Skip("symlinks not available:", err)
	}

	code, out, _ := run(t, porttest.NewFake(), "init", dir)

	got, _ := os.ReadFile(outside)
	_, err := os.Stat(filepath.Join(dir, "secrets.yaml"))
	if code != 1 || string(got) != "keep\n" || !os.IsNotExist(err) {
		t.Fatalf("code=%d outside=%q secrets err=%v out=%s", code, got, err, out)
	}
}
