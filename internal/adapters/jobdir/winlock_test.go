//go:build linux

package jobdir_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh/pwshtest"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// The Windows lock runs here with a local pwsh: the same file logic as on a
// Windows host. Its alive conditions are plain PowerShell expressions.

func TestWinAcquireTakesAFreeLock(t *testing.T) {
	p := pwshtest.New(t)
	root := filepath.Join(t.TempDir(), "jobs")
	if err := jobdir.WinAcquire(ctx, p, root, id1, "$true"); err != nil {
		t.Fatal(err)
	}
	if got := lockOf(t, root); got != id1+"\n" {
		t.Fatalf("lock %q", got)
	}
}

func TestWinAcquireRefusesWhileTheHolderRuns(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))

	err := jobdir.WinAcquire(ctx, p, root, id2, "$holder -eq '"+id1+"'")

	var busy *jobdir.BusyError
	if !errors.As(err, &busy) || busy.Holder != id1 || err.Error() != "job "+id1+" is running (nxgans jobs status)" {
		t.Fatalf("err = %v", err)
	}
	if got := lockOf(t, root); got != id1+"\n" {
		t.Fatalf("lock %q", got)
	}
}

func TestWinAcquireTakesOverAStaleLock(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))

	if err := jobdir.WinAcquire(ctx, p, root, id2, "$false"); err != nil {
		t.Fatal(err)
	}
	if got := lockOf(t, root); got != id2+"\n" {
		t.Fatalf("lock %q", got)
	}
}

func TestWinAcquireSeesTheLockAge(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))

	// Taken moments ago: alive while younger than a minute.
	err := jobdir.WinAcquire(ctx, p, root, id2, jobdir.WinLockAge+" -lt 60")

	var busy *jobdir.BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("err = %v", err)
	}
}

func TestWinReleaseDropsOnlyItsOwnLock(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))

	must(t, jobdir.WinRelease(ctx, p, root, id2))
	if got := lockOf(t, root); got != id1+"\n" {
		t.Fatalf("another job's release dropped the lock: %q", got)
	}
	must(t, jobdir.WinRelease(ctx, p, root, id1))
	if _, err := os.Stat(filepath.Join(root, "lock")); !os.IsNotExist(err) {
		t.Fatalf("lock still there: %v", err)
	}
}

func TestWinHoldingRunsOnlyWhileHeld(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))
	ran := filepath.Join(root, "ran")
	script := "[IO.File]::WriteAllText('" + ran + "', 'yes')"

	if err := jobdir.WinHolding(ctx, p, root, id2, script); !errors.Is(err, jobdir.ErrLockLost) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatal("the script ran without the lock")
	}
	must(t, jobdir.WinHolding(ctx, p, root, id1, script))
	if _, err := os.Stat(ran); err != nil {
		t.Fatal("the script did not run while the lock was held")
	}
}

func TestWinHoldingReportsTheScriptsFailure(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	must(t, jobdir.WinAcquire(ctx, p, root, id1, "$true"))

	err := jobdir.WinHolding(ctx, p, root, id1, "throw 'no task scheduler'")

	if err == nil || err.Error() != "exited 1: no task scheduler" {
		t.Fatalf("err = %v", err)
	}
}

func TestWinPruneKeepsTheNewestAndDropsOldBundles(t *testing.T) {
	p := pwshtest.New(t)
	root := t.TempDir()
	ids := []string{"20261127T100000Z-000001", "20261127T110000Z-000002", "20261127T120000Z-000003", "20261127T130000Z-000004"}
	for _, id := range append(ids, "notajob") {
		must(t, os.MkdirAll(filepath.Join(root, id), 0o700))
		for _, f := range []string{"job.age", "key.dpapi"} {
			must(t, os.WriteFile(filepath.Join(root, id, f), nil, 0o600))
		}
	}

	must(t, jobdir.WinPrune(ctx, p, root, ids[3], 3, "job.age", "key.dpapi"))

	var left []string
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if want := []string{ids[1], ids[2], ids[3], "notajob"}; !slices.Equal(left, want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	for _, id := range ids[1:3] {
		for _, f := range []string{"job.age", "key.dpapi"} {
			if _, err := os.Stat(filepath.Join(root, id, f)); !os.IsNotExist(err) {
				t.Fatalf("%s kept its %s", id, f)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, ids[3], "job.age")); err != nil {
		t.Fatal("the current job lost its bundle")
	}
}

func TestWinSecureScriptsParse(t *testing.T) {
	rec := &pwshtest.Recorder{}
	must(t, jobdir.WinSecure(ctx, rec, jobdir.WindowsBase))
	pwshtest.Parse(t, rec.Scripts[0])
	pwshtest.Parse(t, jobdir.WinScript(jobdir.WinSecureCheck(jobdir.WindowsBase)))
}

func TestWinUnsafeExitIsErrUnsafe(t *testing.T) {
	err := jobdir.WinUnsafeExit(jobdir.WindowsBase, ports.Output{ExitCode: 9, Stderr: `C:\ProgramData\nxgans is owned by S-1-5-21-1-2-3-1001, not by SYSTEM or Administrators` + "\r\n"})
	want := `C:\ProgramData\nxgans is not safe for jobs that run as SYSTEM: C:\ProgramData\nxgans is owned by S-1-5-21-1-2-3-1001, not by SYSTEM or Administrators; an administrator should check it and delete it`
	if !errors.Is(err, jobdir.ErrUnsafe) || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if err := jobdir.WinUnsafeExit(jobdir.WindowsBase, ports.Output{}); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
