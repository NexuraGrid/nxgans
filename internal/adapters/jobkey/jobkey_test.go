package jobkey_test

import (
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
)

func TestLinuxPathIsInRAM(t *testing.T) {
	if p := jobkey.LinuxPath(true, "/run/user/1000", "20261127T130000Z-ab12"); p != "/run/nxgans/jobs/20261127T130000Z-ab12.key" {
		t.Fatalf("root: %s", p)
	}
	if p := jobkey.LinuxPath(false, "/run/user/1000", "20261127T130000Z-ab12"); p != "/run/user/1000/nxgans/jobs/20261127T130000Z-ab12.key" {
		t.Fatalf("rootless: %s", p)
	}
}

func TestIDIsTheLastElementOfTheJobDir(t *testing.T) {
	id, err := jobkey.ID("/var/lib/nxgans/jobs/20261127T130000Z-ab12/")
	if err != nil || id != "20261127T130000Z-ab12" {
		t.Fatalf("id=%q err=%v", id, err)
	}
}

func TestIDAcceptsPlainJobDirs(t *testing.T) {
	for in, want := range map[string]string{"job1": "job1", "a/b/../job2": "job2", "./job3": "job3", "/x/" + strings.Repeat("a", 128): strings.Repeat("a", 128)} {
		if got, err := jobkey.ID(in); err != nil || got != want {
			t.Errorf("ID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestIDRefusesWhatCannotNameAKey(t *testing.T) {
	for _, dir := range []string{"", "/", ".", "..", "/jobs/..", "job/..", "/jobs/-x", "/jobs/.hidden", "/jobs/a b", "/jobs/a..b", "jöb", "a\nb", `a\b`, "a:b", "job%2f", "/x/" + strings.Repeat("a", 129)} {
		if _, err := jobkey.ID(dir); err == nil {
			t.Errorf("%q accepted", dir)
		}
	}
}
