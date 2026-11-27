//go:build !windows

package jobdir_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
)

var ctx = context.Background()

const (
	id1 = "20261127T130000Z-aaaaaa"
	id2 = "20261127T140000Z-bbbbbb"
)

func lockOf(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "lock"))
	if err != nil {
		return ""
	}
	return string(data)
}

func TestAcquireTakesAFreeLock(t *testing.T) {
	root := filepath.Join(t.TempDir(), "jobs")
	if err := jobdir.Acquire(ctx, local.New(), root, id1, "true"); err != nil {
		t.Fatal(err)
	}
	if got := lockOf(t, root); got != id1+"\n" {
		t.Fatalf("lock %q", got)
	}
	if info, _ := os.Stat(root); info.Mode().Perm() != 0o700 {
		t.Fatalf("jobs root mode %04o", info.Mode().Perm())
	}
}

func TestAcquireRefusesWhileTheHolderRuns(t *testing.T) {
	root := t.TempDir()
	jobdir.Acquire(ctx, local.New(), root, id1, "true")

	err := jobdir.Acquire(ctx, local.New(), root, id2, `[ "$holder" = `+id1+` ]`)

	var busy *jobdir.BusyError
	if !errors.As(err, &busy) || busy.Holder != id1 || err.Error() != "job "+id1+" is running (nxgans jobs status)" {
		t.Fatalf("err = %v", err)
	}
	if got := lockOf(t, root); got != id1+"\n" {
		t.Fatalf("lock %q", got)
	}
}

func TestAcquireTakesOverAStaleLock(t *testing.T) {
	root := t.TempDir()
	jobdir.Acquire(ctx, local.New(), root, id1, "true")
	if err := jobdir.Acquire(ctx, local.New(), root, id2, "false"); err != nil {
		t.Fatal(err)
	}
	if got := lockOf(t, root); got != id2+"\n" {
		t.Fatalf("lock %q", got)
	}
}

func TestAcquireRefusesAnInvalidID(t *testing.T) {
	if err := jobdir.Acquire(ctx, local.New(), t.TempDir(), "x; rm -rf /", "true"); err == nil {
		t.Fatal("accepted")
	}
}

// Launches racing for the same host: exactly one gets the lock.
func TestOnlyOneOfManyLaunchesGetsTheLock(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 12)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = jobdir.Acquire(ctx, local.New(), root, fmt.Sprintf("20261127T130000Z-%06x", i), "true")
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		var busy *jobdir.BusyError
		switch {
		case err == nil:
			won++
		case !errors.As(err, &busy):
			t.Fatalf("err = %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d launches got the lock", won)
	}
}

func TestReleaseOnlyByItsHolder(t *testing.T) {
	root := t.TempDir()
	jobdir.Acquire(ctx, local.New(), root, id1, "true")
	if err := jobdir.Release(ctx, local.New(), root, id2); err != nil {
		t.Fatal(err)
	}
	if lockOf(t, root) != id1+"\n" {
		t.Fatal("another job released the lock")
	}
	if err := jobdir.Release(ctx, local.New(), root, id1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the lock is still there")
	}
	if err := jobdir.Release(ctx, local.New(), root, id1); err != nil {
		t.Fatalf("releasing a free lock: %v", err)
	}
}

func TestPruneKeepsTheNewestJobsAndDropsLeftoverBundles(t *testing.T) {
	root := t.TempDir()
	var ids []string
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("202611%02dT120000Z-%06x", i+1, i)
		ids = append(ids, id)
		os.MkdirAll(filepath.Join(root, id), 0o700)
		os.WriteFile(filepath.Join(root, id, "bundle.age"), []byte("x"), 0o600)
		os.WriteFile(filepath.Join(root, id, jobdir.StatusFile), []byte("{}"), 0o600)
	}
	current := "20261201T000000Z-ffffff"
	os.MkdirAll(filepath.Join(root, current), 0o700)
	os.WriteFile(filepath.Join(root, current, "bundle.age"), []byte("x"), 0o600)
	os.MkdirAll(filepath.Join(root, "not-a-job"), 0o700)
	os.WriteFile(filepath.Join(root, "lock"), []byte(current+"\n"), 0o600)

	if err := jobdir.Prune(ctx, local.New(), root, current, 20, "bundle.age"); err != nil {
		t.Fatal(err)
	}

	entries, _ := os.ReadDir(root)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := append(append([]string{}, ids[6:]...), current, "lock", "not-a-job")
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Fatalf("left %v\nwant %v", left, want)
	}
	for _, id := range ids[6:] {
		if _, err := os.Stat(filepath.Join(root, id, "bundle.age")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: a leftover bundle is still there", id)
		}
		if _, err := os.Stat(filepath.Join(root, id, jobdir.StatusFile)); err != nil {
			t.Errorf("%s: its status was deleted", id)
		}
	}
	if _, err := os.Stat(filepath.Join(root, current, "bundle.age")); err != nil {
		t.Fatal("the current job's bundle was deleted")
	}
}

func TestPruneOfAMissingRootDoesNothing(t *testing.T) {
	if err := jobdir.Prune(ctx, local.New(), filepath.Join(t.TempDir(), "none"), "", 20, "bundle.age"); err != nil {
		t.Fatal(err)
	}
}
