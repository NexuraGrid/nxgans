package jobkey_test

import (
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

func TestIDRefusesWhatCannotNameAKey(t *testing.T) {
	for _, dir := range []string{"/", ".", "/jobs/..", "/jobs/-x", "/jobs/a b", "/jobs/a..b"} {
		if _, err := jobkey.ID(dir); err == nil {
			t.Errorf("%q accepted", dir)
		}
	}
}
