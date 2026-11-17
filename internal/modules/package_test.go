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
	queryNginx = "dpkg-query -W -f='${Status}|${Version}' -- 'nginx'"
	detectPM   = "if command -v apt-get >/dev/null 2>&1; then echo apt; elif command -v dnf >/dev/null 2>&1; then echo dnf; elif command -v yum >/dev/null 2>&1; then echo yum; elif command -v pacman >/dev/null 2>&1; then echo pacman; elif command -v zypper >/dev/null 2>&1; then echo zypper; elif command -v apk >/dev/null 2>&1; then echo apk; else exit 3; fi"
	rpmNginx   = "rpm -q --qf '%{VERSION}-%{RELEASE}\\n' -- 'nginx'"
	pacNginx   = "pacman -Q -- 'nginx'"
)

// aptHost returns a fake Debian host.
func aptHost() *porttest.FakeTransport {
	return porttest.NewFake().On(detectPM, ports.Output{Stdout: "apt\n"}).On(availableNginx("apt"), ports.Output{})
}

// rpmHost returns a fake RHEL-family host using manager (dnf or yum).
func rpmHost(manager string) *porttest.FakeTransport {
	return porttest.NewFake().On(detectPM, ports.Output{Stdout: manager + "\n"}).On(availableNginx(manager), ports.Output{})
}

func install(target string) string {
	return "DEBIAN_FRONTEND=noninteractive apt-get install -y -q -- " + target +
		" || { apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q -- " + target + "; }"
}

func TestPackageMissingIsInstalled(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{ExitCode: 1, Stderr: "dpkg-query: no packages found matching nginx"})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{install("'nginx'")}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackageRemovedButConfigLeftIsInstalled(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{Stdout: "deinstall ok config-files|1.22.1-9"})
	changes, _ := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if len(changes) != 1 {
		t.Fatalf("config-files state is not installed, got %v", commands(changes))
	}
}

func TestPackageInstalledHasNoChanges(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackageWrongVersionIsInstalledAtExactVersion(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})

	changes, _ := modules.Package{Name: "nginx", Version: "1.22.1-10"}.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{install("'nginx=1.22.1-10'")}) || !strings.Contains(changes[0].Summary, "1.22.1-9 -> 1.22.1-10") {
		t.Fatalf("got %+v", changes)
	}
}

func TestPackageRightVersionHasNoChanges(t *testing.T) {
	fake := aptHost().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	changes, _ := modules.Package{Name: "nginx", Version: "1.22.1-9"}.Plan(context.Background(), fake)
	if len(changes) != 0 {
		t.Fatalf("expected no changes, got %v", commands(changes))
	}
}

func TestPackageAbsentIsRemovedOnlyWhenInstalled(t *testing.T) {
	installed := aptHost().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	missing := aptHost().On(queryNginx, ports.Output{ExitCode: 1})
	p := modules.Package{Name: "nginx", State: "absent"}

	c1, _ := p.Plan(context.Background(), installed)
	c2, _ := p.Plan(context.Background(), missing)

	want := []string{"DEBIAN_FRONTEND=noninteractive apt-get remove -y -q -- 'nginx'"}
	if !reflect.DeepEqual(commands(c1), want) || len(c2) != 0 {
		t.Fatalf("installed=%v missing=%v", commands(c1), commands(c2))
	}
}

func TestPackageRejectsInvalidInput(t *testing.T) {
	bad := []modules.Package{
		{Name: "nginx; rm -rf /"},
		{Name: "-oAPT::Get=x"},
		{Name: "Nginx"},
		{Name: "nginx", Version: "1.0 && reboot"},
		{Name: "nginx", State: "absent", Version: "1.0"},
	}
	for _, p := range bad {
		if _, err := p.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Fatalf("expected validation error for %+v", p)
		}
	}
}

func TestPackageOnDnfHostIsInstalledWithDnf(t *testing.T) {
	fake := rpmHost("dnf").On(rpmNginx, ports.Output{ExitCode: 1, Stdout: "package nginx is not installed\n"})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{"dnf install -y -q -- 'nginx'"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackageOnYumHostUsesYum(t *testing.T) {
	fake := rpmHost("yum").On(rpmNginx, ports.Output{ExitCode: 1})
	changes, _ := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"yum install -y -q -- 'nginx'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestPackageRpmInstalledHasNoChanges(t *testing.T) {
	fake := rpmHost("dnf").On(rpmNginx, ports.Output{Stdout: "1.20.1-14.el9\n"})
	for _, v := range []string{"", "1.20.1", "1.20.1-14.el9"} {
		changes, err := modules.Package{Name: "nginx", Version: v}.Plan(context.Background(), fake)
		if err != nil || len(changes) != 0 {
			t.Fatalf("version %q: expected no changes, got %v err=%v", v, commands(changes), err)
		}
	}
}

func TestPackageRpmWrongVersionIsInstalledAtVersion(t *testing.T) {
	fake := rpmHost("dnf").On(rpmNginx, ports.Output{Stdout: "1.20.1-14.el9\n"})
	changes, _ := modules.Package{Name: "nginx", Version: "1.20.1-10.el9"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"dnf install -y -q -- 'nginx-1.20.1-10.el9'"}) || !strings.Contains(changes[0].Summary, "1.20.1-14.el9 -> 1.20.1-10.el9") {
		t.Fatalf("got %+v", changes)
	}
}

func TestPackageRpmAbsentIsRemoved(t *testing.T) {
	fake := rpmHost("dnf").On(rpmNginx, ports.Output{Stdout: "1.20.1-14.el9\n"})
	changes, _ := modules.Package{Name: "nginx", State: "absent"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"dnf remove -y -q -- 'nginx'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestPackageRpmAllowsUppercaseNames(t *testing.T) {
	fake := rpmHost("dnf").On("rpm -q --qf '%{VERSION}-%{RELEASE}\\n' -- 'NetworkManager'", ports.Output{Stdout: "1.46.0-1.el9\n"})
	if _, err := (modules.Package{Name: "NetworkManager"}).Plan(context.Background(), fake); err != nil {
		t.Fatalf("got %v", err)
	}
}

func TestPackageUnknownPackageManagerFails(t *testing.T) {
	fake := porttest.NewFake().On(detectPM, ports.Output{ExitCode: 3})
	_, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if err == nil || !strings.Contains(err.Error(), "apt-get, dnf, yum, zypper, pacman or apk") {
		t.Fatalf("got %v", err)
	}
}

func TestPackageAptHostRejectsUppercaseName(t *testing.T) {
	_, err := modules.Package{Name: "Nginx"}.Plan(context.Background(), aptHost())
	if err == nil || !strings.Contains(err.Error(), "invalid Debian package name") {
		t.Fatalf("got %v", err)
	}
}

// pacmanHost returns a fake Arch-family host.
func pacmanHost() *porttest.FakeTransport {
	return porttest.NewFake().On(detectPM, ports.Output{Stdout: "pacman\n"}).On(availableNginx("pacman"), ports.Output{})
}

func TestPackageOnPacmanHostIsInstalledWithPacman(t *testing.T) {
	fake := pacmanHost().On(pacNginx, ports.Output{ExitCode: 1, Stderr: "error: package 'nginx' was not found\n"})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	want := []string{"pacman -S --noconfirm --needed -- 'nginx'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackagePacmanInstalledHasNoChanges(t *testing.T) {
	fake := pacmanHost().On(pacNginx, ports.Output{Stdout: "nginx 1.26.2-1\n"})
	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackagePacmanAbsentIsRemoved(t *testing.T) {
	fake := pacmanHost().On(pacNginx, ports.Output{Stdout: "nginx 1.26.2-1\n"})

	changes, _ := modules.Package{Name: "nginx", State: "absent"}.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{"pacman -R --noconfirm -- 'nginx'"}) || !strings.Contains(changes[0].Summary, "1.26.2-1") {
		t.Fatalf("got %+v", changes)
	}
}

func TestPackagePacmanAbsentNotInstalledHasNoChanges(t *testing.T) {
	fake := pacmanHost().On(pacNginx, ports.Output{ExitCode: 1})
	changes, err := modules.Package{Name: "nginx", State: "absent"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackagePacmanRejectsVersion(t *testing.T) {
	fake := pacmanHost().On(pacNginx, ports.Output{Stdout: "nginx 1.26.2-1\n"})
	_, err := modules.Package{Name: "nginx", Version: "1.26.2-1"}.Plan(context.Background(), fake)
	if err == nil || !strings.Contains(err.Error(), "pacman cannot pin a version") {
		t.Fatalf("got %v", err)
	}
}

func TestPackagePacmanRejectsUppercaseName(t *testing.T) {
	_, err := modules.Package{Name: "Nginx"}.Plan(context.Background(), pacmanHost())
	if err == nil || !strings.Contains(err.Error(), "invalid Arch package name") {
		t.Fatalf("got %v", err)
	}
}

// zypperOK tolerates the "done, but reboot/restart" exit codes of zypper.
func zypperOK(cmd string) string {
	return cmd + ` || { rc=$?; [ "$rc" -eq 102 ] || [ "$rc" -eq 103 ] || exit "$rc"; }`
}

func TestPackageOnZypperHostIsInstalledWithZypper(t *testing.T) {
	fake := rpmHost("zypper").On(rpmNginx, ports.Output{ExitCode: 1})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	want := []string{zypperOK("zypper --non-interactive install -- 'nginx'")}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackageZypperWrongVersionIsInstalledAtVersion(t *testing.T) {
	fake := rpmHost("zypper").On(rpmNginx, ports.Output{Stdout: "1.21.5-150600.1.2\n"})

	changes, _ := modules.Package{Name: "nginx", Version: "1.20.1"}.Plan(context.Background(), fake)

	want := []string{zypperOK("zypper --non-interactive install --oldpackage -- 'nginx=1.20.1'")}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestPackageZypperRightVersionHasNoChanges(t *testing.T) {
	fake := rpmHost("zypper").On(rpmNginx, ports.Output{Stdout: "1.21.5-150600.1.2\n"})
	changes, err := modules.Package{Name: "nginx", Version: "1.21.5"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackageZypperAbsentIsRemoved(t *testing.T) {
	fake := rpmHost("zypper").On(rpmNginx, ports.Output{Stdout: "1.21.5-150600.1.2\n"})
	changes, _ := modules.Package{Name: "nginx", State: "absent"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{zypperOK("zypper --non-interactive remove -- 'nginx'")}) {
		t.Fatalf("got %v", commands(changes))
	}
}

const apkNginx = "apk info -e -- 'nginx'"

func apkHost() *porttest.FakeTransport {
	return porttest.NewFake().On(detectPM, ports.Output{Stdout: "apk\n"}).On(availableNginx("apk"), ports.Output{})
}

func TestPackageOnApkHostIsInstalledWithApk(t *testing.T) {
	fake := apkHost().On(apkNginx, ports.Output{ExitCode: 1})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{"apk add --no-progress -- 'nginx'"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackageApkInstalledHasNoChanges(t *testing.T) {
	fake := apkHost().On(apkNginx, ports.Output{Stdout: "nginx\n"})
	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackageApkAbsentIsRemoved(t *testing.T) {
	fake := apkHost().On(apkNginx, ports.Output{Stdout: "nginx\n"})
	changes, _ := modules.Package{Name: "nginx", State: "absent"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"apk del --no-progress -- 'nginx'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestPackageApkRejectsVersion(t *testing.T) {
	_, err := modules.Package{Name: "nginx", Version: "1.26.2-r0"}.Plan(context.Background(), apkHost())
	if err == nil || !strings.Contains(err.Error(), "apk cannot pin a version") {
		t.Fatalf("got %v", err)
	}
}
