package modules_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func commands(changes []domain.Change) []string {
	var out []string
	for _, c := range changes {
		out = append(out, c.Commands...)
	}
	return out
}

func TestUserMissingIsCreatedWithShellAndGroups(t *testing.T) {
	fake := porttest.NewFake().On("getent passwd 'juan'", ports.Output{ExitCode: 2})
	u := modules.User{Name: "juan", State: "present", Shell: "/bin/bash", Groups: []string{"developers", "www-data"}}

	changes, err := u.Plan(context.Background(), fake)

	want := []string{"useradd -m -s '/bin/bash' -G 'developers,www-data' 'juan'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v, want %v", commands(changes), err, want)
	}
}

func TestUserInDesiredStateHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().
		On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1001:1001::/home/juan:/bin/bash\n"}).
		On("id -nG 'juan'", ports.Output{Stdout: "juan developers www-data\n"})
	u := modules.User{Name: "juan", State: "present", Shell: "/bin/bash", Groups: []string{"developers"}}

	changes, err := u.Plan(context.Background(), fake)

	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestUserExistingGetsShellAndMissingGroupsAppended(t *testing.T) {
	fake := porttest.NewFake().
		On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1001:1001::/home/juan:/bin/sh\n"}).
		On("id -nG 'juan'", ports.Output{Stdout: "juan\n"})
	u := modules.User{Name: "juan", State: "present", Shell: "/bin/bash", Groups: []string{"developers"}}

	changes, _ := u.Plan(context.Background(), fake)

	want := []string{"usermod -s '/bin/bash' 'juan'", "usermod -aG 'developers' 'juan'"}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v, want %v", commands(changes), want)
	}
}

func TestUserAbsentIsRemovedOnlyWhenItExists(t *testing.T) {
	present := porttest.NewFake().On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1001:1001::/home/juan:/bin/bash\n"})
	missing := porttest.NewFake().On("getent passwd 'juan'", ports.Output{ExitCode: 2})
	u := modules.User{Name: "juan", State: "absent"}

	c1, _ := u.Plan(context.Background(), present)
	c2, _ := u.Plan(context.Background(), missing)

	if !reflect.DeepEqual(commands(c1), []string{"userdel 'juan'"}) || len(c2) != 0 {
		t.Fatalf("got present=%v missing=%v", commands(c1), commands(c2))
	}
}

func TestUserRejectsUnsafeName(t *testing.T) {
	u := modules.User{Name: "juan; rm -rf /", State: "present"}
	if _, err := u.Plan(context.Background(), porttest.NewFake()); err == nil {
		t.Fatal("expected invalid name error")
	}
}
