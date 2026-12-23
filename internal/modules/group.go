package modules

import (
	"context"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Group manages the existence of a local group.
type Group struct {
	Name  string
	State string
}

func (g Group) ID() string { return "group[" + g.Name + "]" }

func (g Group) PlansTogether() bool { return true }

func (g Group) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := validName("group", g.Name); err != nil {
		return nil, err
	}
	state, err := validState(g.State)
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "getent group "+q(g.Name), getentNotFound)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0
	switch {
	case state == StatePresent && !exists:
		return []domain.Change{{Resource: g.ID(), Summary: "create group", Commands: []string{"groupadd " + q(g.Name)}}}, nil
	case state == StateAbsent && exists:
		return []domain.Change{{Resource: g.ID(), Summary: "remove group", Commands: []string{"groupdel " + q(g.Name)}}}, nil
	}
	return nil, nil
}

// GroupMembership ensures some users are members of a group and others are not.
// Users not listed in either set are left untouched. It is a separate resource
// from Group so it can run after the users it references exist.
type GroupMembership struct {
	Group      string
	Members    []string
	NotMembers []string
}

func (m GroupMembership) ID() string { return "membership[" + m.Group + "]" }

func (m GroupMembership) PlansTogether() bool { return true }

func (m GroupMembership) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "getent group "+q(m.Group), getentNotFound)
	if err != nil {
		return nil, err
	}
	current := map[string]bool{}
	if out.ExitCode == 0 {
		fields := strings.Split(strings.TrimSpace(out.Stdout), ":")
		if len(fields) == 4 && fields[3] != "" {
			current = toSet(strings.Split(fields[3], ","))
		}
	}
	var changes []domain.Change
	for _, u := range m.Members {
		if !current[u] {
			changes = append(changes, domain.Change{Resource: m.ID(), Summary: "add " + u + " to " + m.Group, Commands: []string{"gpasswd -a " + q(u) + " " + q(m.Group)}})
		}
	}
	for _, u := range m.NotMembers {
		if current[u] {
			changes = append(changes, domain.Change{Resource: m.ID(), Summary: "remove " + u + " from " + m.Group, Commands: []string{"gpasswd -d " + q(u) + " " + q(m.Group)}})
		}
	}
	return changes, nil
}

func (m GroupMembership) validate() error {
	if err := validName("group", m.Group); err != nil {
		return err
	}
	members := toSet(m.Members)
	for _, u := range append(append([]string{}, m.Members...), m.NotMembers...) {
		if err := validName("user", u); err != nil {
			return fmt.Errorf("%s: %w", m.ID(), err)
		}
	}
	for _, u := range m.NotMembers {
		if members[u] {
			return fmt.Errorf("%s: user %q is listed in both members and not_members", m.ID(), u)
		}
	}
	return nil
}
