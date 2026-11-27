//go:build !windows

package jobkey_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
)

// keyFile puts a key for job id where a rootless runner looks for it.
func keyFile(t *testing.T, id, content string, mode os.FileMode) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("as root the key lives in /run/nxgans/jobs")
	}
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	p := jobkey.LinuxPath(false, run, id)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTakeReadsTheKeyAndDeletesIt(t *testing.T) {
	p := keyFile(t, "job1", "AGE-SECRET-KEY-1XYZ\n", 0o600)

	key, err := jobkey.Take("/var/lib/nxgans/jobs/job1")

	if err != nil || key != "AGE-SECRET-KEY-1XYZ" {
		t.Fatalf("key=%q err=%v", key, err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the key is still there: %v", err)
	}
	if _, err := jobkey.Take("/var/lib/nxgans/jobs/job1"); !errors.Is(err, jobkey.ErrGone) {
		t.Fatalf("a key was used twice: %v", err)
	}
}

func TestTakeWithoutAKeyIsGone(t *testing.T) {
	keyFile(t, "other", "k", 0o600)
	_, err := jobkey.Take("/jobs/job1")
	if !errors.Is(err, jobkey.ErrGone) || !strings.Contains(err.Error(), "job1.key") {
		t.Fatalf("err = %v", err)
	}
}

func TestTakeRefusesAKeyOthersCanRead(t *testing.T) {
	p := keyFile(t, "job1", "k", 0o640)
	os.Chmod(p, 0o640)
	_, err := jobkey.Take("/jobs/job1")
	if err == nil || !strings.Contains(err.Error(), "accessible by other users (mode 0640)") {
		t.Fatalf("err = %v", err)
	}
}

func TestTakeRefusesASymlink(t *testing.T) {
	p := keyFile(t, "job1", "k", 0o600)
	target := p + ".real"
	os.Rename(p, target)
	os.Symlink(target, p)
	_, err := jobkey.Take("/jobs/job1")
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the link target was touched: %v", err)
	}
}

func TestTakeFallsBackToRunUser(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root the key lives in /run/nxgans/jobs")
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	_, err := jobkey.Take("/jobs/no-such-job-xyz")
	if !errors.Is(err, jobkey.ErrGone) || !strings.Contains(err.Error(), "/run/user/") {
		t.Fatalf("err = %v", err)
	}
}
