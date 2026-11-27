package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// jobDir writes b as the bundle of a new job directory.
func jobDir(t *testing.T, b bundle.Bundle) string {
	t.Helper()
	data, err := bundle.Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, cli.BundleFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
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
	dir := jobDir(t, job(modules.Command{Name: "touch", Run: "touch '" + marker + "'", Always: true}))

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
}

func TestRunnerReportsAFailedResourceAndExits1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a POSIX shell script")
	}
	dir := jobDir(t, job(modules.Command{Name: "boom", Run: "echo broken >&2; exit 4", Always: true}))

	code, out, _ := runRunner(t, dir)

	if code != cli.ExitFailed || !strings.Contains(out, "  ! command[boom]: run (always): command exited 4: broken\n") || !strings.HasSuffix(out, "web1: 0 change(s) applied, 1 resource(s) failed\n") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestRunnerAppliesThroughTheLocalTransportInOrder(t *testing.T) {
	fake := porttest.NewFake().
		On("sh -c 'echo one'", ports.Output{}).
		On("sh -c 'echo two'", ports.Output{})
	defer cli.SetLocalTransport(fake)()
	dir := jobDir(t, job(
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
	code, _, errOut := runRunner(t, t.TempDir())
	if code != cli.ExitUsage || !strings.HasPrefix(errOut, "error: open ") || !strings.Contains(errOut, cli.BundleFile) {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestRunnerRefusesABundleOfAnotherVersion(t *testing.T) {
	fake := porttest.NewFake()
	defer cli.SetLocalTransport(fake)()
	b := job(modules.Command{Name: "x", Run: "true", Always: true})
	b.Version = "v0.0.1-other"
	code, _, errOut := runRunner(t, jobDir(t, b))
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
	code, _, errOut := runRunner(t, jobDir(t, b))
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
