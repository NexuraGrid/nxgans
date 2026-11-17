package modules_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// availableNginx is the check that nginx can be installed with manager. It
// exits 4 only when the manager is sure no repository has it.
func availableNginx(manager string) string {
	switch manager {
	case "apt":
		return `if [ -n "$(apt-cache policy -- 'nginx' 2>/dev/null)" ]; then exit 0; fi; for f in /var/lib/apt/lists/*_Packages*; do if [ -e "$f" ]; then exit 4; fi; done`
	case "dnf":
		return `out=$(dnf -q repoquery --whatprovides 'nginx' 2>/dev/null) || exit 0; if [ -z "$out" ]; then exit 4; fi`
	case "zypper":
		return `zypper --non-interactive --quiet search --match-exact --provides -- 'nginx' >/dev/null 2>&1; if [ "$?" -eq 104 ]; then exit 4; fi`
	case "pacman":
		return `for f in /var/lib/pacman/sync/*.db; do if [ -e "$f" ]; then err=$(LC_ALL=C pacman -Sp --print-format %n -- 'nginx' 2>&1 >/dev/null) && exit 0; case "$err" in *"target not found"*) exit 4;; esac; exit 0; fi; done`
	case "apk":
		return `for f in /var/cache/apk/APKINDEX.*.tar.gz; do if [ -e "$f" ]; then err=$(LC_ALL=C apk add --simulate --no-progress -- 'nginx' 2>&1 >/dev/null) && exit 0; case "$err" in *"(no such package)"*) exit 4;; esac; exit 0; fi; done`
	}
	return ""
}

func TestPackageNotInAnyRepositoryFailsInPlan(t *testing.T) {
	cases := []struct {
		manager, installed, want string
	}{
		{"apt", queryNginx, "package[nginx]: not found in the apt package lists (check the name; if it was added recently, run apt-get update on the host)"},
		{"dnf", rpmNginx, "package[nginx]: no dnf repository provides it (check the name)"},
		{"zypper", rpmNginx, "package[nginx]: no zypper repository provides it (check the name; zypper refresh updates the repositories)"},
		{"pacman", pacNginx, "package[nginx]: not found in the pacman sync databases (check the name; a full pacman -Syu updates them)"},
		{"apk", apkNginx, "package[nginx]: not found in the apk indexes (check the name; if it was added recently, run apk update on the host)"},
	}
	for _, c := range cases {
		t.Run(c.manager, func(t *testing.T) {
			fake := rpmHost(c.manager).On(c.installed, ports.Output{ExitCode: 1}).On(availableNginx(c.manager), ports.Output{ExitCode: 4})

			changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

			if err == nil || err.Error() != c.want || len(changes) != 0 {
				t.Fatalf("got %v err=%v, want %q", commands(changes), err, c.want)
			}
		})
	}
}

func TestPackageWithPinnedVersionNotInAnyRepositoryFailsInPlan(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{ExitCode: 1}).On(availableNginx("apt"), ports.Output{ExitCode: 4})

	_, err := modules.Package{Name: "nginx", Version: "1.22.1-9"}.Plan(context.Background(), fake)

	if err == nil || !strings.Contains(err.Error(), "not found in the apt package lists") {
		t.Fatalf("err=%v", err)
	}
}

func TestPackageAvailabilityIsNotCheckedOnYum(t *testing.T) {
	fake := rpmHost("yum").On(rpmNginx, ports.Output{ExitCode: 1})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
	for _, cmd := range fake.Ran {
		if strings.Contains(cmd, "exit 4") {
			t.Fatalf("yum has no reliable check, ran %q", cmd)
		}
	}
}

func TestPackageAvailabilityIsOnlyCheckedForInstalls(t *testing.T) {
	cases := []struct {
		name string
		pkg  modules.Package
		out  ports.Output
	}{
		{"installed", modules.Package{Name: "nginx"}, ports.Output{Stdout: "install ok installed|1.22.1-9"}},
		{"version change", modules.Package{Name: "nginx", Version: "1.22.1-10"}, ports.Output{Stdout: "install ok installed|1.22.1-9"}},
		{"absent", modules.Package{Name: "nginx", State: "absent"}, ports.Output{ExitCode: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := aptHost().On(queryNginx, c.out).On(availableNginx("apt"), ports.Output{ExitCode: 4})

			if _, err := c.pkg.Plan(context.Background(), fake); err != nil {
				t.Fatalf("err=%v", err)
			}
			for _, cmd := range fake.Ran {
				if cmd == availableNginx("apt") {
					t.Fatal("availability must only be checked before an install")
				}
			}
		})
	}
}
