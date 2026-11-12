package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Debian policy: package names are lowercase alphanumerics plus + - . and
// start with an alphanumeric; versions use alphanumerics plus . + ~ : -.
var (
	debName    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}$`)
	debVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+~:-]{0,127}$`)
)

// dpkg-query exits with 1 when the package is unknown.
const dpkgNotFound = 1

const aptEnv = "DEBIAN_FRONTEND=noninteractive "

// Package manages a system package with apt (Debian/Ubuntu). When Version is
// set the exact version is installed (allowing downgrades is up to apt).
type Package struct {
	Name    string
	State   string
	Version string
}

func (p Package) ID() string { return "package[" + p.Name + "]" }

func (p Package) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := p.validate()
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "dpkg-query -W -f='${Status}|${Version}' -- "+q(p.Name), dpkgNotFound)
	if err != nil {
		return nil, err
	}
	installed, current := false, ""
	if out.ExitCode == 0 {
		status, version, _ := strings.Cut(strings.TrimSpace(out.Stdout), "|")
		fields := strings.Fields(status)
		installed = len(fields) == 3 && fields[2] == "installed"
		current = version
	}

	switch {
	case state == StateAbsent && installed:
		return []domain.Change{p.change("remove package "+current, aptEnv+"apt-get remove -y -q -- "+q(p.Name))}, nil
	case state == StateAbsent:
		return nil, nil
	case !installed:
		summary := "install package"
		if p.Version != "" {
			summary += " " + p.Version
		}
		return []domain.Change{p.change(summary, p.install())}, nil
	case p.Version != "" && p.Version != current:
		return []domain.Change{p.change(fmt.Sprintf("change version %s -> %s", current, p.Version), p.install())}, nil
	}
	return nil, nil
}

// install retries once after refreshing the package lists, so a host with
// stale or empty lists (fresh images) still installs, without running
// apt-get update on every apply.
func (p Package) install() string {
	target := p.Name
	if p.Version != "" {
		target += "=" + p.Version
	}
	cmd := aptEnv + "apt-get install -y -q -- " + q(target)
	return cmd + " || { apt-get update -q && " + cmd + "; }"
}

func (p Package) validate() (string, error) {
	if !debName.MatchString(p.Name) {
		return "", fmt.Errorf("invalid package name %q", p.Name)
	}
	state, err := validState(p.State)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p.ID(), err)
	}
	if p.Version != "" {
		if state == StateAbsent {
			return "", fmt.Errorf("%s: version cannot be set when state is absent", p.ID())
		}
		if !debVersion.MatchString(p.Version) {
			return "", fmt.Errorf("%s: invalid version %q", p.ID(), p.Version)
		}
	}
	return state, nil
}

func (p Package) change(summary, cmd string) domain.Change {
	return domain.Change{Resource: p.ID(), Summary: summary, Commands: []string{cmd}}
}
