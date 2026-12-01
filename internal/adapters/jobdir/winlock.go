package jobdir

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// The jobs lock of a Windows target, in PowerShell: the same lock file as
// on Linux (the holder's job ID), guarded by a file opened with no sharing
// instead of flock. The guard is held until the script's process ends.

// WindowsBase is where a Windows target keeps everything of service mode:
// jobs (WindowsRoot) and runner binaries. Jobs run as SYSTEM from there, so
// only SYSTEM and Administrators may write in it (see WinSecure).
const WindowsBase = `C:\ProgramData\nxgans`

// ErrUnsafe is matched (errors.Is) by the error WinSecure returns when the
// base directory exists but is not one nxgans made: another owner, inherited
// or wider permissions, a link. Its text says why.
var ErrUnsafe = errors.New("unsafe service mode directory")

type unsafeError struct{ msg string }

func (e *unsafeError) Error() string        { return e.msg }
func (e *unsafeError) Is(target error) bool { return target == ErrUnsafe }

// Exit codes of the Windows scripts.
const (
	winUnsafeCode = 9
	winBusyCode   = 3
)

// WinScript wraps body: errors stop it and are written as plain text with
// exit code 1 (PowerShell 5.1 would write them as CLIXML). Otherwise it exits
// 0, or with the code body exits with: -EncodedCommand would exit 1 after a
// last statement whose error was silenced (-ErrorAction SilentlyContinue).
func WinScript(body string) string {
	return "$ErrorActionPreference = 'Stop'\ntry {\n" + body + "\n} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }\nexit 0\n"
}

// winSecureFn defines NxSecureDir: it checks that a directory is one only
// SYSTEM and Administrators (and the administrator running nxgans, who may
// own it) can write in: owned by one of them, permissions not inherited,
// no other account allowed in, not a link. With $create a missing directory
// is made with those permissions from the start (no moment where it inherits
// ProgramData's, which let every user create folders). It exits 9 when the
// directory is not safe.
const winSecureFn = `function NxSecureDir([string]$d, [bool]$create) {
  $ok = @('S-1-5-18', 'S-1-5-32-544', [Security.Principal.WindowsIdentity]::GetCurrent().User.Value)
  if (-not (Test-Path -LiteralPath $d)) {
    if (-not $create) { return }
    $sec = New-Object Security.AccessControl.DirectorySecurity
    $sec.SetAccessRuleProtection($true, $false)
    foreach ($s in $ok[0..1]) {
      $sec.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule((New-Object Security.Principal.SecurityIdentifier($s)), 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
    }
    [void][IO.Directory]::CreateDirectory($d, $sec)
  }
  $i = Get-Item -LiteralPath $d -Force
  if (-not $i.PSIsContainer -or ($i.Attributes -band [IO.FileAttributes]::ReparsePoint)) { NxUnsafe "$d is not a plain directory" }
  $acl = $i.GetAccessControl()
  $owner = $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value
  if ($ok -notcontains $owner) { NxUnsafe "$d is owned by $owner, not by SYSTEM or Administrators" }
  if (-not $acl.AreAccessRulesProtected) { NxUnsafe "$d inherits its permissions" }
  foreach ($r in $acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier])) {
    if ($r.AccessControlType -eq 'Allow' -and $ok -notcontains $r.IdentityReference.Value) { NxUnsafe "$d lets $($r.IdentityReference.Value) in" }
  }
}
function NxUnsafe([string]$why) { [Console]::Error.WriteLine($why); exit 9 }
`

// WinSecureCheck is a script fragment that checks base as WinSecure does,
// without creating it; it exits 9 with the reason on stderr when base is
// not safe. A missing base passes.
func WinSecureCheck(base string) string {
	return winSecureFn + "NxSecureDir " + pwsh.Str(base) + " $false\n"
}

// WinSecure makes base (WindowsBase) if it is missing, with permissions
// for SYSTEM and Administrators only, and checks an existing one is that
// safe. Everything else of service mode on a Windows target lives under it
// and inherits them.
func WinSecure(ctx context.Context, t ports.Transport, base string) error {
	out, err := t.Run(ctx, WinScript(winSecureFn+"NxSecureDir "+pwsh.Str(base)+" $true"))
	if err != nil {
		return fmt.Errorf("prepare %s: %w", base, err)
	}
	return WinUnsafeExit(base, out)
}

// WinUnsafeExit turns the result of a script ending with WinSecureCheck or
// NxSecureDir into an error: ErrUnsafe for exit code 9.
func WinUnsafeExit(base string, out ports.Output) error {
	switch out.ExitCode {
	case 0:
		return nil
	case winUnsafeCode:
		return &unsafeError{fmt.Sprintf("%s is not safe for jobs that run as SYSTEM: %s; an administrator should check it and delete it", base, strings.TrimSpace(out.Stderr))}
	}
	return fmt.Errorf("prepare %s: exited %d: %s", base, out.ExitCode, strings.TrimSpace(out.Stderr))
}

// winGuard takes the guard of the jobs root, waiting up to 30 seconds for
// another launcher or runner holding it.
func winGuard(root string) string {
	return "$root = " + pwsh.Str(root) + "\n" +
		"$lock = Join-Path $root 'lock'\n" +
		"[void][IO.Directory]::CreateDirectory($root)\n" +
		"$deadline = (Get-Date).AddSeconds(30)\n" +
		"while ($true) {\n" +
		"  try { $guard = [IO.File]::Open((Join-Path $root '.lock.guard'), 'OpenOrCreate', 'ReadWrite', 'None'); break }\n" +
		"  catch [IO.IOException] {\n" +
		"    if ((Get-Date) -gt $deadline) { [Console]::Error.WriteLine('timed out waiting for the jobs lock'); exit 75 }\n" +
		"    Start-Sleep -Milliseconds 200\n" +
		"  }\n" +
		"}\n" +
		winHolder
}

// winHolder sets $holder to the job ID in the lock file (up to 64
// characters, trimmed), or ”.
const winHolder = "$holder = ''\n" +
	"if (Test-Path -LiteralPath $lock -PathType Leaf) { $holder = [IO.File]::ReadAllText($lock); if ($holder.Length -gt 64) { $holder = $holder.Substring(0, 64) }; $holder = $holder.Trim() }\n"

// WinLockAge is a PowerShell expression: how many seconds ago the lock was
// taken (negative when the clock stepped back), for an alive condition.
const WinLockAge = "((Get-Date).ToUniversalTime() - (Get-Item -LiteralPath $lock -Force).LastWriteTimeUtc).TotalSeconds"

// WinAcquire is Acquire for a Windows target. alive is a PowerShell
// expression that is true while the job named in $holder runs; it can use
// $root and $lock. The base directory must have been made safe first
// (WinSecure).
func WinAcquire(ctx context.Context, t ports.Transport, root, id, alive string) error {
	if !IsID(id) {
		return fmt.Errorf("invalid job ID %q", id)
	}
	out, err := t.Run(ctx, WinScript(winGuard(root)+
		"if ($holder -ne '' -and ("+alive+")) { [Console]::Out.Write($holder); exit "+strconv.Itoa(winBusyCode)+" }\n"+
		// Under the guard nobody reads the lock while it is written.
		"[IO.File]::WriteAllText($lock, "+pwsh.Str(id+"\n")+")"))
	if err != nil {
		return fmt.Errorf("take the jobs lock: %w", err)
	}
	switch out.ExitCode {
	case 0:
		return nil
	case winBusyCode:
		return &BusyError{Holder: strings.TrimSpace(out.Stdout)}
	}
	return fmt.Errorf("take the jobs lock: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}

// WinRelease is Release for a Windows target.
func WinRelease(ctx context.Context, t ports.Transport, root, id string) error {
	out, err := t.Run(ctx, WinScript(winGuard(root)+
		"if ($holder -eq "+pwsh.Str(id)+") { Remove-Item -LiteralPath $lock -Force }"))
	if err != nil {
		return fmt.Errorf("release the jobs lock: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("release the jobs lock: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// WinHolding is Holding for a Windows target: script (PowerShell) runs
// under the guard, only while job id holds the lock.
func WinHolding(ctx context.Context, t ports.Transport, root, id, script string) error {
	out, err := t.Run(ctx, WinScript(winGuard(root)+
		"if ($holder -ne "+pwsh.Str(id)+") { [Console]::Error.WriteLine('"+lostMarker+"'); exit "+strconv.Itoa(lostCode)+" }\n"+
		script))
	if err != nil {
		return err
	}
	if out.ExitCode == lostCode && strings.Contains(out.Stderr, lostMarker) {
		return ErrLockLost
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// WinPrune is Prune for a Windows target. In the kept jobs but current it
// deletes each of leftovers (the sealed bundle, and the key, which on
// Windows sits on disk next to it).
func WinPrune(ctx context.Context, t ports.Transport, root, current string, keep int, leftovers ...string) error {
	if current != "" {
		keep-- // the current job counts
	}
	keep = max(keep, 0)
	out, err := t.Run(ctx, WinScript("$root = "+pwsh.Str(root)+"\n"+
		"if (-not (Test-Path -LiteralPath $root -PathType Container)) { exit 0 }\n"+
		"$ids = @(Get-ChildItem -LiteralPath $root -Directory -Force | ForEach-Object { $_.Name } | Where-Object { $_ -cmatch '"+idPattern.String()+"' -and $_ -ne "+pwsh.Str(current)+" } | Sort-Object -Descending)\n"+
		"for ($n = 0; $n -lt $ids.Count; $n++) {\n"+
		"  $d = Join-Path $root $ids[$n]\n"+
		"  if ($n -ge "+strconv.Itoa(keep)+") { Remove-Item -LiteralPath $d -Recurse -Force }\n"+
		"  else { foreach ($f in @("+winList(leftovers)+")) { Remove-Item -LiteralPath (Join-Path $d $f) -Force -ErrorAction SilentlyContinue } }\n"+
		"}"))
	if err != nil {
		return fmt.Errorf("delete old jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("delete old jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// winList is names as a PowerShell list of strings.
func winList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = pwsh.Str(n)
	}
	return strings.Join(q, ", ")
}
