package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// wingetID is a winget package identifier such as Git.Git or Microsoft.PowerShell.
var wingetID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,127}$`)

const (
	// wingetNotFound is APPINSTALLER_CLI_ERROR_NO_APPLICATIONS_FOUND (0x8A150014)
	// as PowerShell's signed $LASTEXITCODE.
	wingetNotFound = -1978335212
	wingetDetect   = `if (-not (Get-Command winget -ErrorAction SilentlyContinue)) { exit 3 }`
	wingetFlags    = `--accept-source-agreements --disable-interactivity`
	// wingetResolve makes "winget" name the newest App Installer's winget.exe
	// under Program Files' WindowsApps when it is not on the PATH: SYSTEM,
	// which runs detached jobs, does not get the per-user alias. Only
	// TrustedInstaller writes in WindowsApps, and only Microsoft's packages
	// (publisher ID 8wekyb3d8bbwe) are taken.
	wingetResolve = `if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
  $nxWinget = Get-ChildItem -LiteralPath (Join-Path $env:ProgramFiles 'WindowsApps') -Directory -Filter 'Microsoft.DesktopAppInstaller_*__8wekyb3d8bbwe' -ErrorAction SilentlyContinue |
    Where-Object { Test-Path -LiteralPath (Join-Path $_.FullName 'winget.exe') } |
    Sort-Object { $v = $null; if ([version]::TryParse($_.Name.Split('_')[1], [ref]$v)) { $v } else { [version]'0.0' } } -Descending | Select-Object -First 1
  if ($nxWinget) { Set-Alias winget (Join-Path $nxWinget.FullName 'winget.exe') }
}`
)

// WinPackage manages a package on a Windows host with winget. Name is the
// winget package ID (Git.Git); State is present (default) or absent; Version,
// when set, is installed exactly. Commands are PowerShell scripts, so the
// host's transport must run PowerShell (os: windows in the inventory).
type WinPackage struct {
	Name    string
	State   string
	Version string
}

func (p WinPackage) ID() string { return "package[" + p.Name + "]" }

func (p WinPackage) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := p.validate()
	if err != nil {
		return nil, err
	}
	out, err := p.run(ctx, t, "check for winget", wingetDetect, 3)
	if err != nil {
		return nil, err
	}
	if out.ExitCode == 3 {
		return nil, fmt.Errorf("%s: winget not found on host (install App Installer from the Microsoft Store or github.com/microsoft/winget-cli)", p.ID())
	}
	out, err = p.run(ctx, t, "list installed packages", p.queryScript(), 4)
	if err != nil {
		return nil, err
	}
	installed, current := out.ExitCode == 0, strings.TrimSpace(out.Stdout)

	switch {
	case state == StateAbsent && installed:
		return []domain.Change{p.change(strings.TrimSpace("remove package "+current), p.uninstallScript())}, nil
	case state == StateAbsent:
		return nil, nil
	case !installed:
		out, err := p.run(ctx, t, "look up the package", p.showScript(), 4)
		if err != nil {
			return nil, err
		}
		if out.ExitCode == 4 {
			return nil, fmt.Errorf("%s: no winget source has this package ID (check it with winget search)", p.ID())
		}
		summary := "install package"
		if p.Version != "" {
			summary += " " + p.Version
		}
		return []domain.Change{p.change(summary, p.installScript(false))}, nil
	case p.Version != "" && p.Version != current:
		return []domain.Change{p.change(fmt.Sprintf("change version %s -> %s", current, p.Version), p.installScript(true))}, nil
	}
	return nil, nil
}

// queryScript prints the installed version and exits 0, or exits 4 when the
// package is not installed. winget export gives JSON; the table of winget
// list truncates columns to the console width.
func (p WinPackage) queryScript() string {
	return `$f = [System.IO.Path]::GetTempFileName()
winget export -o $f --include-versions ` + wingetFlags + ` | Out-Null
$code = $LASTEXITCODE
$text = Get-Content -Raw -LiteralPath $f
Remove-Item -LiteralPath $f -Force
if (-not $text) { [Console]::Error.WriteLine("winget export failed with exit code $code"); exit 5 }
$pkg = @(($text | ConvertFrom-Json).Sources | ForEach-Object { $_.Packages }) | Where-Object { $_.PackageIdentifier -eq ` + psq(p.Name) + ` } | Select-Object -First 1
if ($pkg) { Write-Output $pkg.Version } else { exit 4 }`
}

// showScript exits 4 only when winget is sure no source has the ID; any other
// failure (no network, a broken source) lets the install go ahead.
func (p WinPackage) showScript() string {
	return `winget show --id ` + psq(p.Name) + ` --exact ` + wingetFlags + ` | Out-Null
if ($LASTEXITCODE -eq ` + fmt.Sprint(wingetNotFound) + `) { exit 4 }`
}

// installScript installs the package (at Version, when set). force reinstalls
// over another installed version. As SYSTEM (a detached job) it installs for
// the machine: a per-user installer would land in SYSTEM's own profile, where
// no user sees it; a package with no machine installer fails instead.
func (p WinPackage) installScript(force bool) string {
	cmd := "$nxScope = @()\n" +
		"if ([Security.Principal.WindowsIdentity]::GetCurrent().IsSystem) { $nxScope = @('--scope', 'machine') }\n" +
		`winget install --id ` + psq(p.Name) + ` --exact`
	if p.Version != "" {
		cmd += ` --version ` + psq(p.Version)
	}
	if force {
		cmd += ` --force`
	}
	return cmd + ` --silent --accept-package-agreements ` + wingetFlags + " @nxScope\nexit $LASTEXITCODE"
}

func (p WinPackage) uninstallScript() string {
	return `winget uninstall --id ` + psq(p.Name) + ` --exact --silent ` + wingetFlags + "\nexit $LASTEXITCODE"
}

func (p WinPackage) validate() (string, error) {
	if !wingetID.MatchString(p.Name) {
		return "", fmt.Errorf("invalid winget package ID %q (for example Git.Git)", p.Name)
	}
	state, err := validState(p.State)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p.ID(), err)
	}
	if p.Version != "" {
		if state == StateAbsent {
			return "", fmt.Errorf("%s: version cannot be set when state is absent", p.ID())
		}
		if !pkgVersion.MatchString(p.Version) {
			return "", fmt.Errorf("%s: invalid version %q", p.ID(), p.Version)
		}
	}
	return state, nil
}

// run runs a PowerShell script; an unexpected exit names the step, not the
// whole script.
func (p WinPackage) run(ctx context.Context, t ports.Transport, what, script string, okCodes ...int) (ports.Output, error) {
	out, err := t.Run(ctx, wingetResolve+"\n"+script)
	if err != nil {
		return out, fmt.Errorf("%s: %s: %w", p.ID(), what, err)
	}
	if out.ExitCode == 0 {
		return out, nil
	}
	for _, c := range okCodes {
		if out.ExitCode == c {
			return out, nil
		}
	}
	return out, fmt.Errorf("%s: %s: exited %d: %s", p.ID(), what, out.ExitCode, strings.TrimSpace(out.Stderr))
}

func (p WinPackage) change(summary, script string) domain.Change {
	return domain.Change{Resource: p.ID(), Summary: summary, Commands: []string{wingetResolve + "\n" + script}}
}

// psq quotes s as a PowerShell single-quoted string.
func psq(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
