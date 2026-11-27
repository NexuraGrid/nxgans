package cli_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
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
	dir := filepath.Join(t.TempDir(), "20261127T130000Z-ab12")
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

// After a restart the key (in RAM) is gone: the job cannot run, and its
// sealed bundle is deleted.
func TestRunnerWithoutItsKeyDeletesTheBundle(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	dir, keyPath := jobDir(t, job(modules.Command{Name: "x", Run: "true", Always: true}))
	os.Remove(keyPath)

	code, out, errOut := runRunner(t, dir)

	if code != cli.ExitUsage || out != "" || !strings.Contains(errOut, "the job key is gone") || len(fake.Ran) != 0 {
		t.Fatalf("code=%d out=%q err=%q ran=%v", code, out, errOut, fake.Ran)
	}
	gone(t, filepath.Join(dir, bundle.SealedFile))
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
	if code != cli.ExitUsage || strings.Contains(out.String()+errOut.String(), "runner") {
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
