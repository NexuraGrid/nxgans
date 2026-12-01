package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// On Windows a job is a one-shot Scheduled Task, \nxgans\nxgans-job-<id>,
// running "nxgans.exe runner <job-dir>" as SYSTEM under the Task Scheduler
// service, outside the SSH session. The task has an execution time limit
// (the job's plus StopMargin) and is deleted when the job ends. Its key
// sits in the job directory as key.dpapi, protected with DPAPI for the
// machine; everything lives under C:\ProgramData\nxgans, which only SYSTEM
// and Administrators may enter (jobdir.WinSecure). nxgans must log in as
// an administrator there.

// TaskPath is the Task Scheduler folder of nxgans jobs.
const TaskPath = `\nxgans\`

// Task is the Scheduled Task name of job id.
func Task(id string) string { return "nxgans-job-" + id }

// cancelWait is how long WinCancel waits for the runner to end a cancelled
// job before it stops the task by force.
var cancelWait = 60 * time.Second

// startWait is how long Launch waits for the task to start the runner.
var startWait = 15 * time.Second

// winTaskAlive is a PowerShell expression: the task of the job named by
// the expression id is running (or queued to).
func winTaskAlive(id string) string {
	return "(@('Running', 'Queued') -contains [string](Get-ScheduledTask -TaskPath '" + TaskPath + "' -TaskName ('nxgans-job-' + " + id + ") -ErrorAction SilentlyContinue).State)"
}

// winAlive is the lock's alive condition (see jobdir.WinAcquire), as alive
// is on Linux: the holder is a job ID and its task runs, or it took the
// lock moments ago and has not started yet.
var winAlive = "($holder -cmatch '^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$') -and (" + winTaskAlive("$holder") + " -or " +
	"(-not (Test-Path -LiteralPath (Join-Path (Join-Path $root $holder) '" + jobdir.StatusFile + "')) -and " +
	"($age = " + jobdir.WinLockAge + ") -ge 0 -and $age -lt " + strconv.Itoa(launchWindow) + "))"

// WinProbe checks, without writing anything, that a Windows host can run
// detached jobs: nxgans logs in as an administrator (an elevated session),
// the ScheduledTasks module is there, and C:\ProgramData\nxgans, if it
// exists, is safe for jobs that run as SYSTEM.
func WinProbe(ctx context.Context, t ports.Transport, host string) (Target, error) {
	out, err := t.Run(ctx, jobdir.WinScript(
		"$me = [Security.Principal.WindowsIdentity]::GetCurrent()\n"+
			"[Console]::Out.Write('user=' + $me.Name + \"`n\")\n"+
			"if (-not (New-Object Security.Principal.WindowsPrincipal($me)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { [Console]::Out.Write(\"refuse=admin`n\"); exit 0 }\n"+
			"if (-not (Get-Command Register-ScheduledTask -ErrorAction SilentlyContinue)) { [Console]::Out.Write(\"refuse=tasks`n\"); exit 0 }\n"+
			jobdir.WinSecureCheck(jobdir.WindowsBase)+
			"[Console]::Out.Write(\"ok=yes`n\")"))
	if err != nil {
		return Target{}, fmt.Errorf("%s: check service mode: %w", host, err)
	}
	if err := jobdir.WinUnsafeExit(jobdir.WindowsBase, out); errors.Is(err, jobdir.ErrUnsafe) {
		return Target{}, refused("service mode is not supported on %s: %s", host, err)
	} else if err != nil {
		return Target{}, fmt.Errorf("%s: check service mode: exited %d: %s", host, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	v := map[string]string{}
	for _, line := range strings.Split(out.Stdout, "\n") {
		if k, val, ok := strings.Cut(strings.TrimRight(line, "\r"), "="); ok {
			v[k] = val
		}
	}
	switch v["refuse"] {
	case "admin":
		return Target{}, refused("service mode on %s needs an administrator: %s is not one (or its session is not elevated)", host, v["user"])
	case "tasks":
		return Target{}, refused("service mode is not supported on %s: no ScheduledTasks module (Windows 8 or Server 2012 and later have it)", host)
	}
	if v["ok"] != "yes" || v["user"] == "" {
		return Target{}, fmt.Errorf("%s: check service mode: unexpected answer %q", host, out.Stdout)
	}
	return Target{Host: host, Windows: true, Root: true, User: v["user"]}, nil
}

// winRunner is an absolute Windows path a task can start: a drive letter,
// no quotes.
var winRunner = regexp.MustCompile(`^[A-Za-z]:\\[^"]+$`)

func winJoin(dir, name string) string { return dir + `\` + name }

// winLaunch is Launch for a Windows target.
func winLaunch(ctx context.Context, t ports.Transport, tg Target, runner string, b bundle.Bundle, now time.Time) (Job, error) {
	if b.OS != "windows" {
		return Job{}, fmt.Errorf("%s: the job is for %s, not windows", tg.Host, b.OS)
	}
	if !winRunner.MatchString(runner) {
		return Job{}, fmt.Errorf("%s: the runner binary must be an absolute Windows path, got %q", tg.Host, runner)
	}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	id := jobdir.NewID(now)
	root := tg.JobsRoot()
	job := Job{ID: id, Dir: winJoin(root, id), Unit: Task(id)}

	if err := jobdir.WinSecure(ctx, t, jobdir.WindowsBase); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	if err := jobdir.WinAcquire(ctx, t, root, id, winAlive); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	launched := false
	defer func() {
		if !launched {
			winRollback(context.WithoutCancel(ctx), t, root, job)
		}
	}()
	if err := jobdir.WinPrune(ctx, t, root, id, jobdir.Keep, bundle.SealedFile, jobkey.WindowsFile, jobdir.CancelFile); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	if err := winForgetEnded(ctx, t, id); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	if err := winWrite(ctx, t, "write the job", "$dir = "+pwsh.Str(job.Dir)+"\n"+
		"[void][IO.Directory]::CreateDirectory($dir)\n"+
		"$f = Join-Path $dir "+pwsh.Str(bundle.SealedFile)+"\n"+
		"$out = [IO.File]::Open($f + '.tmp', 'Create', 'Write', 'None')\n"+
		"try {\n"+modules.PSCopyStdin("$out")+"\n} finally { $out.Close() }\n"+
		"if (Test-Path -LiteralPath $f) { Remove-Item -LiteralPath $f -Force }\n"+
		"[IO.File]::Move($f + '.tmp', $f)", sealed); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	// The key goes over stdin, never on a command line, and is protected
	// for this machine before it touches the disk; CreateNew: a new file only.
	if err := winWrite(ctx, t, "write the job key", "Add-Type -AssemblyName System.Security\n"+
		"$ms = New-Object IO.MemoryStream\n"+modules.PSCopyStdin("$ms")+"\n"+
		"$blob = [Security.Cryptography.ProtectedData]::Protect($ms.ToArray(), $null, [Security.Cryptography.DataProtectionScope]::LocalMachine)\n"+
		"$out = [IO.File]::Open("+pwsh.Str(winJoin(job.Dir, jobkey.WindowsFile))+", 'CreateNew', 'Write', 'None')\n"+
		"try { $out.Write($blob, 0, $blob.Length) } finally { $out.Close() }", []byte(key)); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	if err := jobdir.WinHolding(ctx, t, root, id, winStart(job, runner, b.Timeout)); err != nil {
		return Job{}, fmt.Errorf("%s: start the job: %w", tg.Host, err)
	}
	if err := winWrite(ctx, t, "start the job", winAwait(job), nil); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	launched = true
	return job, nil
}

// winStart registers the job's task and starts it, while the lock is held.
func winStart(job Job, runner string, timeout time.Duration) string {
	limit := strconv.FormatInt(int64((timeout+StopMargin+time.Second-1)/time.Second), 10)
	name := pwsh.Str(job.Unit)
	return "$name = " + name + "\n" +
		"$a = New-ScheduledTaskAction -Execute " + pwsh.Str(runner) + " -Argument " + pwsh.Str(`runner "`+job.Dir+`"`) + " -WorkingDirectory " + pwsh.Str(job.Dir) + "\n" +
		"$p = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest\n" +
		"$s = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Seconds " + limit + ") -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew\n" +
		"[void](Register-ScheduledTask -TaskPath '" + TaskPath + "' -TaskName $name -Action $a -Principal $p -Settings $s -Description " + pwsh.Str("nxgans job "+job.ID) + ")\n" +
		"Start-ScheduledTask -TaskPath '" + TaskPath + "' -TaskName $name"
}

// winAwait waits until the runner of job runs: a runner that cannot start is
// reported here, as systemd-run reports it on Linux. A job that already ended
// (its status.json is there) started too. It is apart from winStart, which
// runs under the lock's guard: together they did not fit on cmd.exe's line,
// and the guard need not be held while the task starts.
func winAwait(job Job) string {
	return "$name = " + pwsh.Str(job.Unit) + "\n" +
		"$status = Join-Path " + pwsh.Str(job.Dir) + " '" + jobdir.StatusFile + "'\n" +
		"$deadline = (Get-Date).AddSeconds(" + strconv.Itoa(int(startWait/time.Second)) + ")\n" +
		"while ($true) {\n" +
		"  if (Test-Path -LiteralPath $status) { exit 0 }\n" +
		"  $task = Get-ScheduledTask -TaskPath '" + TaskPath + "' -TaskName $name -ErrorAction SilentlyContinue\n" +
		"  if ($null -eq $task) { exit 0 }\n" + // ended and deleted itself
		"  if ([string]$task.State -eq 'Running') { exit 0 }\n" +
		"  $info = Get-ScheduledTaskInfo -TaskPath '" + TaskPath + "' -TaskName $name\n" +
		// 267011 (0x41303): the task has not run yet; 267009 (0x41301): it runs.
		"  if ([string]$task.State -eq 'Ready' -and $info.LastTaskResult -ne 267011 -and $info.LastTaskResult -ne 267009) {\n" +
		"    [Console]::Error.WriteLine(('the runner did not start (result 0x{0:X})' -f $info.LastTaskResult)); exit 1\n" +
		"  }\n" +
		"  if ((Get-Date) -gt $deadline) { [Console]::Error.WriteLine('the runner did not start within " + strconv.Itoa(int(startWait/time.Second)) + " seconds'); exit 1 }\n" +
		"  Start-Sleep -Milliseconds 250\n" +
		"}"
}

// winForgetEnded deletes the tasks of jobs that no longer run but current:
// a runner deletes its own task when it ends, but one stopped by force
// (time limit, a restart, a cancel that had to kill it) cannot.
func winForgetEnded(ctx context.Context, t ports.Transport, current string) error {
	out, err := t.Run(ctx, jobdir.WinScript("Get-ScheduledTask -TaskPath '"+TaskPath+"' -ErrorAction SilentlyContinue | "+
		"Where-Object { $_.TaskName -clike 'nxgans-job-*' -and $_.TaskName -ne "+pwsh.Str(Task(current))+" -and @('Running', 'Queued') -notcontains [string]$_.State } | "+
		"Unregister-ScheduledTask -Confirm:$false"))
	if err != nil {
		return fmt.Errorf("delete the tasks of ended jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("delete the tasks of ended jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// WinForget deletes the task of job id unless it runs. The runner calls it
// last, for its own job (its own process then still runs, which is why the
// state is not checked: Task Scheduler keeps a running instance going).
func WinForget(ctx context.Context, t ports.Transport, id string) error {
	out, err := t.Run(ctx, jobdir.WinScript("Unregister-ScheduledTask -TaskPath '"+TaskPath+"' -TaskName "+pwsh.Str(Task(id))+" -Confirm:$false -ErrorAction SilentlyContinue"))
	if err != nil {
		return fmt.Errorf("delete the job's task: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("delete the job's task: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// winRollback deletes what winLaunch wrote for job (its task, its directory
// with the key) and releases its lock, unless its task runs or it already
// wrote its status: then the job owns them.
func winRollback(ctx context.Context, t ports.Transport, root string, job Job) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	// A job that already wrote its status ran (and may have ended and
	// deleted its task): its results and lock are its own.
	out, err := t.Run(ctx, jobdir.WinScript("if ("+winTaskAlive(pwsh.Str(job.ID))+") { exit 3 }\n"+
		"if (Test-Path -LiteralPath "+pwsh.Str(winJoin(job.Dir, jobdir.StatusFile))+") { exit 3 }\n"+
		"Unregister-ScheduledTask -TaskPath '"+TaskPath+"' -TaskName "+pwsh.Str(job.Unit)+" -Confirm:$false -ErrorAction SilentlyContinue\n"+
		"Remove-Item -LiteralPath "+pwsh.Str(job.Dir)+" -Recurse -Force -ErrorAction SilentlyContinue"))
	if err != nil || out.ExitCode != 0 {
		return
	}
	jobdir.WinRelease(ctx, t, root, job.ID)
}

func winWrite(ctx context.Context, t ports.Transport, what, script string, stdin []byte) error {
	out, err := t.RunInput(ctx, jobdir.WinScript(script), stdin)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("%s: exited %d: %s", what, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// winRead defines NxRead: a file's text, read while its writer may still
// hold it open (the runner keeps its log open), which ReadAllText refuses.
const winRead = "function NxRead([string]$f) {\n" +
	"  $s = New-Object IO.FileStream($f, 'Open', 'Read', 'ReadWrite, Delete')\n" +
	"  try { (New-Object IO.StreamReader($s, [Text.Encoding]::UTF8)).ReadToEnd() } finally { $s.Close() }\n" +
	"}\n"

// WinJobs is Jobs for a Windows target.
func WinJobs(ctx context.Context, t ports.Transport) ([]Info, error) {
	out, err := t.Run(ctx, jobdir.WinScript(winRead+jobdir.WinSecureCheck(jobdir.WindowsBase)+
		"$root = "+pwsh.Str(jobdir.WindowsRoot)+"\n"+
		"if (-not (Test-Path -LiteralPath $root -PathType Container)) { exit 0 }\n"+
		"foreach ($d in Get-ChildItem -LiteralPath $root -Directory -Force) {\n"+
		"  if ($d.Name -cnotmatch '^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$') { continue }\n"+
		"  $state = if ("+winTaskAlive("$d.Name")+") { 'active' } else { 'inactive' }\n"+
		"  [Console]::Out.Write([string][char]0x1e + $d.Name + ' ' + $state + \"`n\")\n"+
		"  $f = Join-Path $d.FullName '"+jobdir.StatusFile+"'\n"+
		"  if (Test-Path -LiteralPath $f -PathType Leaf) { [Console]::Out.Write((NxRead $f)) }\n"+
		"}"))
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	if err := jobdir.WinUnsafeExit(jobdir.WindowsBase, out); errors.Is(err, jobdir.ErrUnsafe) {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("list jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return parseJobs(out.Stdout)
}

// parseJobs reads the records of a jobs listing: a line "<id> <unit state>"
// after recordSep, then the job's status.json, if any.
func parseJobs(stdout string) ([]Info, error) {
	var jobs []Info
	for _, rec := range strings.Split(stdout, recordSep)[1:] {
		head, body, _ := strings.Cut(rec, "\n")
		id, state, _ := strings.Cut(strings.TrimRight(head, "\r"), " ")
		if !jobdir.IsID(id) {
			return nil, fmt.Errorf("list jobs: unexpected answer %q", head)
		}
		info := Info{ID: id, Status: jobdir.Status{ID: id}}
		alive := isActive(state)
		if strings.TrimSpace(body) == "" {
			// No status yet: the runner has not started, or never could.
			info.Status.State = jobdir.Running
			info.Status.Started, _ = time.Parse("20060102T150405Z", id[:16])
		} else if err := json.Unmarshal([]byte(body), &info.Status); err != nil {
			return nil, fmt.Errorf("job %s: %s: %w", id, jobdir.StatusFile, err)
		}
		info.State = info.Status.Effective(alive)
		jobs = append(jobs, info)
	}
	// IDs sort by start time.
	slices.SortFunc(jobs, func(a, b Info) int { return strings.Compare(b.ID, a.ID) })
	return jobs, nil
}

// WinLog is Log for a Windows target.
func WinLog(ctx context.Context, t ports.Transport, id string) (string, error) {
	if !jobdir.IsID(id) {
		return "", fmt.Errorf("%q is not a job ID", id)
	}
	dir := winJoin(jobdir.WindowsRoot, id)
	out, err := t.Run(ctx, jobdir.WinScript(winRead+jobdir.WinSecureCheck(jobdir.WindowsBase)+
		"if (-not (Test-Path -LiteralPath "+pwsh.Str(dir)+" -PathType Container)) { exit 4 }\n"+
		"$f = "+pwsh.Str(winJoin(dir, jobdir.LogFile))+"\n"+
		"if (Test-Path -LiteralPath $f -PathType Leaf) { [Console]::Out.Write((NxRead $f)) }"))
	if err != nil {
		return "", fmt.Errorf("read the log of job %s: %w", id, err)
	}
	switch out.ExitCode {
	case 0:
		return out.Stdout, nil
	case 4:
		return "", ErrUnknownJob
	case 9:
		return "", fmt.Errorf("read the log of job %s: %w", id, jobdir.WinUnsafeExit(jobdir.WindowsBase, out))
	}
	return "", fmt.Errorf("read the log of job %s: exited %d: %s", id, out.ExitCode, strings.TrimSpace(out.Stderr))
}

// WinCancel is Cancel for a Windows target. Stopping a task kills its
// process at once, so instead the job is asked to stop: a file named
// jobdir.CancelFile in its directory, which the runner watches for, ending
// the job as cancelled and cleaning up. Only a runner that has not ended
// after cancelWait is stopped by force; its job then reads as interrupted.
func WinCancel(ctx context.Context, t ports.Transport, id string) error {
	if !jobdir.IsID(id) {
		return fmt.Errorf("%q is not a job ID", id)
	}
	dir := winJoin(jobdir.WindowsRoot, id)
	secs := strconv.Itoa(int(cancelWait / time.Second))
	out, err := t.Run(ctx, jobdir.WinScript(jobdir.WinSecureCheck(jobdir.WindowsBase)+
		"if (-not (Test-Path -LiteralPath "+pwsh.Str(dir)+" -PathType Container)) { exit 4 }\n"+
		"$id = "+pwsh.Str(id)+"\n"+
		"if (-not "+winTaskAlive("$id")+") { exit 5 }\n"+
		"[IO.File]::WriteAllText("+pwsh.Str(winJoin(dir, jobdir.CancelFile))+", '')\n"+
		"$deadline = (Get-Date).AddSeconds("+secs+")\n"+
		"while ((Get-Date) -lt $deadline) {\n"+
		"  if (-not "+winTaskAlive("$id")+") { exit 0 }\n"+
		"  Start-Sleep -Milliseconds 500\n"+
		"}\n"+
		"Stop-ScheduledTask -TaskPath '"+TaskPath+"' -TaskName ('nxgans-job-' + $id)\n"+
		"[Console]::Error.WriteLine('the job did not stop within "+secs+" seconds and was stopped by force: it could not clean up'); exit 6"))
	if err != nil {
		return fmt.Errorf("cancel job %s: %w", id, err)
	}
	switch out.ExitCode {
	case 0:
		return nil
	case 4:
		return ErrUnknownJob
	case 5:
		return ErrNotRunning
	case 9:
		return fmt.Errorf("cancel job %s: %w", id, jobdir.WinUnsafeExit(jobdir.WindowsBase, out))
	}
	return fmt.Errorf("cancel job %s: exited %d: %s", id, out.ExitCode, strings.TrimSpace(out.Stderr))
}

// WinRunning is Running for a Windows target. A login that may not read
// C:\ProgramData\nxgans (not an administrator) sees no lock, and no job:
// only an administrator can launch one. Neither does an unsafe base, where
// no job can be launched and anyone may have planted a lock.
func WinRunning(ctx context.Context, t ports.Transport) (string, error) {
	out, err := t.Run(ctx, jobdir.WinScript(
		"try {\n"+jobdir.WinSecureCheck(jobdir.WindowsBase)+"} catch { exit 0 }\n"+
			"$root = "+pwsh.Str(jobdir.WindowsRoot)+"\n"+
			"$lock = Join-Path $root 'lock'\n"+
			"try { if (-not (Test-Path -LiteralPath $lock -PathType Leaf)) { exit 0 }; $holder = [IO.File]::ReadAllText($lock) } catch [UnauthorizedAccessException] { exit 0 }\n"+
			"if ($holder.Length -gt 64) { $holder = $holder.Substring(0, 64) }; $holder = $holder.Trim()\n"+
			"if ($holder -ne '' -and ("+winAlive+")) { [Console]::Out.Write($holder); exit 3 }"))
	if err != nil {
		return "", fmt.Errorf("check for a running job: %w", err)
	}
	switch out.ExitCode {
	case 0, 9: // 9: an unsafe base
		return "", nil
	case 3:
		return strings.TrimSpace(out.Stdout), nil
	}
	return "", fmt.Errorf("check for a running job: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}
