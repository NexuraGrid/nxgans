//go:build !windows

package jobkey_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

// Every key that fails a check is deleted as well, without its content in
// the error; a key the checks accept is deleted after it is read.
func TestTakeDeletesEveryKeyItRefuses(t *testing.T) {
	for _, m := range []os.FileMode{0o640, 0o604, 0o620, 0o602, 0o601, 0o610, 0o700, 0o400} {
		p := keyFile(t, "job1", "AGE-SECRET-KEY-1ABC", 0o600)
		os.Chmod(p, m)
		_, err := jobkey.Take("/j/job1")
		if refused := m&0o077 != 0; refused != (err != nil) {
			t.Errorf("mode %04o: err=%v", m, err)
		}
		if err != nil && strings.Contains(err.Error(), "AGE-SECRET") {
			t.Errorf("mode %04o: the key is in the error", m)
		}
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("mode %04o: the key is still there", m)
		}
	}
}

func TestTakeDeletesARefusedSymlinkButNotItsTarget(t *testing.T) {
	p := keyFile(t, "job1", "x", 0o600)
	os.Remove(p)
	real := filepath.Join(t.TempDir(), "real")
	os.WriteFile(real, []byte("AGE-SECRET-KEY-1ABC"), 0o600)
	os.Symlink(real, p)
	_, err := jobkey.Take("/j/job1")
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") || strings.Contains(err.Error(), "AGE-SECRET") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the link is still there")
	}
	if data, err := os.ReadFile(real); err != nil || string(data) != "AGE-SECRET-KEY-1ABC" {
		t.Fatalf("the link target was touched: %q %v", data, err)
	}
}

func TestTakeRefusesADirectoryOrAFIFO(t *testing.T) {
	p := keyFile(t, "job1", "x", 0o600)
	os.Remove(p)
	os.Mkdir(p, 0o700)
	if _, err := jobkey.Take("/j/job1"); err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("a directory: %v", err)
	}
	os.Remove(p)
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	if _, err := jobkey.Take("/j/job1"); err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("a FIFO: %v", err)
	}
}

// A key the runner cannot even open (mode 0000) is refused and deleted.
func TestTakeDeletesAKeyItCannotOpen(t *testing.T) {
	p := keyFile(t, "job1", "AGE-SECRET-KEY-1ABC", 0o600)
	os.Chmod(p, 0)
	_, err := jobkey.Take("/j/job1")
	if err == nil || errors.Is(err, jobkey.ErrGone) || strings.Contains(err.Error(), "AGE-SECRET") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the key is still there")
	}
}

// A backslash and a colon are not separators here, so they are refused as
// characters of the ID (on Windows they split the path instead).
func TestIDRefusesBackslashAndColon(t *testing.T) {
	for _, dir := range []string{`a\b`, "a:b"} {
		if _, err := jobkey.ID(dir); err == nil {
			t.Errorf("%q accepted", dir)
		}
	}
}

// A key file longer than any key is refused, never cut, and deleted.
func TestTakeRefusesAKeyTooLong(t *testing.T) {
	p := keyFile(t, "job1", strings.Repeat("k", jobkey.MaxKeySize+1), 0o600)
	_, err := jobkey.Take("/j/job1")
	if err == nil || !strings.Contains(err.Error(), "is longer than 4096 bytes") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the key is still there")
	}
}
