package launcher_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh/pwshtest"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// The Windows launcher is checked here through the scripts it sends: their
// order, what goes over stdin, how answers are read, and that each one is
// valid PowerShell (with a local pwsh). Scheduled Tasks, DPAPI and ACLs
// themselves need a Windows host (see docs/windows.md, service mode).

var winCtx = context.Background()

const (
	winRunner = `C:\ProgramData\nxgans\bin\v1.5.0\nxgans.exe`
	winSecret = "s3cret-token-value"
	winOther  = "20261127T120000Z-cccccc"
)

var winNow = time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)

func winBundle() bundle.Bundle {
	return bundle.Bundle{Version: "v1.5.0", Host: "win1", OS: "windows", Timeout: time.Hour,
		Resources: []ports.Resource{modules.Command{Name: "deploy", Run: "echo " + winSecret, Always: true}}}
}

var winTarget = launcher.Target{Host: "win1", Windows: true, Root: true, User: `WIN1\admin`}

func parseAll(t *testing.T, scripts []string) {
	t.Helper()
	for _, s := range scripts {
		pwshtest.Parse(t, s)
	}
}

func TestWinProbeAcceptsAnAdministrator(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output { return ports.Output{Stdout: "user=WIN1\\admin\r\nok=yes\r\n"} }}

	tg, err := launcher.WinProbe(winCtx, rec, "win1")

	if err != nil || tg != winTarget || tg.JobsRoot() != `C:\ProgramData\nxgans\jobs` {
		t.Fatalf("%+v %v", tg, err)
	}
	parseAll(t, rec.Scripts)
}

func TestWinProbeRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		out  ports.Output
		want string
	}{
		"not an administrator": {ports.Output{Stdout: "user=WIN1\\deploy\r\nrefuse=admin\r\n"},
			`service mode on win1 needs an administrator: WIN1\deploy is not one (or its session is not elevated)`},
		"no ScheduledTasks module": {ports.Output{Stdout: "user=WIN1\\admin\r\nrefuse=tasks\r\n"},
			"service mode is not supported on win1: no ScheduledTasks module (Windows 8 or Server 2012 and later have it)"},
		"an unsafe directory": {ports.Output{Stdout: "user=WIN1\\admin\r\n", ExitCode: 9, Stderr: `C:\ProgramData\nxgans is owned by S-1-5-21-1-2-3-1001, not by SYSTEM or Administrators`},
			`service mode is not supported on win1: C:\ProgramData\nxgans is not safe for jobs that run as SYSTEM: C:\ProgramData\nxgans is owned by S-1-5-21-1-2-3-1001, not by SYSTEM or Administrators; an administrator should check it and delete it`},
	} {
		rec := &pwshtest.Recorder{Answer: func(string) ports.Output { return tc.out }}
		_, err := launcher.WinProbe(winCtx, rec, "win1")
		var refusedErr *launcher.RefusedError
		if !errors.As(err, &refusedErr) || err.Error() != tc.want {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output { return ports.Output{ExitCode: 1, Stderr: "Access is denied."} }}
	_, err := launcher.WinProbe(winCtx, rec, "win1")
	var refusedErr *launcher.RefusedError
	if errors.As(err, &refusedErr) || err == nil || err.Error() != "win1: check service mode: exited 1: Access is denied." {
		t.Fatalf("a failed check is not a refusal: %v", err)
	}
}

// winSteps names the scripts of a Windows launch by what they do.
func winStep(cmd string) string {
	switch {
	case strings.Contains(cmd, "function NxSecureDir"):
		return "secure"
	case strings.Contains(cmd, "Register-ScheduledTask"):
		return "start"
	case strings.Contains(cmd, "LastTaskResult"):
		return "await"
	case strings.Contains(cmd, "Unregister-ScheduledTask") && strings.Contains(cmd, "Remove-Item"):
		return "rollback"
	case strings.Contains(cmd, "Unregister-ScheduledTask"):
		return "forget ended"
	case strings.Contains(cmd, "ProtectedData"):
		return "key"
	case strings.Contains(cmd, "OpenStandardInput"):
		return "bundle"
	case strings.Contains(cmd, ".lock.guard") && strings.Contains(cmd, "Remove-Item -LiteralPath $lock"):
		return "release"
	case strings.Contains(cmd, ".lock.guard"):
		return "lock"
	case strings.Contains(cmd, "Sort-Object -Descending"):
		return "prune"
	}
	return "?"
}

func steps(rec *pwshtest.Recorder) []string {
	var s []string
	for _, cmd := range rec.Scripts {
		s = append(s, winStep(cmd))
	}
	return s
}

func TestWinLaunchWritesTheJobAndStartsItsTask(t *testing.T) {
	rec := &pwshtest.Recorder{}

	job, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow)

	if err != nil || !jobdir.IsID(job.ID) || job.Dir != `C:\ProgramData\nxgans\jobs\`+job.ID || job.Unit != "nxgans-job-"+job.ID {
		t.Fatalf("%+v %v", job, err)
	}
	if got := strings.Join(steps(rec), " "); got != "secure lock prune forget ended bundle key start await" {
		t.Fatalf("steps: %s", got)
	}
	for _, f := range []string{bundle.SealedFile, jobkey.WindowsFile, jobdir.CancelFile} {
		if !strings.Contains(rec.Scripts[2], b64(f)) {
			t.Fatalf("prune does not delete %s of old jobs", f)
		}
	}
	sealed, key := rec.Stdins[4], string(rec.Stdins[5])
	b, err := bundle.Open(sealed, key, "v1.5.0")
	if err != nil || b.Host != "win1" || b.OS != "windows" {
		t.Fatalf("the bundle sent does not open with the key sent: %+v %v", b, err)
	}
	for i, s := range rec.Scripts {
		if strings.Contains(s, winSecret) || strings.Contains(s, key) || strings.Contains(string(rec.Stdins[i]), winSecret) {
			t.Fatalf("script %d carries a secret or the key in the clear", i)
		}
	}
	if !strings.Contains(rec.Scripts[5], "[Security.Cryptography.DataProtectionScope]::LocalMachine") || !strings.Contains(rec.Scripts[5], "'CreateNew'") ||
		!strings.Contains(rec.Scripts[5], b64(`C:\ProgramData\nxgans\jobs\`+job.ID+`\`+jobkey.WindowsFile)) {
		t.Fatalf("key script:\n%s", rec.Scripts[5])
	}
	startScript := rec.Scripts[6]
	for _, want := range []string{"-UserId 'SYSTEM'", "-LogonType ServiceAccount", "-RunLevel Highest", "New-TimeSpan -Seconds 3720", "-TaskPath '\\nxgans\\'",
		b64(winRunner), b64(`runner "C:\ProgramData\nxgans\jobs\` + job.ID + `"`), "Start-ScheduledTask"} {
		if !strings.Contains(startScript, want) {
			t.Fatalf("start script lacks %q:\n%s", want, startScript)
		}
	}
	parseAll(t, rec.Scripts)
}

func TestWinLaunchUndoesWhatItWroteWhenTheTaskDoesNotStart(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(cmd string) ports.Output {
		if winStep(cmd) == "await" {
			return ports.Output{ExitCode: 1, Stderr: "the runner did not start (result 0x80070002)"}
		}
		return ports.Output{}
	}}

	_, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow)

	if err == nil || err.Error() != "win1: start the job: exited 1: the runner did not start (result 0x80070002)" {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(steps(rec), " "); got != "secure lock prune forget ended bundle key start await rollback release" {
		t.Fatalf("steps: %s", got)
	}
	parseAll(t, rec.Scripts)
}

// A job that already ran (its task ended and deleted itself, but the
// launcher lost the answer) owns its directory and lock: rollback leaves them.
func TestWinRollbackLeavesAJobThatRan(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(cmd string) ports.Output {
		switch winStep(cmd) {
		case "start":
			return ports.Output{ExitCode: 1, Stderr: "connection lost"}
		case "rollback":
			return ports.Output{ExitCode: 3}
		}
		return ports.Output{}
	}}

	if _, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow); err == nil {
		t.Fatal("no error")
	}
	if got := strings.Join(steps(rec), " "); got != "secure lock prune forget ended bundle key start rollback" {
		t.Fatalf("steps: %s", got)
	}
	rollback := rec.Scripts[len(rec.Scripts)-1]
	// Two ways out before anything is deleted: the task runs, or the job's
	// status.json is there (its path is base64 in the script).
	if strings.Count(rollback, "{ exit 3 }") != 2 || strings.Index(rollback, "Test-Path") > strings.Index(rollback, "Remove-Item") {
		t.Fatalf("rollback does not look for the job's status first:\n%s", rollback)
	}
}

func TestWinReadersRefuseOrIgnoreAnUnsafeBase(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output {
		return ports.Output{ExitCode: 9, Stderr: `C:\ProgramData\nxgans inherits its permissions`}
	}}
	if _, err := launcher.WinJobs(winCtx, rec); !errors.Is(err, jobdir.ErrUnsafe) {
		t.Fatalf("jobs: %v", err)
	}
	if _, err := launcher.WinLog(winCtx, rec, winOther); !errors.Is(err, jobdir.ErrUnsafe) {
		t.Fatalf("log: %v", err)
	}
	if err := launcher.WinCancel(winCtx, rec, winOther); !errors.Is(err, jobdir.ErrUnsafe) {
		t.Fatalf("cancel: %v", err)
	}
	// A planted lock under an unsafe base blocks nobody.
	if holder, err := launcher.WinRunning(winCtx, rec); err != nil || holder != "" {
		t.Fatalf("running: %q %v", holder, err)
	}
	for _, s := range rec.Scripts {
		if !strings.Contains(s, "NxSecureDir") {
			t.Fatalf("a reader does not check the base:\n%s", s)
		}
	}
	parseAll(t, rec.Scripts)
}

func TestWinLaunchRefusesAnUnsafeBaseBeforeTakingTheLock(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output {
		return ports.Output{ExitCode: 9, Stderr: `C:\ProgramData\nxgans is not a plain directory`}
	}}

	_, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow)

	if !errors.Is(err, jobdir.ErrUnsafe) || len(rec.Scripts) != 1 {
		t.Fatalf("err = %v after %d scripts", err, len(rec.Scripts))
	}
}

func TestWinLaunchRefusesWhileAJobRuns(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(cmd string) ports.Output {
		if winStep(cmd) == "lock" {
			return ports.Output{ExitCode: 3, Stdout: winOther}
		}
		return ports.Output{}
	}}

	_, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow)

	var busy *jobdir.BusyError
	if !errors.As(err, &busy) || err.Error() != "win1: job "+winOther+" is running (nxgans jobs status)" {
		t.Fatalf("err = %v", err)
	}
	if got := strings.Join(steps(rec), " "); got != "secure lock" {
		t.Fatalf("steps: %s (nothing may be written or undone without the lock)", got)
	}
}

func TestWinLaunchChecksItsInputs(t *testing.T) {
	linux := winBundle()
	linux.OS = "linux"
	for name, tc := range map[string]struct {
		runner string
		b      bundle.Bundle
		want   string
	}{
		"a Linux job":            {winRunner, linux, "win1: the job is for linux, not windows"},
		"a relative runner":      {`nxgans.exe`, winBundle(), `win1: the runner binary must be an absolute Windows path, got "nxgans.exe"`},
		"a runner with a quote":  {`C:\a"b\nxgans.exe`, winBundle(), `win1: the runner binary must be an absolute Windows path, got "C:\\a\"b\\nxgans.exe"`},
		"a POSIX path as runner": {"/opt/nxgans/bin/nxgans", winBundle(), `win1: the runner binary must be an absolute Windows path, got "/opt/nxgans/bin/nxgans"`},
	} {
		rec := &pwshtest.Recorder{}
		_, err := launcher.Launch(winCtx, rec, winTarget, tc.runner, tc.b, winNow)
		if err == nil || err.Error() != tc.want || len(rec.Scripts) != 0 {
			t.Fatalf("%s: err = %v after %d scripts", name, err, len(rec.Scripts))
		}
	}
}

func TestWinJobsReadsTheRecords(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output {
		return ports.Output{Stdout: "\x1e20261127T120000Z-cccccc inactive\r\n" +
			`{"id":"20261127T120000Z-cccccc","state":"succeeded","host":"win1","started":"2026-11-27T12:00:00Z"}` +
			"\x1e20261127T130000Z-aaaaaa inactive\r\n" +
			`{"id":"20261127T130000Z-aaaaaa","state":"running","host":"win1","started":"2026-11-27T13:00:00Z"}`}
	}}

	jobs, err := launcher.WinJobs(winCtx, rec)

	if err != nil || len(jobs) != 2 || jobs[0].ID != "20261127T130000Z-aaaaaa" || jobs[0].State != jobdir.Interrupted || jobs[1].State != jobdir.Succeeded {
		t.Fatalf("%+v %v", jobs, err)
	}
	parseAll(t, rec.Scripts)
}

func TestWinLogAndCancelAnswers(t *testing.T) {
	for code, want := range map[int]error{4: launcher.ErrUnknownJob, 5: launcher.ErrNotRunning} {
		rec := &pwshtest.Recorder{Answer: func(string) ports.Output { return ports.Output{ExitCode: code} }}
		if err := launcher.WinCancel(winCtx, rec, winOther); !errors.Is(err, want) {
			t.Fatalf("cancel, exit %d: %v", code, err)
		}
		if code == 4 {
			if _, err := launcher.WinLog(winCtx, rec, winOther); !errors.Is(err, want) {
				t.Fatalf("log, exit %d: %v", code, err)
			}
		}
	}
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output {
		return ports.Output{ExitCode: 6, Stderr: "the job did not stop within 60 seconds and was stopped by force: it could not clean up"}
	}}
	err := launcher.WinCancel(winCtx, rec, winOther)
	if err == nil || err.Error() != "cancel job "+winOther+": exited 6: the job did not stop within 60 seconds and was stopped by force: it could not clean up" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(rec.Scripts[0], b64(`C:\ProgramData\nxgans\jobs\`+winOther+`\`+jobdir.CancelFile)) {
		t.Fatalf("cancel does not leave the cancel file:\n%s", rec.Scripts[0])
	}
	if _, err := launcher.WinLog(winCtx, rec, "../x"); err == nil {
		t.Fatal("a log of a path that is not a job ID")
	}
	parseAll(t, rec.Scripts)
}

func TestWinRunningReportsTheHolder(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: func(string) ports.Output { return ports.Output{ExitCode: 3, Stdout: winOther} }}
	if holder, err := launcher.WinRunning(winCtx, rec); err != nil || holder != winOther {
		t.Fatalf("%q %v", holder, err)
	}
	rec.Answer = nil
	if holder, err := launcher.WinRunning(winCtx, rec); err != nil || holder != "" {
		t.Fatalf("%q %v", holder, err)
	}
	parseAll(t, rec.Scripts)
}

func TestWinForgetAndAliveParse(t *testing.T) {
	rec := &pwshtest.Recorder{}
	if err := launcher.WinForget(winCtx, rec, winOther); err != nil {
		t.Fatal(err)
	}
	parseAll(t, append(rec.Scripts, "$root = 'x'; $lock = 'y'; $holder = 'z'\n"+launcher.WinAlive))
}

// b64 is s as pwsh.Str puts it in a script.
func b64(s string) string { return pwsh.Str(s) }

// Windows PowerShell 5.1 behind OpenSSH hangs when a script drains more than
// 4 KiB of stdin with CopyTo; the bundle and the key are read in paused chunks.
func TestWinLaunchReadsStdinInPausedChunks(t *testing.T) {
	rec := &pwshtest.Recorder{}
	if _, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow); err != nil {
		t.Fatal(err)
	}
	scripts := rec.StdinScripts()
	if len(scripts) != 2 {
		t.Fatalf("%d scripts read stdin, want the bundle and the key", len(scripts))
	}
	for _, s := range scripts {
		if strings.Contains(s, ".CopyTo(") || !strings.Contains(s, "Start-Sleep -Milliseconds 1") {
			t.Fatalf("stdin is not read with modules.PSCopyStdin:\n%s", s)
		}
	}
}

// cmd.exe, which starts the line sshd runs, takes at most 8191 characters.
func TestWinLaunchScriptsFitOnACmdLine(t *testing.T) {
	rec := &pwshtest.Recorder{}
	if _, err := launcher.Launch(winCtx, rec, winTarget, winRunner, winBundle(), winNow); err != nil {
		t.Fatal(err)
	}
	for _, s := range rec.Scripts {
		if n := len("powershell " + strings.Join(pwsh.Args(s), " ")); n > 8191-200 { // a margin for longer versions
			t.Errorf("%s script is %d characters on the command line", winStep(s), n)
		}
	}
}
