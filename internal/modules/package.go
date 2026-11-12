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
	// Any package name: starts alphanumeric, never with '-', no shell characters.
	pkgName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]{0,127}$`)
	// Debian policy is stricter: lowercase only.
	debName    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}$`)
	pkgVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+~:_-]{0,127}$`)
)

const (
	detectPackageManager = "if command -v apt-get >/dev/null 2>&1; then echo apt; elif command -v dnf >/dev/null 2>&1; then echo dnf; elif command -v yum >/dev/null 2>&1; then echo yum; else exit 3; fi"
	dpkgNotFound         = 1 // dpkg-query: unknown package
	rpmNotInstalled      = 1 // rpm -q: package not installed
	aptEnv               = "DEBIAN_FRONTEND=noninteractive "
)

// Package manages a system package. The package manager is detected on each
// host: apt-get (Debian/Ubuntu), dnf, or yum (RHEL family). When Version is
// set that exact version is installed. For rpm, Version may be "VERSION" or
// "VERSION-RELEASE" (e.g. 1.20.1 or 1.20.1-14.el9).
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
	out, err := run(ctx, t, detectPackageManager, 3)
	if err != nil {
		return nil, err
	}
	manager := strings.TrimSpace(out.Stdout)
	if out.ExitCode == 3 {
		return nil, fmt.Errorf("%s: no supported package manager found on host (need apt-get, dnf or yum)", p.ID())
	}

	var installed bool
	var current string
	switch manager {
	case "apt":
		if !debName.MatchString(p.Name) {
			return nil, fmt.Errorf("invalid Debian package name %q (lowercase letters, digits, + . -)", p.Name)
		}
		installed, current, err = p.queryDpkg(ctx, t)
	case "dnf", "yum":
		installed, current, err = p.queryRpm(ctx, t)
	default:
		return nil, fmt.Errorf("%s: unexpected package manager %q", p.ID(), manager)
	}
	if err != nil {
		return nil, err
	}

	switch {
	case state == StateAbsent && installed:
		return []domain.Change{p.change("remove package "+current, p.removeCmd(manager))}, nil
	case state == StateAbsent:
		return nil, nil
	case !installed:
		summary := "install package"
		if p.Version != "" {
			summary += " " + p.Version
		}
		return []domain.Change{p.change(summary, p.installCmd(manager))}, nil
	case p.Version != "" && !sameVersion(manager, p.Version, current):
		return []domain.Change{p.change(fmt.Sprintf("change version %s -> %s", current, p.Version), p.installCmd(manager))}, nil
	}
	return nil, nil
}

func (p Package) queryDpkg(ctx context.Context, t ports.Transport) (bool, string, error) {
	out, err := run(ctx, t, "dpkg-query -W -f='${Status}|${Version}' -- "+q(p.Name), dpkgNotFound)
	if err != nil || out.ExitCode != 0 {
		return false, "", err
	}
	status, version, _ := strings.Cut(strings.TrimSpace(out.Stdout), "|")
	fields := strings.Fields(status)
	return len(fields) == 3 && fields[2] == "installed", version, nil
}

func (p Package) queryRpm(ctx context.Context, t ports.Transport) (bool, string, error) {
	out, err := run(ctx, t, `rpm -q --qf '%{VERSION}-%{RELEASE}\n' -- `+q(p.Name), rpmNotInstalled)
	if err != nil || out.ExitCode != 0 {
		return false, "", err
	}
	// Several lines when more than one arch is installed: use the first.
	first, _, _ := strings.Cut(strings.TrimSpace(out.Stdout), "\n")
	return true, first, nil
}

// sameVersion compares the desired version with the installed one. For rpm a
// version without release ("1.20.1") matches any release of it.
func sameVersion(manager, want, current string) bool {
	if want == current {
		return true
	}
	if manager == "apt" || strings.Contains(want, "-") {
		return false
	}
	version, _, _ := strings.Cut(current, "-")
	return version == want
}

func (p Package) installCmd(manager string) string {
	if manager == "apt" {
		target := p.Name
		if p.Version != "" {
			target += "=" + p.Version
		}
		// Retry once after refreshing the lists, so hosts with stale or empty
		// lists still install without running apt-get update on every apply.
		cmd := aptEnv + "apt-get install -y -q -- " + q(target)
		return cmd + " || { apt-get update -q && " + cmd + "; }"
	}
	target := p.Name
	if p.Version != "" {
		target += "-" + p.Version
	}
	return manager + " install -y -q -- " + q(target) // dnf/yum refresh metadata themselves
}

func (p Package) removeCmd(manager string) string {
	if manager == "apt" {
		return aptEnv + "apt-get remove -y -q -- " + q(p.Name)
	}
	return manager + " remove -y -q -- " + q(p.Name)
}

func (p Package) validate() (string, error) {
	if !pkgName.MatchString(p.Name) {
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
		if !pkgVersion.MatchString(p.Version) {
			return "", fmt.Errorf("%s: invalid version %q", p.ID(), p.Version)
		}
	}
	return state, nil
}

func (p Package) change(summary, cmd string) domain.Change {
	return domain.Change{Resource: p.ID(), Summary: summary, Commands: []string{cmd}}
}
