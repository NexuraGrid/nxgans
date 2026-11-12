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

const queryNginx = "dpkg-query -W -f='${Status}|${Version}' -- 'nginx'"

func install(target string) string {
	return "DEBIAN_FRONTEND=noninteractive apt-get install -y -q -- " + target +
		" || { apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q -- " + target + "; }"
}

func TestPackageMissingIsInstalled(t *testing.T) {
	fake := porttest.NewFake().On(queryNginx, ports.Output{ExitCode: 1, Stderr: "dpkg-query: no packages found matching nginx"})

	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{install("'nginx'")}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestPackageRemovedButConfigLeftIsInstalled(t *testing.T) {
	fake := porttest.NewFake().On(queryNginx, ports.Output{Stdout: "deinstall ok config-files|1.22.1-9"})
	changes, _ := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if len(changes) != 1 {
		t.Fatalf("config-files state is not installed, got %v", commands(changes))
	}
}

func TestPackageInstalledHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	changes, err := modules.Package{Name: "nginx"}.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestPackageWrongVersionIsInstalledAtExactVersion(t *testing.T) {
	fake := porttest.NewFake().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})

	changes, _ := modules.Package{Name: "nginx", Version: "1.22.1-10"}.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{install("'nginx=1.22.1-10'")}) || !strings.Contains(changes[0].Summary, "1.22.1-9 -> 1.22.1-10") {
		t.Fatalf("got %+v", changes)
	}
}

func TestPackageRightVersionHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	changes, _ := modules.Package{Name: "nginx", Version: "1.22.1-9"}.Plan(context.Background(), fake)
	if len(changes) != 0 {
		t.Fatalf("expected no changes, got %v", commands(changes))
	}
}

func TestPackageAbsentIsRemovedOnlyWhenInstalled(t *testing.T) {
	installed := porttest.NewFake().On(queryNginx, ports.Output{Stdout: "install ok installed|1.22.1-9"})
	missing := porttest.NewFake().On(queryNginx, ports.Output{ExitCode: 1})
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
