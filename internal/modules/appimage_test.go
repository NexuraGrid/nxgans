package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	appHash  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	appURL   = "https://example.com/Tool-1.0-x86_64.AppImage"
	appQuery = `p='/opt/appimages/tool.AppImage'; if [ -L "$p" ] || [ ! -f "$p" ]; then exit 4; fi; sha256sum -- "$p" | cut -d ' ' -f 1; stat -c %a -- "$p"`
)

const appDir = "[ -d /opt/appimages ] || exit 4; stat -c '%u %a' -- /opt/appimages"

// appHost returns a fake host whose /opt/appimages is root-owned 0755.
func appHost() *porttest.FakeTransport {
	return porttest.NewFake().On(appDir, ports.Output{Stdout: "0 755\n"})
}

func appImage() modules.AppImage {
	return modules.AppImage{Name: "tool", URL: appURL, SHA256: appHash}
}

func TestAppImageMissingIsDownloadedAndVerified(t *testing.T) {
	fake := appHost().On(appQuery, ports.Output{ExitCode: 4})

	changes, err := appImage().Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || len(changes[0].Commands) != 1 || changes[0].Resource != "appimage[tool]" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	cmd := changes[0].Commands[0]
	for _, want := range []string{
		"mkdir -p -m 0755 /opt/appimages",
		"mktemp /opt/appimages/.nxgans.XXXXXX",
		"curl -fsSL --proto '=https' -o \"$tmp\" -- '" + appURL + "'",
		"echo '" + appHash + `  '"$tmp" | sha256sum -c - >/dev/null`,
		"chmod 0755 \"$tmp\"",
		"mv -f -- \"$tmp\" '/opt/appimages/tool.AppImage'",
		`rm -f -- "$tmp"`,
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q:\n%s", want, cmd)
		}
	}
}

func TestAppImageSameHashAndModeHasNoChanges(t *testing.T) {
	fake := appHost().On(appQuery, ports.Output{Stdout: appHash + "\n755\n"})
	changes, err := appImage().Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestAppImageDifferentHashIsReplaced(t *testing.T) {
	fake := appHost().On(appQuery, ports.Output{Stdout: strings.Repeat("f", 64) + "\n755\n"})
	changes, _ := appImage().Plan(context.Background(), fake)
	if len(changes) != 1 || !strings.Contains(changes[0].Summary, "replace") || !strings.Contains(changes[0].Commands[0], "sha256sum -c") {
		t.Fatalf("got %+v", changes)
	}
}

func TestAppImageWrongModeIsFixed(t *testing.T) {
	fake := appHost().On(appQuery, ports.Output{Stdout: appHash + "\n644\n"})
	changes, _ := appImage().Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"chmod 0755 -- '/opt/appimages/tool.AppImage'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestAppImageAbsentIsRemovedOnlyWhenPresent(t *testing.T) {
	present := appHost().On(appQuery, ports.Output{Stdout: appHash + "\n755\n"})
	changes, _ := modules.AppImage{Name: "tool", State: "absent"}.Plan(context.Background(), present)
	if !reflect.DeepEqual(commands(changes), []string{"rm -f -- '/opt/appimages/tool.AppImage'"}) {
		t.Fatalf("got %v", commands(changes))
	}

	missing := appHost().On(appQuery, ports.Output{ExitCode: 4})
	if changes, err := (modules.AppImage{Name: "tool", State: "absent"}).Plan(context.Background(), missing); err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestAppImageRejectsInvalidInput(t *testing.T) {
	for _, a := range []modules.AppImage{
		{Name: "tool", URL: appURL},                                           // sha256 is mandatory
		{Name: "tool", URL: appURL, SHA256: "abc"},                            // not 64 hex chars
		{Name: "tool", URL: appURL, SHA256: strings.ToUpper(appHash)},         // lowercase only
		{Name: "tool", URL: "http://example.com/x.AppImage", SHA256: appHash}, // https only
		{Name: "tool", SHA256: appHash},
		{Name: "tool", URL: "https://example.com/a b", SHA256: appHash},
		{Name: "../tool", URL: appURL, SHA256: appHash},
		{Name: "-tool", URL: appURL, SHA256: appHash},
		{Name: "tool", URL: appURL, SHA256: appHash, State: "latest"},
	} {
		if _, err := a.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Errorf("%+v: expected an error", a)
		}
	}
}

func TestAppImageMissingDirIsCreated(t *testing.T) {
	fake := porttest.NewFake().On(appDir, ports.Output{ExitCode: 4}).On(appQuery, ports.Output{ExitCode: 4})
	changes, err := appImage().Plan(context.Background(), fake)
	if err != nil || len(changes) != 1 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestAppImageRefusesUnsafeDir(t *testing.T) {
	for _, stat := range []string{"1000 755\n", "0 775\n", "0 757\n"} {
		fake := porttest.NewFake().On(appDir, ports.Output{Stdout: stat}).On(appQuery, ports.Output{ExitCode: 4})
		_, err := appImage().Plan(context.Background(), fake)
		if err == nil || !strings.Contains(err.Error(), "must be owned by root") {
			t.Errorf("%q: got %v", stat, err)
		}
	}
}
