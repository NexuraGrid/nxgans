package modules_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// A detached job runs as SYSTEM, whose PATH lacks winget (an alias each user
// gets with App Installer): every winget script finds it first.
func TestWinPackageScriptsFindWingetOffThePath(t *testing.T) {
	for name, tc := range map[string]struct {
		p modules.WinPackage
		h *psHost
	}{
		"install":   {modules.WinPackage{Name: "Git.Git"}, &psHost{export: ports.Output{ExitCode: 4}}},
		"uninstall": {modules.WinPackage{Name: "Git.Git", State: "absent"}, &psHost{export: ports.Output{Stdout: "2.47.0\r\n"}}},
	} {
		changes, err := tc.p.Plan(context.Background(), tc.h)
		if err != nil || len(changes) != 1 {
			t.Fatalf("%s: %+v %v", name, changes, err)
		}
		for _, s := range append(tc.h.ran, changes[0].Commands...) {
			if !strings.HasPrefix(s, modules.WingetResolve+"\n") {
				t.Fatalf("%s: script does not find winget first:\n%s", name, s)
			}
		}
	}
}

// It takes winget.exe from the newest App Installer under Program Files'
// WindowsApps (only TrustedInstaller writes there), from Microsoft only.
func TestWingetResolvePicksTheNewestAppInstaller(t *testing.T) {
	bin, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	pf := t.TempDir()
	apps := filepath.Join(pf, "WindowsApps")
	for dir, exe := range map[string]bool{
		"Microsoft.DesktopAppInstaller_1.9.0.0_x64__8wekyb3d8bbwe":    true,
		"Microsoft.DesktopAppInstaller_1.30.309.0_x64__8wekyb3d8bbwe": true,
		"Microsoft.DesktopAppInstaller_1.40.0.0_x64__8wekyb3d8bbwe":   false, // no winget.exe
		"Microsoft.DesktopAppInstaller_9.0.0.0_x64__someoneelse":      true,  // not Microsoft's
	} {
		if err := os.MkdirAll(filepath.Join(apps, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if exe {
			if err := os.WriteFile(filepath.Join(apps, dir, "winget.exe"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	script := "$env:ProgramFiles = '" + pf + "'\n" + modules.WingetResolve + "\n[Console]::Out.Write((Get-Alias winget).Definition)"
	out, err := exec.Command(bin, "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePS(script)).Output()
	want := filepath.Join(apps, "Microsoft.DesktopAppInstaller_1.30.309.0_x64__8wekyb3d8bbwe", "winget.exe")
	if err != nil || string(out) != want {
		t.Fatalf("winget = %q (%v), want %q", out, err, want)
	}
}

// As SYSTEM a per-user installer would land in SYSTEM's own profile, where no
// user sees it: a detached job installs for the whole machine.
func TestWinPackageInstallsForTheMachineAsSystem(t *testing.T) {
	missing := &psHost{export: ports.Output{ExitCode: 4}}
	changes, err := modules.WinPackage{Name: "Git.Git"}.Plan(context.Background(), missing)
	if err != nil || len(changes) != 1 {
		t.Fatalf("%+v %v", changes, err)
	}
	install := changes[0].Commands[0]
	for _, want := range []string{
		"if ([Security.Principal.WindowsIdentity]::GetCurrent().IsSystem) { $nxScope = @('--scope', 'machine') }",
		"winget install --id 'Git.Git' --exact --silent --accept-package-agreements --accept-source-agreements --disable-interactivity @nxScope\nexit $LASTEXITCODE",
	} {
		if !strings.Contains(install, want) {
			t.Fatalf("install lacks %q:\n%s", want, install)
		}
	}
}
