package modules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// psHost answers PowerShell scripts by the winget subcommand they run.
type psHost struct {
	detect, export, show ports.Output
	ran                  []string
}

func (h *psHost) Run(_ context.Context, cmd string) (ports.Output, error) {
	h.ran = append(h.ran, cmd)
	switch {
	case strings.Contains(cmd, "winget export"):
		return h.export, nil
	case strings.Contains(cmd, "winget show"):
		return h.show, nil
	case strings.Contains(cmd, "{ exit 3 }"):
		return h.detect, nil
	}
	return ports.Output{ExitCode: 99, Stderr: "unexpected script"}, nil
}
func (h *psHost) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return h.Run(ctx, cmd)
}
func (h *psHost) Close() error { return nil }

func TestWinPackageMissingIsInstalledWithWinget(t *testing.T) {
	h := &psHost{export: ports.Output{ExitCode: 4}}

	changes, err := modules.WinPackage{Name: "Git.Git"}.Plan(context.Background(), h)

	if err != nil || len(changes) != 1 || changes[0].Summary != "install package" || changes[0].Resource != "package[Git.Git]" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	want := "$nxScope = @()\nif ([Security.Principal.WindowsIdentity]::GetCurrent().IsSystem) { $nxScope = @('--scope', 'machine') }\n" +
		"winget install --id 'Git.Git' --exact --silent --accept-package-agreements --accept-source-agreements --disable-interactivity @nxScope\nexit $LASTEXITCODE"
	if changes[0].Commands[0] != modules.WingetResolve+"\n"+want {
		t.Fatalf("command %q", changes[0].Commands[0])
	}
}

func TestWinPackagePinnedVersion(t *testing.T) {
	missing := &psHost{export: ports.Output{ExitCode: 4}}
	changes, _ := modules.WinPackage{Name: "Git.Git", Version: "2.47.0"}.Plan(context.Background(), missing)
	if len(changes) != 1 || changes[0].Summary != "install package 2.47.0" || !strings.Contains(changes[0].Commands[0], "--version '2.47.0' --silent") {
		t.Fatalf("got %+v", changes)
	}

	other := &psHost{export: ports.Output{Stdout: "2.46.1\r\n"}}
	changes, _ = modules.WinPackage{Name: "Git.Git", Version: "2.47.0"}.Plan(context.Background(), other)
	if len(changes) != 1 || changes[0].Summary != "change version 2.46.1 -> 2.47.0" || !strings.Contains(changes[0].Commands[0], "--version '2.47.0' --force --silent") {
		t.Fatalf("got %+v", changes)
	}

	same := &psHost{export: ports.Output{Stdout: "2.47.0\r\n"}}
	if changes, err := (modules.WinPackage{Name: "Git.Git", Version: "2.47.0"}).Plan(context.Background(), same); err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinPackageInstalledHasNoChanges(t *testing.T) {
	h := &psHost{export: ports.Output{Stdout: "2.47.0\n"}}
	changes, err := modules.WinPackage{Name: "Git.Git"}.Plan(context.Background(), h)
	if err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	for _, s := range h.ran {
		if strings.Contains(s, "winget show") {
			t.Fatal("availability is only checked before an install")
		}
	}
}

func TestWinPackageAbsentIsRemovedOnlyWhenInstalled(t *testing.T) {
	present := &psHost{export: ports.Output{Stdout: "2.47.0\n"}}
	changes, _ := modules.WinPackage{Name: "Git.Git", State: "absent"}.Plan(context.Background(), present)
	want := "winget uninstall --id 'Git.Git' --exact --silent --accept-source-agreements --disable-interactivity\nexit $LASTEXITCODE"
	if len(changes) != 1 || changes[0].Summary != "remove package 2.47.0" || changes[0].Commands[0] != modules.WingetResolve+"\n"+want {
		t.Fatalf("got %+v", changes)
	}
	gone := &psHost{export: ports.Output{ExitCode: 4}}
	if changes, err := (modules.WinPackage{Name: "Git.Git", State: "absent"}).Plan(context.Background(), gone); err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestWinPackageUnknownIDFailsInPlan(t *testing.T) {
	h := &psHost{export: ports.Output{ExitCode: 4}, show: ports.Output{ExitCode: 4}}

	_, err := modules.WinPackage{Name: "Nope.Nope"}.Plan(context.Background(), h)

	if err == nil || err.Error() != "package[Nope.Nope]: no winget source has this package ID (check it with winget search)" {
		t.Fatalf("err=%v", err)
	}
	for _, s := range h.ran {
		if strings.Contains(s, "winget show") && !strings.Contains(s, "if ($LASTEXITCODE -eq -1978335212) { exit 4 }") {
			t.Fatalf("only winget's not-found code may mean unavailable: %q", s)
		}
	}
}

func TestWinPackageErrors(t *testing.T) {
	noWinget := &psHost{detect: ports.Output{ExitCode: 3}}
	if _, err := (modules.WinPackage{Name: "Git.Git"}).Plan(context.Background(), noWinget); err == nil || !strings.Contains(err.Error(), "package[Git.Git]: winget not found on host") {
		t.Fatalf("err=%v", err)
	}
	brokenExport := &psHost{export: ports.Output{ExitCode: 5, Stderr: "winget export failed with exit code 1"}}
	if _, err := (modules.WinPackage{Name: "Git.Git"}).Plan(context.Background(), brokenExport); err == nil || err.Error() != "package[Git.Git]: list installed packages: exited 5: winget export failed with exit code 1" {
		t.Fatalf("err=%v", err)
	}
	for _, p := range []modules.WinPackage{{Name: "git git"}, {Name: "-x"}, {Name: "Git.Git", Version: "1'2"}, {Name: "Git.Git", State: "absent", Version: "1"}, {Name: "Git.Git", State: "gone"}} {
		if _, err := p.Plan(context.Background(), &psHost{}); err == nil {
			t.Fatalf("expected a validation error for %+v", p)
		}
	}
}
