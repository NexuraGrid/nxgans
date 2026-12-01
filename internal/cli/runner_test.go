package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// jobDir seals b into a new job directory and puts its key where a
// rootless runner looks for it. It returns the directory and the key path.
func jobDir(t *testing.T, b bundle.Bundle) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the key of a rootless Linux job lives in $XDG_RUNTIME_DIR")
	}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "20261127T130000Z-ab12cd")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, bundle.SealedFile), sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	keyPath := jobkey.LinuxPath(false, run, filepath.Base(dir))
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, keyPath
}

// gone fails unless path no longer exists.
func gone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s is still there (%v)", path, err)
	}
}

func runRunner(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), append([]string{"runner"}, args...), &out, &errOut, nil)
	return code, out.String(), errOut.String()
}

func job(resources ...ports.Resource) bundle.Bundle {
	return bundle.Bundle{Version: cli.VersionNumber(), Host: "web1", OS: runtime.GOOS, Resources: resources}
}

func TestRunnerAppliesTheBundleOnThisMachine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell script")
	}
	marker := filepath.Join(t.TempDir(), "ran")
	dir, keyPath := jobDir(t, job(modules.Command{Name: "touch", Run: "touch '" + marker + "'", Always: true}))

	code, out, errOut := runRunner(t, dir)

	if code != cli.ExitOK || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if out != "  ~ command[touch]: run (always)\nweb1: 1 change(s) applied\n" {
		t.Fatalf("out=%q", out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the command did not run: %v", err)
	}
	gone(t, keyPath)
	gone(t, filepath.Join(dir, bundle.SealedFile))
}

func TestRunnerReportsAFailedResourceAndExits1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell script")
	}
	dir, _ := jobDir(t, job(modules.Command{Name: "boom", Run: "echo broken >&2; exit 4", Always: true}))

	code, out, _ := runRunner(t, dir)

	if code != cli.ExitFailed || !strings.Contains(out, "  ! command[boom]: run (always): command exited 4: broken\n") || !strings.HasSuffix(out, "web1: 0 change(s) applied, 1 resource(s) failed\n") {
		t.Fatalf("code=%d out=%q", code, out)
	}
	gone(t, filepath.Join(dir, bundle.SealedFile))
}

func TestRunnerAppliesThroughTheLocalTransportInOrder(t *testing.T) {
	fake := porttest.NewFake().
		On("sh -c 'echo one'", ports.Output{}).
		On("sh -c 'echo two'", ports.Output{})
	defer cli.SetLocalTransport(fake)()
	dir, _ := jobDir(t, job(
		modules.Command{Name: "one", Run: "echo one", Always: true},
		modules.Command{Name: "two", Run: "echo two", Always: true},
	))

	code, out, _ := runRunner(t, dir)

	if code != cli.ExitOK || strings.Join(fake.Ran, "|") != "sh -c 'echo one'|sh -c 'echo two'" {
		t.Fatalf("code=%d ran=%v out=%q", code, fake.Ran, out)
	}
}

func TestRunnerWithoutAJobDirIsAUsageError(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"a", "b"}} {
		code, out, errOut := runRunner(t, args...)
		if code != cli.ExitUsage || out != "" || errOut != "usage: nxgans runner <job-dir>\n" {
			t.Fatalf("%q: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
}

func TestRunnerWithoutABundleIsAFileError(t *testing.T) {
	dir, keyPath := jobDir(t, job())
	os.Remove(filepath.Join(dir, bundle.SealedFile))
	code, _, errOut := runRunner(t, dir)
	if code != cli.ExitUsage || !strings.HasPrefix(errOut, "error: open ") || !strings.Contains(errOut, bundle.SealedFile) {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	gone(t, keyPath)
}

// The key is deleted before the job does anything: a command of the job
// already finds it gone.
func TestRunnerDeletesTheKeyBeforeTheJobRuns(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "probe")
	b := job()
	dir, keyPath := jobDir(t, b)
	b.Resources = []ports.Resource{modules.Command{Name: "probe", Run: "if [ -e '" + keyPath + "' ]; then echo present; else echo gone; fi > '" + probe + "'", Always: true}}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, bundle.SealedFile), sealed, 0o600)
	os.WriteFile(keyPath, []byte(key), 0o600)

	code, out, errOut := runRunner(t, dir)

	got, _ := os.ReadFile(probe)
	if code != cli.ExitOK || string(got) != "gone\n" {
		t.Fatalf("code=%d probe=%q out=%q err=%q", code, got, out, errOut)
	}
}

// After a restart the key (in RAM) is gone: the job cannot run, is
// reported as interrupted, and its sealed bundle is deleted.
func TestRunnerWithoutItsKeyIsInterrupted(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	dir, keyPath := jobDir(t, job(modules.Command{Name: "x", Run: "true", Always: true}))
	os.Remove(keyPath)

	code, out, errOut := runRunner(t, dir)

	if code != cli.ExitFailed || out != "" || !strings.Contains(errOut, "the job key is gone") || len(fake.Ran) != 0 {
		t.Fatalf("code=%d out=%q err=%q ran=%v", code, out, errOut, fake.Ran)
	}
	gone(t, filepath.Join(dir, bundle.SealedFile))
	if st := status(t, dir); st.State != jobdir.Interrupted || !strings.Contains(st.Reason, "the job key is gone") || st.Finished == nil {
		t.Fatalf("status %+v", st)
	}
}

func TestRunnerWithAnotherJobsKeyDeletesTheBundle(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	dir, keyPath := jobDir(t, job(modules.Command{Name: "x", Run: "true", Always: true}))
	_, other, _ := bundle.Seal(job())
	os.WriteFile(keyPath, []byte(other), 0o600)

	code, _, errOut := runRunner(t, dir)

	if code != cli.ExitUsage || !strings.HasPrefix(errOut, "error: bundle: cannot decrypt: ") || len(fake.Ran) != 0 {
		t.Fatalf("code=%d err=%q ran=%v", code, errOut, fake.Ran)
	}
	gone(t, keyPath)
	gone(t, filepath.Join(dir, bundle.SealedFile))
}

// Only a sealed bundle is read: a plain one left in the job directory is
// never applied.
func TestRunnerIgnoresAPlainBundle(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	dir, _ := jobDir(t, job())
	plain, _ := bundle.Encode(job(modules.Command{Name: "x", Run: "true", Always: true}))
	os.WriteFile(filepath.Join(dir, "bundle.json"), plain, 0o600)
	os.Remove(filepath.Join(dir, bundle.SealedFile))

	code, _, _ := runRunner(t, dir)

	if code != cli.ExitUsage || len(fake.Ran) != 0 {
		t.Fatalf("code=%d ran=%v", code, fake.Ran)
	}
}

// The job's commands carry the secret, but the runner prints what apply
// prints without -v: summaries, never commands or contents.
func TestRunnerNeverPrintsTheSecretsOfTheBundle(t *testing.T) {
	out := filepath.Join(t.TempDir(), "secret")
	dir, _ := jobDir(t, job(modules.Command{Name: "write", Run: "printf %s hunter2-secret > '" + out + "'", Always: true}))

	code, stdout, stderr := runRunner(t, dir)

	if got, _ := os.ReadFile(out); code != cli.ExitOK || string(got) != "hunter2-secret" {
		t.Fatalf("the job did not run: code=%d file=%q out=%q err=%q", code, got, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, "hunter2-secret") {
		t.Fatalf("a secret was printed: %q %q", stdout, stderr)
	}
}

func TestRunnerRefusesABundleOfAnotherVersion(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	b := job(modules.Command{Name: "x", Run: "true", Always: true})
	b.Version = "v0.0.1-other"
	dir, _ := jobDir(t, b)
	code, _, errOut := runRunner(t, dir)
	want := "error: bundle was made by nxgans v0.0.1-other, this is nxgans " + cli.VersionNumber() + "\n"
	if code != cli.ExitUsage || errOut != want || len(fake.Ran) != 0 {
		t.Fatalf("code=%d err=%q ran=%v", code, errOut, fake.Ran)
	}
}

func TestRunnerRefusesABundleForAnotherOS(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	b := job(modules.Command{Name: "x", Run: "true", Always: true})
	b.OS = "plan9"
	dir, _ := jobDir(t, b)
	code, _, errOut := runRunner(t, dir)
	if code != cli.ExitUsage || errOut != "error: the job of web1 is for plan9, this runner runs on "+runtime.GOOS+"\n" || len(fake.Ran) != 0 {
		t.Fatalf("code=%d err=%q ran=%v", code, errOut, fake.Ran)
	}
}

func TestRunnerIsNotListedInTheUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), nil, &out, &errOut, nil)
	// The hidden command, not the --runner-binary flag of apply --detach.
	usage := out.String() + errOut.String()
	if code != cli.ExitUsage || strings.Contains(usage, "nxgans runner") || strings.Contains(usage, "\n  runner ") {
		t.Fatalf("code=%d usage=%q", code, errOut.String())
	}
}

// sealRaw seals plain as it is, to make bundles Seal would never write.
func sealRaw(t *testing.T, plain []byte) ([]byte, string) {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := agecrypt.Encrypt(plain, []string{id.Recipient().String()})
	if err != nil {
		t.Fatal(err)
	}
	return sealed, id.String()
}

// Every refusal after the job directory is known runs nothing, prints
// neither the secret nor the key, and deletes the sealed bundle.
func TestRunnerDeletesTheBundleOnEveryRefusal(t *testing.T) {
	const secret = "Pr0be-SECRET-value-123"
	res := modules.EnvFile{Path: "/nonexistent/x/.env", Set: map[string]string{"K": secret}}
	put := func(dir, keyPath string, sealed []byte, key string) {
		os.WriteFile(filepath.Join(dir, bundle.SealedFile), sealed, 0o600)
		os.WriteFile(keyPath, []byte(key), 0o600)
	}
	raw := func(spec string) func(dir, k string) {
		return func(dir, k string) {
			sealed, key := sealRaw(t, []byte(`{"format":1,"version":"`+cli.VersionNumber()+`","resources":[{"kind":"envfile","spec":`+spec+`}]}`))
			put(dir, k, sealed, key)
		}
	}
	cases := map[string]func(dir, keyPath string){
		"invalid key":   func(_, k string) { os.WriteFile(k, []byte("garbage "+secret), 0o600) },
		"key mode 0644": func(_, k string) { os.Chmod(k, 0o644) },
		"key symlink": func(_, k string) {
			data, _ := os.ReadFile(k)
			real := filepath.Join(filepath.Dir(k), "real")
			os.WriteFile(real, data, 0o600)
			os.Remove(k)
			os.Symlink(real, k)
		},
		"unknown field": raw(`{"Path":"x","Set":{"K":"` + secret + `"},"Bogus":"` + secret + `"}`),
		"type error":    raw(`{"Path":"x","Set":{"K":"` + secret + `"},"Windows":"` + secret + `"}`),
		"not JSON": func(dir, k string) {
			sealed, key := sealRaw(t, []byte(secret+" not json"))
			put(dir, k, sealed, key)
		},
		"another OS": func(dir, k string) {
			b := job(res)
			b.OS = "plan9"
			sealed, key, _ := bundle.Seal(b)
			put(dir, k, sealed, key)
		},
		"another version": func(dir, k string) {
			b := job(res)
			b.Version = "v0.0.1-other"
			sealed, key, _ := bundle.Seal(b)
			put(dir, k, sealed, key)
		},
		"truncated bundle": func(dir, _ string) {
			p := filepath.Join(dir, bundle.SealedFile)
			data, _ := os.ReadFile(p)
			os.WriteFile(p, data[:len(data)/2], 0o600)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			fake := porttest.NewFake()
			defer cli.SetLocalTransport(fake)()
			dir, keyPath := jobDir(t, job(res))
			setup(dir, keyPath)

			code, out, errOut := runRunner(t, dir)

			if code != cli.ExitUsage || out != "" || len(fake.Ran) != 0 {
				t.Fatalf("code=%d out=%q err=%q ran=%v", code, out, errOut, fake.Ran)
			}
			if strings.Contains(errOut, secret) || strings.Contains(errOut, "AGE-SECRET-KEY") {
				t.Fatalf("a secret was printed: %q", errOut)
			}
			gone(t, filepath.Join(dir, bundle.SealedFile))
			gone(t, keyPath)
		})
	}
}

// status reads the job's status.json.
func status(t *testing.T, dir string) jobdir.Status {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, jobdir.StatusFile))
	if err != nil {
		t.Fatal(err)
	}
	var st jobdir.Status
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRunnerKeepsTheJobStateInItsDirectory(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	dir, _ := jobDir(t, job(
		modules.Command{Name: "touch", Run: "touch '" + marker + "'", Always: true},
		modules.Command{Name: "boom", Run: "exit 4", Always: true},
		modules.Command{Name: "idle", Run: "true", OnChange: []string{"group[none]"}},
	))
	defer cli.SetClock(func() time.Time { return time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC) })()

	code, out, _ := runRunner(t, dir)

	if code != cli.ExitFailed {
		t.Fatalf("code=%d out=%q", code, out)
	}
	st := status(t, dir)
	if st.State != jobdir.Failed || st.Reason != "" || st.Host != "web1" || st.Version != cli.VersionNumber() || st.Changed != 1 || st.Failures != 1 || st.Same != 1 || st.Started.IsZero() || st.Finished == nil {
		t.Fatalf("status %+v", st)
	}
	log, _ := os.ReadFile(filepath.Join(dir, jobdir.LogFile))
	if string(log) != out {
		t.Fatalf("log %q, printed %q", log, out)
	}
	var report []jobdir.Entry
	data, _ := os.ReadFile(filepath.Join(dir, jobdir.ReportFile))
	if err := json.Unmarshal(data, &report); err != nil || len(report) != 3 || report[0].Resource != "command[touch]" || !report[0].Applied || report[1].Error == "" {
		t.Fatalf("report %s (%v)", data, err)
	}
}

func TestRunnerReportsSuccess(t *testing.T) {
	dir, _ := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
	if code, _, _ := runRunner(t, dir); code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	if st := status(t, dir); st.State != jobdir.Succeeded || st.Changed != 1 {
		t.Fatalf("status %+v", st)
	}
}

// The sealed bundle is deleted once it is opened: the job's own commands
// already find it gone.
func TestRunnerDeletesTheBundleBeforeTheJobRuns(t *testing.T) {
	probe := filepath.Join(t.TempDir(), "probe")
	b := job()
	dir, keyPath := jobDir(t, b)
	sealedPath := filepath.Join(dir, bundle.SealedFile)
	b.Resources = []ports.Resource{modules.Command{Name: "probe", Run: "if [ -e '" + sealedPath + "' ]; then echo present; else echo gone; fi > '" + probe + "'", Always: true}}
	sealed, key, _ := bundle.Seal(b)
	os.WriteFile(sealedPath, sealed, 0o600)
	os.WriteFile(keyPath, []byte(key), 0o600)

	runRunner(t, dir)

	if got, _ := os.ReadFile(probe); string(got) != "gone\n" {
		t.Fatalf("probe %q", got)
	}
}

func TestRunnerRefusalIsAFailedJobWithItsReason(t *testing.T) {
	b := job(modules.Command{Name: "x", Run: "true", Always: true})
	b.OS = "plan9"
	dir, _ := jobDir(t, b)
	runRunner(t, dir)
	if st := status(t, dir); st.State != jobdir.Failed || st.Reason != "the job of web1 is for plan9, this runner runs on "+runtime.GOOS {
		t.Fatalf("status %+v", st)
	}
}

func TestRunnerStopsAtItsTimeLimit(t *testing.T) {
	b := job(modules.Command{Name: "slow", Run: "sleep 10", Always: true})
	b.Timeout = 300 * time.Millisecond
	dir, _ := jobDir(t, b)
	start := time.Now()

	code, _, _ := runRunner(t, dir)

	if code != cli.ExitFailed || time.Since(start) > 5*time.Second {
		t.Fatalf("code=%d after %s", code, time.Since(start))
	}
	if st := status(t, dir); st.State != jobdir.Timeout || st.Reason != "the time limit of 300ms ran out" {
		t.Fatalf("status %+v", st)
	}
}

// SIGTERM is what systemd sends when it stops the job and what nxgans jobs
// cancel will send: the runner ends the job as cancelled and still cleans up.
func TestRunnerStopsOnSIGTERMAsCancelled(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "after")
	dir, _ := jobDir(t, job(
		// The runner is this test process; $PPID would be the shell the
		// command module starts, which dash (unlike bash) keeps.
		modules.Command{Name: "term", Run: fmt.Sprintf("kill -TERM %d; sleep 10", os.Getpid()), Always: true},
		modules.Command{Name: "after", Run: "touch '" + marker + "'", Always: true},
	))
	start := time.Now()

	code, _, _ := runRunner(t, dir)

	if code != cli.ExitFailed || time.Since(start) > 5*time.Second {
		t.Fatalf("code=%d after %s", code, time.Since(start))
	}
	if st := status(t, dir); st.State != jobdir.Failed || st.Reason != jobdir.ReasonCancelled {
		t.Fatalf("status %+v", st)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a resource ran after the job was cancelled")
	}
}

// On Windows nxgans jobs cancel leaves a cancel file in the job directory:
// the runner ends the job as cancelled and still cleans up, as on SIGTERM.
func TestRunnerStopsOnTheCancelFileAsCancelled(t *testing.T) {
	defer cli.WatchCancelFile(20 * time.Millisecond)()
	marker := filepath.Join(t.TempDir(), "after")
	var dir string
	dir, _ = jobDir(t, job(
		modules.Command{Name: "cancel", Run: "touch \"$NXGANS_TEST_JOB/cancel\"; sleep 10", Always: true},
		modules.Command{Name: "after", Run: "touch '" + marker + "'", Always: true},
	))
	t.Setenv("NXGANS_TEST_JOB", dir)
	lock := filepath.Join(filepath.Dir(dir), "lock")
	os.WriteFile(lock, []byte(filepath.Base(dir)+"\n"), 0o600)
	start := time.Now()

	code, _, _ := runRunner(t, dir)

	if code != cli.ExitFailed || time.Since(start) > 5*time.Second {
		t.Fatalf("code=%d after %s", code, time.Since(start))
	}
	if st := status(t, dir); st.State != jobdir.Failed || st.Reason != jobdir.ReasonCancelled {
		t.Fatalf("status %+v", st)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a resource ran after the job was cancelled")
	}
	gone(t, filepath.Join(dir, bundle.SealedFile))
	gone(t, filepath.Join(dir, jobdir.CancelFile))
	gone(t, lock)
}

// Without the watch (Linux) a cancel file means nothing.
func TestRunnerIgnoresTheCancelFileOnLinux(t *testing.T) {
	dir, _ := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
	os.WriteFile(filepath.Join(dir, jobdir.CancelFile), nil, 0o600)

	if code, _, _ := runRunner(t, dir); code != cli.ExitOK {
		t.Fatalf("code=%d", code)
	}
	if st := status(t, dir); st.State != jobdir.Succeeded {
		t.Fatalf("status %+v", st)
	}
}

// The jobs lock (in the jobs root, the parent of the job directory) is
// released when the job ends, also when it cannot start.
func TestRunnerReleasesTheJobsLock(t *testing.T) {
	for name, gone := range map[string]bool{"ran": false, "no key": true} {
		t.Run(name, func(t *testing.T) {
			dir, keyPath := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
			if gone {
				os.Remove(keyPath)
			}
			lock := filepath.Join(filepath.Dir(dir), "lock")
			os.WriteFile(lock, []byte(filepath.Base(dir)+"\n"), 0o600)

			runRunner(t, dir)

			if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the lock is still there")
			}
		})
	}
}

func TestRunnerLeavesTheLockOfAnotherJob(t *testing.T) {
	dir, _ := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
	lock := filepath.Join(filepath.Dir(dir), "lock")
	os.WriteFile(lock, []byte("20261127T120000Z-000000\n"), 0o600)
	runRunner(t, dir)
	if data, _ := os.ReadFile(lock); string(data) != "20261127T120000Z-000000\n" {
		t.Fatalf("lock %q", data)
	}
}

func TestRunnerWithACorruptStatusStillCleansUp(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "garbage": "{not json", "wrongtype": `{"started":"x"}`} {
		t.Run(name, func(t *testing.T) {
			dir, keyPath := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
			os.WriteFile(filepath.Join(dir, jobdir.StatusFile), []byte(content), 0o600)
			lock := filepath.Join(filepath.Dir(dir), "lock")
			os.WriteFile(lock, []byte(filepath.Base(dir)+"\n"), 0o600)
			code, out, errOut := runRunner(t, dir)
			if code != cli.ExitOK || !strings.Contains(errOut, "warning: job status") {
				t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
			}
			if st := status(t, dir); st.State != jobdir.Succeeded {
				t.Fatalf("status %+v", st)
			}
			for _, p := range []string{keyPath, filepath.Join(dir, bundle.SealedFile), lock} {
				if _, err := os.Lstat(p); err == nil {
					t.Errorf("still there: %s", filepath.Base(p))
				}
			}
		})
	}
}

func TestRunnerKeepsTheLaunchedStatusAndPrivateFiles(t *testing.T) {
	dir, _ := jobDir(t, job(modules.Command{Name: "ok", Run: "true", Always: true}))
	os.WriteFile(filepath.Join(dir, jobdir.StatusFile), []byte(`{"id":"x","started":"2026-01-01T00:00:00Z","future":{"a":1}}`), 0o600)
	code, _, errOut := runRunner(t, dir)
	st := status(t, dir)
	if code != 0 || st.Started.Year() != 2026 || st.Started.Month() != 1 {
		t.Fatalf("code=%d err=%q st=%+v", code, errOut, st)
	}
	// modes and no temp files
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		info, _ := e.Info()
		if strings.HasPrefix(e.Name(), ".") {
			t.Errorf("temp left: %s", e.Name())
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("mode %s %04o", e.Name(), info.Mode().Perm())
		}
	}
}

func TestRunnerNeverWritesSecretsIntoTheJobState(t *testing.T) {
	target := filepath.Join(t.TempDir(), "f")
	dir, _ := jobDir(t, job(
		modules.Command{Name: "c", Run: "echo SECRETCMD >/dev/null; exit 3", Always: true},
		modules.Template{Path: target, Content: []byte("SECRETCONTENT\n"), Mode: "0600", Source: "t.tmpl"},
	))
	code, out, errOut := runRunner(t, dir)
	for _, f := range []string{jobdir.StatusFile, jobdir.LogFile, jobdir.ReportFile} {
		data, _ := os.ReadFile(filepath.Join(dir, f))
		if strings.Contains(string(data), "SECRET") {
			t.Errorf("%s holds a secret: %s", f, data)
		}
	}
	if strings.Contains(out+errOut, "SECRET") {
		t.Errorf("output holds a secret: %q %q", out, errOut)
	}
	if code != cli.ExitFailed {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

// A job whose every resource went through succeeded, even when its time ran
// out before the runner wrote its end.
func TestRunnerReportsADoneJobAsSucceededAfterItsLimit(t *testing.T) {
	b := job(modules.Command{Name: "late", Run: "sleep 0.3", Always: true})
	b.Timeout = 200 * time.Millisecond
	dir, _ := jobDir(t, b)
	defer cli.SetLocalTransport(slowEnd{})()

	code, _, _ := runRunner(t, dir)

	if st := status(t, dir); code != cli.ExitOK || st.State != jobdir.Succeeded || st.Reason != "" {
		t.Fatalf("code=%d status %+v", code, st)
	}
}

// slowEnd runs every command successfully but only returns once the job's
// time limit has passed, ignoring the context.
type slowEnd struct{}

func (slowEnd) Run(ctx context.Context, cmd string) (ports.Output, error) {
	time.Sleep(300 * time.Millisecond)
	return ports.Output{}, nil
}
func (s slowEnd) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return s.Run(ctx, cmd)
}
func (slowEnd) Close() error { return nil }
