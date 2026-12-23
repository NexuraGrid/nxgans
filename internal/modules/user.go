package modules

import (
	"context"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// User manages a local OS account. Groups are supplementary groups the user
// must belong to; membership in other groups is left untouched (use
// GroupMembership.NotMembers to remove it).
type User struct {
	Name   string
	State  string
	Shell  string
	Groups []string
}

func (u User) ID() string { return "user[" + u.Name + "]" }

func (u User) PlansTogether() bool { return true }

func (u User) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := u.validate()
	if err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "getent passwd "+q(u.Name), getentNotFound)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0

	switch {
	case state == StateAbsent && exists:
		return []domain.Change{u.change("remove user", "userdel "+q(u.Name))}, nil
	case state == StateAbsent:
		return nil, nil
	case !exists:
		return []domain.Change{u.change("create user", u.useradd())}, nil
	}
	return u.planExisting(ctx, t, out.Stdout)
}

func (u User) validate() (string, error) {
	if err := validName("user", u.Name); err != nil {
		return "", err
	}
	for _, g := range u.Groups {
		if err := validName("group", g); err != nil {
			return "", fmt.Errorf("%s: %w", u.ID(), err)
		}
	}
	return validState(u.State)
}

func (u User) useradd() string {
	cmd := "useradd -m"
	if u.Shell != "" {
		cmd += " -s " + q(u.Shell)
	}
	if len(u.Groups) > 0 {
		cmd += " -G " + q(strings.Join(u.Groups, ","))
	}
	return cmd + " " + q(u.Name)
}

func (u User) planExisting(ctx context.Context, t ports.Transport, passwd string) ([]domain.Change, error) {
	var changes []domain.Change
	fields := strings.Split(strings.TrimSpace(passwd), ":")
	if u.Shell != "" && len(fields) == 7 && fields[6] != u.Shell {
		changes = append(changes, u.change(fmt.Sprintf("change shell %s -> %s", fields[6], u.Shell), "usermod -s "+q(u.Shell)+" "+q(u.Name)))
	}
	if len(u.Groups) == 0 {
		return changes, nil
	}
	out, err := run(ctx, t, "id -nG "+q(u.Name))
	if err != nil {
		return nil, err
	}
	current := toSet(strings.Fields(out.Stdout))
	var missing []string
	for _, g := range u.Groups {
		if !current[g] {
			missing = append(missing, g)
		}
	}
	if len(missing) > 0 {
		joined := strings.Join(missing, ",")
		changes = append(changes, u.change("add to groups "+joined, "usermod -aG "+q(joined)+" "+q(u.Name)))
	}
	return changes, nil
}

func (u User) change(summary, cmd string) domain.Change {
	return domain.Change{Resource: u.ID(), Summary: summary, Commands: []string{cmd}}
}
