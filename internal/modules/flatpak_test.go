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
	hasFlatpak     = "command -v flatpak >/dev/null 2>&1"
	infoFirefox    = "flatpak info --system -- 'org.mozilla.firefox'"
	flatpakRemotes = "flatpak remotes --system --columns=name"
	addFlathub     = "flatpak remote-add --system --if-not-exists 'flathub' 'https://dl.flathub.org/repo/flathub.flatpakrepo'"
	installFirefox = "flatpak install --system --noninteractive -y -- 'flathub' 'org.mozilla.firefox'"
)

func flatpakHost() *porttest.FakeTransport {
	return porttest.NewFake().On(hasFlatpak, ports.Output{})
}

// notInstalled is what flatpak info prints for an app that is not installed.
var notInstalled = ports.Output{ExitCode: 1, Stderr: "error: org.mozilla.firefox/*unspecified*/*unspecified* not installed\n"}

func TestFlatpakInfoErrorIsNotTakenAsNotInstalled(t *testing.T) {
	broken := ports.Output{ExitCode: 1, Stderr: "error: Failed to open /var/lib/flatpak/repo: permission denied\n"}
	for _, state := range []string{"", "absent"} {
		fake := flatpakHost().On(infoFirefox, broken).On(flatpakRemotes, ports.Output{Stdout: "flathub\n"})

		changes, err := modules.Flatpak{Name: "org.mozilla.firefox", State: state}.Plan(context.Background(), fake)

		if err == nil || !strings.Contains(err.Error(), "flatpak[org.mozilla.firefox]: cannot tell whether it is installed: error: Failed to open /var/lib/flatpak/repo: permission denied") || len(changes) != 0 {
			t.Fatalf("state %q: got %v err=%v", state, commands(changes), err)
		}
	}
}

func TestFlatpakMissingAppIsInstalled(t *testing.T) {
	fake := flatpakHost().
		On(infoFirefox, notInstalled).
		On(flatpakRemotes, ports.Output{Stdout: "fedora\nflathub\n"})

	changes, err := modules.Flatpak{Name: "org.mozilla.firefox"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{installFirefox}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
	if changes[0].Resource != "flatpak[org.mozilla.firefox]" {
		t.Fatalf("resource %q", changes[0].Resource)
	}
}

func TestFlatpakInstalledAppHasNoChanges(t *testing.T) {
	fake := flatpakHost().On(infoFirefox, ports.Output{Stdout: "Firefox - Fast, Private & Safe Web Browser\n"})
	changes, err := modules.Flatpak{Name: "org.mozilla.firefox"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestFlatpakMissingFlathubIsAddedFirst(t *testing.T) {
	fake := flatpakHost().
		On(infoFirefox, notInstalled).
		On(flatpakRemotes, ports.Output{Stdout: "fedora\n"})

	changes, _ := modules.Flatpak{Name: "org.mozilla.firefox"}.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{addFlathub, installFirefox}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestFlatpakMissingOtherRemoteFails(t *testing.T) {
	fake := flatpakHost().
		On(infoFirefox, notInstalled).
		On(flatpakRemotes, ports.Output{Stdout: "flathub\n"})

	_, err := modules.Flatpak{Name: "org.mozilla.firefox", Remote: "mycorp"}.Plan(context.Background(), fake)

	if err == nil || !strings.Contains(err.Error(), `remote "mycorp" is not configured`) {
		t.Fatalf("got %v", err)
	}
}

func TestFlatpakWithoutFlatpakOnHostPlansInstallFromFlathub(t *testing.T) {
	fake := porttest.NewFake().On(hasFlatpak, ports.Output{ExitCode: 1})

	changes, err := modules.Flatpak{Name: "org.mozilla.firefox"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{addFlathub, installFirefox}) || !strings.Contains(changes[0].Summary, "flatpak is not on the host yet") {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestFlatpakAbsentIsUninstalledOnlyWhenInstalled(t *testing.T) {
	installed := flatpakHost().On(infoFirefox, ports.Output{Stdout: "Firefox\n"})
	changes, _ := modules.Flatpak{Name: "org.mozilla.firefox", State: "absent"}.Plan(context.Background(), installed)
	if !reflect.DeepEqual(commands(changes), []string{"flatpak uninstall --system --noninteractive -y -- 'org.mozilla.firefox'"}) {
		t.Fatalf("got %v", commands(changes))
	}

	missing := flatpakHost().On(infoFirefox, notInstalled)
	if changes, err := (modules.Flatpak{Name: "org.mozilla.firefox", State: "absent"}).Plan(context.Background(), missing); err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}

	noFlatpak := porttest.NewFake().On(hasFlatpak, ports.Output{ExitCode: 1})
	if changes, err := (modules.Flatpak{Name: "org.mozilla.firefox", State: "absent"}).Plan(context.Background(), noFlatpak); err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes without flatpak, got %v err=%v", commands(changes), err)
	}
}

func TestFlatpakRejectsInvalidInput(t *testing.T) {
	for _, f := range []modules.Flatpak{
		{Name: "firefox"},                     // not a reverse-DNS application ID
		{Name: "org.mozilla.firefox; rm -rf"}, // shell characters
		{Name: "-org.mozilla.firefox"},
		{Name: "org.mozilla.firefox", Remote: "-x"},
		{Name: "org.mozilla.firefox", State: "latest"},
	} {
		if _, err := f.Plan(context.Background(), flatpakHost()); err == nil {
			t.Errorf("%+v: expected an error", f)
		}
	}
}
