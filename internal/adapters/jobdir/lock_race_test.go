//go:build !windows

package jobdir_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
)

// Probes of the independent verifier of T3, kept as regression tests.

func race(t *testing.T, root string, n int, alive string) (won int, errs []error) {
	var wg sync.WaitGroup
	errs = make([]error, n)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = jobdir.Acquire(ctx, local.New(), root, fmt.Sprintf("20261127T150000Z-%06x", i), alive)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		var busy *jobdir.BusyError
		if err == nil {
			won++
		} else if !errors.As(err, &busy) {
			t.Fatalf("err = %v", err)
		}
	}
	return
}

func TestOnlyOneLaunchWinsOnAFreshRoot(t *testing.T) {
	for r := 0; r < 5; r++ {
		root := filepath.Join(t.TempDir(), "a", "jobs")
		if won, _ := race(t, root, 40, "true"); won != 1 {
			t.Fatalf("round %d: %d won", r, won)
		}
	}
}

func TestOnlyOneLaunchTakesOverAStaleLock(t *testing.T) {
	for r := 0; r < 5; r++ {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, "lock"), []byte(id1+"\n"), 0o600)
		if won, _ := race(t, root, 30, `[ "$holder" != `+id1+` ]`); won != 1 {
			t.Fatalf("round %d: %d won", r, won)
		}
	}
}

func TestAcquireRacingReleaseNeverWinsWithoutTheLock(t *testing.T) {
	for r := 0; r < 30; r++ {
		root := t.TempDir()
		jobdir.Acquire(ctx, local.New(), root, id1, "true")
		var wg sync.WaitGroup
		var aerr, rerr error
		wg.Add(2)
		go func() { defer wg.Done(); aerr = jobdir.Acquire(ctx, local.New(), root, id2, "true") }()
		go func() { defer wg.Done(); rerr = jobdir.Release(ctx, local.New(), root, id1) }()
		wg.Wait()
		got := lockOf(t, root)
		if rerr != nil || (aerr == nil && got != id2+"\n") || (aerr != nil && got != "") {
			t.Fatalf("round %d: acquire=%v release=%v lock=%q", r, aerr, rerr, got)
		}
	}
}

func TestPruneWithAnOddRootTouchesOnlyJobs(t *testing.T) {
	root := filepath.Join(t.TempDir(), `we ird'$(touch PWNED)"x`)
	os.MkdirAll(root, 0o700)
	var ids []string
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("2026%02d01T120000Z-%06x", 1+i%12, i) // months repeat; ids unique by suffix
		id = fmt.Sprintf("20261127T12%02d00Z-%06x", i, i)
		ids = append(ids, id)
		os.MkdirAll(filepath.Join(root, id), 0o700)
		os.WriteFile(filepath.Join(root, id, "bundle.age"), []byte("x"), 0o600)
	}
	current := "20200101T000000Z-000001" // older than every other (clock skew)
	os.MkdirAll(filepath.Join(root, current), 0o700)
	os.WriteFile(filepath.Join(root, current, "bundle.age"), []byte("x"), 0o600)
	for _, n := range []string{"20261127T120000Z-ABCDEF", "20261127T120000Z-abcdef.bak", "x20261127T120000Z-abcdef", ".lock.guard", "lock", "notes"} {
		os.MkdirAll(filepath.Join(root, n), 0o700)
	}
	cwd, _ := os.Getwd()
	os.Chdir(filepath.Dir(root))
	defer os.Chdir(cwd)
	if err := jobdir.Prune(ctx, local.New(), root, current, 20, "bundle.age"); err != nil {
		t.Fatal(err)
	}
	if _, e := os.Stat(filepath.Join(filepath.Dir(root), "PWNED")); e == nil {
		t.Fatal("injected")
	}
	jobs := 0
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if jobdir.IsID(e.Name()) {
			jobs++
		}
	}
	if jobs != 20 {
		t.Fatalf("%d jobs left", jobs)
	}
	if _, err := os.Stat(filepath.Join(root, current, "bundle.age")); err != nil {
		t.Fatal("current deleted")
	}
	for _, id := range ids[11:] {
		if _, err := os.Stat(filepath.Join(root, id)); err != nil {
			t.Errorf("kept %s missing", id)
		}
	}
	for _, n := range []string{"20261127T120000Z-ABCDEF", "20261127T120000Z-abcdef.bak", "x20261127T120000Z-abcdef", "notes"} {
		if _, err := os.Stat(filepath.Join(root, n)); err != nil {
			t.Errorf("non-ID %s deleted", n)
		}
	}
}

func TestLockContentNeverRunsAsCode(t *testing.T) {
	cases := map[string]string{
		"subst":    "$(touch PWNED)",
		"backtick": "`touch PWNED`",
		"quote":    `"; touch PWNED; "`,
		"squote":   `'; touch PWNED; '`,
		"newline":  "x\ntouch PWNED\n",
		"long":     strings.Repeat("A", 100000),
		"glob":     "*",
		"dash":     "-rf",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			os.WriteFile(filepath.Join(root, "lock"), []byte(content), 0o600)
			units := filepath.Join(root, "units")
			os.Mkdir(units, 0o700)
			alive := `[ -e "` + units + `/nxgans-job-$holder" ]`
			cwd, _ := os.Getwd()
			os.Chdir(root)
			defer os.Chdir(cwd)
			err := jobdir.Acquire(ctx, local.New(), root, id2, alive)
			if _, e := os.Stat(filepath.Join(root, "PWNED")); e == nil {
				t.Fatal("injected")
			}
			if err != nil || lockOf(t, root) != id2+"\n" {
				t.Fatalf("err=%v lock=%q", err, lockOf(t, root))
			}
		})
	}
	// busy with a hostile holder that is alive: message shows the holder bytes
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "lock"), []byte("evil\n\x1b[31mred"), 0o600)
	err := jobdir.Acquire(ctx, local.New(), root, id2, "true")
	if err == nil || err.Error() != "job (unreadable ID) is running (nxgans jobs status)" {
		t.Fatalf("busy with a hostile holder: %q", err)
	}
}

func TestPruneIsNotFooledByANewlineInAName(t *testing.T) {
	root := t.TempDir()
	var ids []string
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("20261127T12%02d00Z-%06x", i, i)
		ids = append(ids, id)
		os.MkdirAll(filepath.Join(root, id), 0o700)
	}
	os.WriteFile(filepath.Join(root, "junk\n"+ids[2]), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(root, "junk\n"+ids[1]), []byte("x"), 0o600)
	err := jobdir.Prune(ctx, local.New(), root, "", 2, "bundle.age")
	entries, _ := os.ReadDir(root)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	slices.Sort(left)
	want := []string{ids[1], ids[2], "junk\n" + ids[1], "junk\n" + ids[2]}
	slices.Sort(want)
	if err != nil || !slices.Equal(left, want) {
		t.Fatalf("err=%v left=%q want %q", err, left, want)
	}
}
