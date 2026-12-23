package modules_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

func plansTogether(r ports.Resource) bool {
	p, ok := r.(ports.Together)
	return ok && p.PlansTogether()
}

func TestResourcesThatPlanTogether(t *testing.T) {
	for _, r := range []ports.Resource{
		modules.File{}, modules.Template{}, modules.EnvFile{}, modules.Block{},
		modules.User{}, modules.Group{}, modules.GroupMembership{}, modules.Container{},
	} {
		if !plansTogether(r) {
			t.Errorf("%T does not plan together", r)
		}
	}
	// Joined commands are POSIX sh; Windows hosts run PowerShell.
	for _, r := range []ports.Resource{
		modules.EnvFile{Windows: true}, modules.Block{Windows: true},
		modules.WinFile{}, modules.WinTemplate{}, modules.WinPackage{},
	} {
		if plansTogether(r) {
			t.Errorf("%T of a Windows host plans together", r)
		}
	}
	// A manual or on_change command depends on the rest of the run.
	if plansTogether(modules.Command{}) {
		t.Error("commands must not plan together")
	}
}

// Every kind planned in joined steps gives the report it gives on its own.
func TestPlanningTogetherGivesTheSameReport(t *testing.T) {
	host := newStubHost(t, map[string]string{
		"getent": `case "$1 $2" in
"passwd ana") echo 'ana:x:1000:1000::/home/ana:/bin/sh';;
"group dev") echo 'dev:x:2000:ana,old';;
*) exit 2;; esac`,
		"id": `echo "ana dev"`,
		// The parents of /srv/... belong to root; everything else is a regular file.
		"stat": `fmt=$2; shift 3
case "$fmt" in
'%U:%G:%a:%n') for d; do echo "root:root:755:$d"; done;;
'%f:%U:%G') echo 81a4:root:root;;
*) echo 81a4:root:root:644;; esac`,
		"docker": `case "$*" in *web*) echo "0123|running";; *broken*) echo 'cannot connect' >&2; exit 1;; esac`,
	})
	for _, name := range []string{"sh", "base64", "tr"} { // what a joined command needs
		p, err := exec.LookPath(name)
		if err != nil {
			t.Skip(name + " is not installed")
		}
		if err := os.Symlink(p, filepath.Join(host.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	missing := t.TempDir() + "/missing.env"
	set, ignore := map[string]string{"A": "1"}, []string{"B"}
	resources := []ports.Resource{
		modules.Group{Name: "dev"}, modules.Group{Name: "ops"}, modules.Group{Name: "dev", State: "absent"}, modules.Group{Name: "Bad Name"},
		modules.User{Name: "ana", Shell: "/bin/bash", Groups: []string{"dev", "ops"}}, modules.User{Name: "new"}, modules.User{Name: "ana", State: "absent"},
		modules.GroupMembership{Group: "dev", Members: []string{"ana", "new"}, NotMembers: []string{"old"}},
		modules.File{Path: "/srv/app/x", Owner: "ana", Mode: "0600"},
		modules.EnvFile{Path: missing, Set: set, Ignore: ignore}, modules.EnvFile{Path: missing + "2", Set: set, Ignore: ignore},
		modules.Block{Path: missing, Name: "one", Content: "x\n", Ignore: ignore, Report: true},
		modules.Container{Name: "web", Image: "nginx"}, modules.Container{Name: "db", Image: "postgres"}, modules.Container{Name: "broken", Image: "x"},
		modules.Container{Name: "web", State: "absent"},
	}
	var want []domain.ResourceReport
	for _, r := range resources {
		want = append(want, engine.Plan(context.Background(), "web1", host, []ports.Resource{r}).Resources...)
	}
	alone := host.ran
	host.ran = 0

	got := engine.Plan(context.Background(), "web1", host, resources).Resources

	for i := range want {
		// Errors are compared by text: they are built again on every plan.
		if g, w := errText(got[i].Err), errText(want[i].Err); g != w {
			t.Errorf("%s: error %q, want %q", want[i].Resource, g, w)
		}
		got[i].Err, want[i].Err = nil, nil
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("together: %+v\nalone:    %+v", got[i], want[i])
		}
	}
	if host.ran > 3 {
		t.Errorf("ran %d commands together (%d alone), want 3 at most", host.ran, alone)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
