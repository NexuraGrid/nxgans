package runnerbin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// WinDir is where a Windows target keeps its runner binaries, one version
// at a time: C:\ProgramData\nxgans\bin\<version>\nxgans.exe. It sits under
// jobdir.WindowsBase, which only SYSTEM and Administrators may write: jobs
// run these binaries as SYSTEM.
const WinDir = jobdir.WindowsBase + `\bin`

// WinPlatform asks a Windows target for its architecture, as Go names it
// (windows/amd64, windows/arm64). A 32-bit PowerShell on a 64-bit Windows
// reports the machine's, not its own.
func WinPlatform(ctx context.Context, t ports.Transport) (goos, goarch string, err error) {
	out, err := t.Run(ctx, "if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }")
	if err != nil {
		return "", "", fmt.Errorf("find the platform: %w", err)
	}
	arch := strings.ToLower(strings.TrimSpace(out.Stdout))
	if out.ExitCode != 0 || arch == "" || strings.ContainsAny(arch, " \t\r\n") {
		return "", "", fmt.Errorf("find the platform: PROCESSOR_ARCHITECTURE gave %q", strings.TrimSpace(out.Stdout+out.Stderr))
	}
	switch arch {
	case "amd64", "x64":
		arch = "amd64"
	case "arm64":
		arch = "arm64"
	}
	return "windows", arch, nil
}

// WinInstall is Install for a Windows target: it makes the base directory
// safe (jobdir.WinSecure), puts bin in dir (WinDir) unless a binary with the
// same SHA-256 is there, runs it with -V and keeps only that version. A
// version a running job still uses cannot be deleted on Windows; it is left
// for the next install.
func WinInstall(ctx context.Context, t ports.Transport, dir string, bin Binary) (string, string, error) {
	if err := jobdir.WinSecure(ctx, t, jobdir.WindowsBase); err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(bin.Data)
	want := hex.EncodeToString(sum[:])

	found, err := winLookup(ctx, t, dir, want)
	if err != nil {
		return "", "", err
	}
	if found != "" {
		v, err := winVersionOf(ctx, t, found)
		if err == nil && found == dir+`\`+v+`\nxgans.exe` && (bin.Version == "" || v == bin.Version) {
			return found, v, winKeepOnly(ctx, t, dir, v, "")
		}
		// Not usable as it is (another version's name, or it does not
		// run): send it again.
	}

	tmp, err := winUpload(ctx, t, dir, want, bin.Data)
	if err != nil {
		return "", "", err
	}
	discard := func() {
		t.Run(context.WithoutCancel(ctx), jobdir.WinScript("Remove-Item -LiteralPath "+pwsh.Str(tmp)+" -Recurse -Force -ErrorAction SilentlyContinue"))
	}
	v, err := winVersionOf(ctx, t, tmp+`\nxgans.exe`)
	if err == nil && bin.Version != "" && v != bin.Version {
		err = fmt.Errorf("the runner binary reports nxgans %s, want %s", v, bin.Version)
	}
	if err == nil {
		err = winKeepOnly(ctx, t, dir, v, tmp)
	}
	if err != nil {
		discard()
		return "", "", err
	}
	return dir + `\` + v + `\nxgans.exe`, v, nil
}

// winLookup returns a binary with checksum sum in a version directory of
// dir, or "".
func winLookup(ctx context.Context, t ports.Transport, dir, sum string) (string, error) {
	out, err := t.Run(ctx, jobdir.WinScript("$dir = "+pwsh.Str(dir)+"\n"+
		"if (-not (Test-Path -LiteralPath $dir -PathType Container)) { exit 3 }\n"+
		"foreach ($d in Get-ChildItem -LiteralPath $dir -Directory -Force) {\n"+
		"  $f = Join-Path $d.FullName 'nxgans.exe'\n"+
		"  $i = Get-Item -LiteralPath $f -Force -ErrorAction SilentlyContinue\n"+
		"  if ($null -eq $i -or $i.PSIsContainer -or ($i.Attributes -band [IO.FileAttributes]::ReparsePoint)) { continue }\n"+
		"  if ((Get-FileHash -LiteralPath $f -Algorithm SHA256).Hash.ToLower() -eq '"+sum+"') { [Console]::Out.Write($f); exit 0 }\n"+
		"}\nexit 3"))
	if err != nil {
		return "", fmt.Errorf("look for the runner binary: %w", err)
	}
	switch out.ExitCode {
	case 0:
		return out.Stdout, nil
	case 3:
		return "", nil
	}
	return "", fmt.Errorf("look for the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}

// winUpload sends data over stdin to a new temporary directory of dir,
// checks it arrived whole and returns that directory.
func winUpload(ctx context.Context, t ports.Transport, dir, sum string, data []byte) (string, error) {
	out, err := t.RunInput(ctx, jobdir.WinScript("$dir = "+pwsh.Str(dir)+"\n"+
		"$tmp = Join-Path $dir ('.upload.' + [Guid]::NewGuid().ToString('N'))\n"+
		"[void][IO.Directory]::CreateDirectory($tmp)\n"+
		"$f = Join-Path $tmp 'nxgans.exe'\n"+
		"$out = [IO.File]::Open($f, 'CreateNew', 'Write', 'None')\n"+
		"try {\n"+modules.PSCopyStdin("$out")+"\n} finally { $out.Close() }\n"+
		"if ((Get-FileHash -LiteralPath $f -Algorithm SHA256).Hash.ToLower() -ne '"+sum+"') { Remove-Item -LiteralPath $tmp -Recurse -Force; [Console]::Error.WriteLine('the upload arrived damaged'); exit 1 }\n"+
		"[Console]::Out.Write($tmp)"), data)
	if err != nil {
		return "", fmt.Errorf("upload the runner binary: %w", err)
	}
	if out.ExitCode != 0 || !strings.HasPrefix(out.Stdout, dir+`\.upload.`) {
		return "", fmt.Errorf("upload the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return out.Stdout, nil
}

// winKeepOnly moves the binary uploaded to tmp (if any) to version's
// directory and deletes every other version in dir it can.
func winKeepOnly(ctx context.Context, t ports.Transport, dir, version, tmp string) error {
	script := "$dir = " + pwsh.Str(dir) + "\n$version = " + pwsh.Str(version) + "\n"
	if tmp != "" {
		script += "$final = Join-Path $dir $version\n" +
			"[void][IO.Directory]::CreateDirectory($final)\n" +
			"$exe = Join-Path $final 'nxgans.exe'\n" +
			"if (Test-Path -LiteralPath $exe) { Remove-Item -LiteralPath $exe -Force }\n" +
			"[IO.File]::Move((Join-Path " + pwsh.Str(tmp) + " 'nxgans.exe'), $exe)\n" +
			"Remove-Item -LiteralPath " + pwsh.Str(tmp) + " -Recurse -Force\n"
	}
	// A binary a running job uses cannot be deleted: it stays until the
	// next install. Uploads an interrupted launch left behind are deleted
	// after an hour (a recent one may be another launch's, still going).
	script += "foreach ($e in Get-ChildItem -LiteralPath $dir -Force) {\n" +
		"  if ($e.Name -eq $version) { continue }\n" +
		"  if ($e.Name.StartsWith('.upload.') -and $e.LastWriteTimeUtc -gt (Get-Date).ToUniversalTime().AddHours(-1)) { continue }\n" +
		"  Remove-Item -LiteralPath $e.FullName -Recurse -Force -ErrorAction SilentlyContinue\n" +
		"}"
	out, err := t.Run(ctx, jobdir.WinScript(script))
	if err != nil {
		return fmt.Errorf("install the runner binary: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("install the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// winVersionOf runs file -V on the target and returns the version it
// reports.
func winVersionOf(ctx context.Context, t ports.Transport, file string) (string, error) {
	out, err := t.Run(ctx, jobdir.WinScript("$ErrorActionPreference = 'Continue'\n$o = & "+pwsh.Str(file)+" -V 2>&1 | Out-String\n[Console]::Out.Write($o)\nexit $LASTEXITCODE"))
	if err != nil {
		return "", fmt.Errorf("run the runner binary: %w", err)
	}
	return parseVersion(file, out)
}

// parseVersion reads what "nxgans -V" printed.
func parseVersion(file string, out ports.Output) (string, error) {
	f := strings.Fields(out.Stdout)
	if out.ExitCode != 0 || len(f) < 2 || f[0] != "nxgans" {
		return "", fmt.Errorf("the runner binary does not run on the host (%s -V exited %d): %s", file, out.ExitCode, strings.TrimSpace(out.Stderr+out.Stdout))
	}
	if !validVersion.MatchString(f[1]) {
		return "", fmt.Errorf("the runner binary reports an unusable version %q", f[1])
	}
	return f[1], nil
}
