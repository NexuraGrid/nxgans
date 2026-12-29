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
	debName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,127}$`)
	// Arch names are lowercase too, and may also contain '_'.
	archName   = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,127}$`)
	pkgVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+~:_-]{0,127}$`)
)

const (
	detectPackageManager = "if command -v apt-get >/dev/null 2>&1; then echo apt; elif command -v dnf >/dev/null 2>&1; then echo dnf; elif command -v yum >/dev/null 2>&1; then echo yum; elif command -v pacman >/dev/null 2>&1; then echo pacman; elif command -v zypper >/dev/null 2>&1; then echo zypper; elif command -v apk >/dev/null 2>&1; then echo apk; else exit 3; fi"
	packageNotInstalled  = 1 // exit code of every packageQueryCmd for a package that is not installed
	// zypper exits 102 (reboot needed) or 103 (restart zypper) after a
	// successful install or removal; any other non-zero code is a failure.
	zypperDone = ` || { rc=$?; [ "$rc" -eq 102 ] || [ "$rc" -eq 103 ] || exit "$rc"; }`
	aptEnv     = "DEBIAN_FRONTEND=noninteractive "
)

// packageQueryCmd is the command of each package manager that prints the
// installed version of the package given as its last argument.
var packageQueryCmd = map[string]string{
	"apt":    "dpkg-query -W -f='${Status}|${Version}' -- ",
	"dnf":    rpmQuery,
	"yum":    rpmQuery,
	"zypper": rpmQuery,
	"pacman": "pacman -Q -- ",
	"apk":    "apk info -e -- ",
}

const rpmQuery = `rpm -q --qf '%{VERSION}-%{RELEASE}\n' -- `

// packageQuery is the query of one package, "" for an unknown manager.
func packageQuery(manager, name string) string {
	cmd, ok := packageQueryCmd[manager]
	if !ok {
		return ""
	}
	return cmd + q(name)
}

// Package manages a system package. The package manager is detected on each
// host: apt-get (Debian/Ubuntu), dnf, yum (RHEL family), zypper (openSUSE),
// pacman (Arch family), or apk (Alpine). When Version is set that exact
// version is installed. For rpm (dnf, yum, zypper), Version may be "VERSION"
// or "VERSION-RELEASE" (e.g. 1.20.1 or 1.20.1-14.el9). pacman and apk only
// install the repository version, so Version is refused on those hosts.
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
		return nil, fmt.Errorf("%s: no supported package manager found on host (need apt-get, dnf, yum, zypper, pacman or apk)", p.ID())
	}

	var installed bool
	var current string
	switch manager {
	case "apt":
		if !debName.MatchString(p.Name) {
			return nil, fmt.Errorf("invalid Debian package name %q (lowercase letters, digits, + . -)", p.Name)
		}
		installed, current, err = p.queryDpkg(ctx, t)
	case "dnf", "yum", "zypper":
		installed, current, err = p.queryRpm(ctx, t)
	case "pacman":
		if !archName.MatchString(p.Name) {
			return nil, fmt.Errorf("invalid Arch package name %q (lowercase letters, digits, + . _ -)", p.Name)
		}
		if p.Version != "" {
			return nil, fmt.Errorf("%s: pacman cannot pin a version (it only installs the repository version); remove version for this host", p.ID())
		}
		installed, current, err = p.queryPacman(ctx, t)
	case "apk":
		if p.Version != "" {
			return nil, fmt.Errorf("%s: apk cannot pin a version (it only installs the repository version); remove version for this host", p.ID())
		}
		installed, err = p.queryApk(ctx, t)
	default:
		return nil, fmt.Errorf("%s: unexpected package manager %q", p.ID(), manager)
	}
	if err != nil {
		return nil, err
	}

	switch {
	case state == StateAbsent && installed:
		return []domain.Change{p.change(strings.TrimSpace("remove package "+current), p.removeCmd(manager))}, nil
	case state == StateAbsent:
		return nil, nil
	case !installed:
		if err := p.checkAvailable(ctx, t, manager); err != nil {
			return nil, err
		}
		summary := "install package"
		if p.Version != "" {
			summary += " " + p.Version
		}
		install := p.change(summary, p.installCmd(manager))
		install.Merge = p.merge(manager)
		return []domain.Change{install}, nil
	case p.Version != "" && !sameVersion(manager, p.Version, current):
		return []domain.Change{p.change(fmt.Sprintf("change version %s -> %s", current, p.Version), p.installCmd(manager))}, nil
	}
	return nil, nil
}

func (p Package) queryDpkg(ctx context.Context, t ports.Transport) (bool, string, error) {
	out, err := run(ctx, t, packageQuery("apt", p.Name), packageNotInstalled)
	if err != nil || out.ExitCode != 0 {
		return false, "", err
	}
	status, version, _ := strings.Cut(strings.TrimSpace(out.Stdout), "|")
	fields := strings.Fields(status)
	return len(fields) == 3 && fields[2] == "installed", version, nil
}

func (p Package) queryRpm(ctx context.Context, t ports.Transport) (bool, string, error) {
	out, err := run(ctx, t, rpmQuery+q(p.Name), packageNotInstalled)
	if err != nil || out.ExitCode != 0 {
		return false, "", err
	}
	// Several lines when more than one arch is installed: use the first.
	first, _, _ := strings.Cut(strings.TrimSpace(out.Stdout), "\n")
	return true, first, nil
}

func (p Package) queryPacman(ctx context.Context, t ports.Transport) (bool, string, error) {
	out, err := run(ctx, t, packageQuery("pacman", p.Name), packageNotInstalled)
	if err != nil || out.ExitCode != 0 {
		return false, "", err
	}
	// "nginx 1.26.2-1"
	fields := strings.Fields(out.Stdout)
	if len(fields) < 2 {
		return true, "", nil
	}
	return true, fields[1], nil
}

func (p Package) queryApk(ctx context.Context, t ports.Transport) (bool, error) {
	out, err := run(ctx, t, packageQuery("apk", p.Name), packageNotInstalled)
	if err != nil {
		return false, err
	}
	return out.ExitCode == 0, nil
}

// checkAvailable fails when the package manager is sure that no repository
// has the package, so a wrong name shows up in plan instead of in apply. Each
// check only says "no" when the lists, databases or indexes it reads are
// there; anything it cannot tell (no lists yet, an error, yum) lets the
// install go ahead as before. Version pins are not checked.
func (p Package) checkAvailable(ctx context.Context, t ports.Transport, manager string) error {
	n := q(p.Name)
	var cmd, why string
	switch manager {
	case "apt":
		// apt-cache policy prints nothing for a name apt does not know, but
		// also for every name while the lists are empty (never updated).
		cmd = `if [ -n "$(apt-cache policy -- ` + n + ` 2>/dev/null)" ]; then exit 0; fi; for f in /var/lib/apt/lists/*_Packages*; do if [ -e "$f" ]; then exit 4; fi; done`
		why = "not found in the apt package lists (check the name; if it was added recently, run apt-get update on the host)"
	case "dnf":
		// --whatprovides also finds names other packages provide (vim -> vim-enhanced).
		// dnf5 refuses "--" here; the name never starts with '-' (validated).
		cmd = `out=$(dnf -q repoquery --whatprovides ` + n + ` 2>/dev/null) || exit 0; if [ -z "$out" ]; then exit 4; fi`
		why = "no dnf repository provides it (check the name)"
	case "zypper":
		// 104: no package matched (ZYPPER_EXIT_INF_CAP_NOT_FOUND).
		cmd = `zypper --non-interactive --quiet search --match-exact --provides -- ` + n + ` >/dev/null 2>&1; if [ "$?" -eq 104 ]; then exit 4; fi`
		why = "no zypper repository provides it (check the name; zypper refresh updates the repositories)"
	case "pacman":
		// -Sp resolves names, groups (xorg) and provides (sh -> bash) without installing.
		cmd = `for f in /var/lib/pacman/sync/*.db; do if [ -e "$f" ]; then err=$(LC_ALL=C pacman -Sp --print-format %n -- ` + n + ` 2>&1 >/dev/null) && exit 0; case "$err" in *"target not found"*) exit 4;; esac; exit 0; fi; done`
		why = "not found in the pacman sync databases (check the name; a full pacman -Syu updates them)"
	case "apk":
		cmd = `for f in /var/cache/apk/APKINDEX.*.tar.gz; do if [ -e "$f" ]; then err=$(LC_ALL=C apk add --simulate --no-progress -- ` + n + ` 2>&1 >/dev/null) && exit 0; case "$err" in *"(no such package)"*) exit 4;; esac; exit 0; fi; done`
		why = "not found in the apk indexes (check the name; if it was added recently, run apk update on the host)"
	default: // yum: no reliable read-only check on every version
		return nil
	}
	out, err := run(ctx, t, cmd, 4)
	if err != nil {
		return err
	}
	if out.ExitCode == 4 {
		return fmt.Errorf("%s: %s", p.ID(), why)
	}
	return nil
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
	switch manager {
	case "zypper":
		if p.Version != "" {
			// --oldpackage allows going down to the pinned version.
			return "zypper --non-interactive install --oldpackage -- " + q(p.Name+"="+p.Version) + zypperDone
		}
		return "zypper --non-interactive install -- " + q(p.Name) + zypperDone
	case "apk":
		return "apk add --no-progress -- " + q(p.Name)
	}
	if manager == "pacman" {
		// No -y: refreshing only the sync database and then installing is a
		// partial upgrade, which Arch does not support.
		return "pacman -S --noconfirm --needed -- " + q(p.Name)
	}
	target := p.Name
	if p.Version != "" {
		target += "-" + p.Version
	}
	return manager + " install -y -q -- " + q(target) // dnf/yum refresh metadata themselves
}

// merge is how the install of p joins the installs of other packages. A
// pinned version keeps its own command. So does yum, which can exit 0 without
// installing a name it does not have, and apk and zypper, which count a package
// whose install script failed as installed.
func (p Package) merge(manager string) domain.Merge {
	if p.Version != "" || manager != "apt" && manager != "dnf" && manager != "pacman" {
		return domain.Merge{}
	}
	item := q(p.Name)
	return domain.Merge{Command: strings.ReplaceAll(p.installCmd(manager), item, domain.MergeItems), Item: item}
}

func (p Package) removeCmd(manager string) string {
	switch manager {
	case "pacman":
		return "pacman -R --noconfirm -- " + q(p.Name)
	case "zypper":
		return "zypper --non-interactive remove -- " + q(p.Name) + zypperDone
	case "apk":
		return "apk del --no-progress -- " + q(p.Name)
	}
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
