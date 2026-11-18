package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var (
	// Flatpak application IDs are reverse-DNS names with at least three parts,
	// e.g. org.mozilla.firefox.
	flatpakID     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*){2,}$`)
	flatpakRemote = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

const (
	defaultFlatpakRemote = "flathub"
	flathubURL           = "https://dl.flathub.org/repo/flathub.flatpakrepo"
	flatpakNotFound      = 1 // command -v / flatpak info: not found
)

// Flatpak manages a system-wide Flatpak application, installed from Remote
// (flathub when empty). The flathub remote is added when it is missing; any
// other remote must already be configured on the host. Flatpak itself is a
// system package: list it under packages so it is installed first.
type Flatpak struct {
	Name   string
	State  string
	Remote string
}

func (f Flatpak) ID() string { return "flatpak[" + f.Name + "]" }

func (f Flatpak) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, remote, err := f.validate()
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "command -v flatpak >/dev/null 2>&1", flatpakNotFound)
	if err != nil {
		return nil, err
	}
	if out.ExitCode != 0 {
		// Not on the host yet: nothing to remove, and on apply the packages
		// section runs first and installs it.
		if state == StateAbsent {
			return nil, nil
		}
		if remote != defaultFlatpakRemote {
			return nil, fmt.Errorf("%s: flatpak is not installed on the host and remote %q is not flathub; add flatpak to packages and configure the remote", f.ID(), remote)
		}
		return []domain.Change{f.change("install flatpak app from "+remote+" (flatpak is not on the host yet)", addFlathubCmd(), f.installCmd(remote))}, nil
	}

	out, err = run(ctx, t, "flatpak info --system -- "+q(f.Name), flatpakNotFound)
	if err != nil {
		return nil, err
	}
	// flatpak info exits 1 for "not installed" and for any other error; only
	// its "not installed" message (LC_ALL=C on the host) means the app is missing.
	if out.ExitCode != 0 && !strings.Contains(out.Stderr, " not installed") {
		return nil, fmt.Errorf("%s: cannot tell whether it is installed: %s", f.ID(), strings.TrimSpace(out.Stderr))
	}
	installed := out.ExitCode == 0
	switch {
	case state == StateAbsent && installed:
		return []domain.Change{f.change("uninstall flatpak app", "flatpak uninstall --system --noninteractive -y -- "+q(f.Name))}, nil
	case state == StateAbsent, installed:
		return nil, nil
	}

	out, err = run(ctx, t, "flatpak remotes --system --columns=name")
	if err != nil {
		return nil, err
	}
	if hasLine(out.Stdout, remote) {
		return []domain.Change{f.change("install flatpak app from "+remote, f.installCmd(remote))}, nil
	}
	if remote != defaultFlatpakRemote {
		return nil, fmt.Errorf("%s: flatpak remote %q is not configured on the host (add it with flatpak remote-add --system)", f.ID(), remote)
	}
	return []domain.Change{f.change("add flathub remote and install flatpak app", addFlathubCmd(), f.installCmd(remote))}, nil
}

func addFlathubCmd() string {
	return "flatpak remote-add --system --if-not-exists " + q(defaultFlatpakRemote) + " " + q(flathubURL)
}

func (f Flatpak) installCmd(remote string) string {
	return "flatpak install --system --noninteractive -y -- " + q(remote) + " " + q(f.Name)
}

func (f Flatpak) validate() (state, remote string, err error) {
	if !flatpakID.MatchString(f.Name) {
		return "", "", fmt.Errorf("invalid flatpak application ID %q (reverse-DNS, e.g. org.mozilla.firefox)", f.Name)
	}
	if state, err = validState(f.State); err != nil {
		return "", "", fmt.Errorf("%s: %w", f.ID(), err)
	}
	remote = f.Remote
	if remote == "" {
		remote = defaultFlatpakRemote
	}
	if !flatpakRemote.MatchString(remote) {
		return "", "", fmt.Errorf("%s: invalid flatpak remote %q", f.ID(), remote)
	}
	return state, remote, nil
}

func (f Flatpak) change(summary string, cmds ...string) domain.Change {
	return domain.Change{Resource: f.ID(), Summary: summary, Commands: cmds}
}

func hasLine(s, want string) bool {
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
