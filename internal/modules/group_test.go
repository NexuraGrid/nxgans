package modules_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func TestGroupMissingIsCreated(t *testing.T) {
	fake := porttest.NewFake().On("getent group 'developers'", ports.Output{ExitCode: 2})
	changes, err := modules.Group{Name: "developers", State: "present"}.Plan(context.Background(), fake)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"groupadd 'developers'"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestGroupAbsentIsDeletedOnlyWhenItExists(t *testing.T) {
	fake := porttest.NewFake().On("getent group 'old'", ports.Output{Stdout: "old:x:1005:\n"})
	changes, _ := modules.Group{Name: "old", State: "absent"}.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"groupdel 'old'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestGroupMembershipRemovesUserFromDocker(t *testing.T) {
	fake := porttest.NewFake().On("getent group 'docker'", ports.Output{Stdout: "docker:x:999:juan,admin\n"})
	m := modules.GroupMembership{Group: "docker", Members: []string{"admin"}, NotMembers: []string{"juan"}}

	changes, err := m.Plan(context.Background(), fake)

	if err != nil || !reflect.DeepEqual(commands(changes), []string{"gpasswd -d 'juan' 'docker'"}) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestGroupMembershipInDesiredStateHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On("getent group 'docker'", ports.Output{Stdout: "docker:x:999:admin\n"})
	m := modules.GroupMembership{Group: "docker", Members: []string{"admin"}, NotMembers: []string{"juan"}}
	changes, _ := m.Plan(context.Background(), fake)
	if len(changes) != 0 {
		t.Fatalf("expected no changes, got %v", commands(changes))
	}
}

func TestGroupMembershipAddsMissingMember(t *testing.T) {
	fake := porttest.NewFake().On("getent group 'developers'", ports.Output{Stdout: "developers:x:1002:\n"})
	m := modules.GroupMembership{Group: "developers", Members: []string{"juan"}}
	changes, _ := m.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"gpasswd -a 'juan' 'developers'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestGroupMembershipRejectsListingUserInBothSets(t *testing.T) {
	m := modules.GroupMembership{Group: "docker", Members: []string{"juan"}, NotMembers: []string{"juan"}}
	if _, err := m.Plan(context.Background(), porttest.NewFake()); err == nil {
		t.Fatal("expected contradiction error")
	}
}
