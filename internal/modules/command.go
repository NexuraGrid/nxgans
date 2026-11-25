package modules

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var commandName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Command runs a shell command on the host, only when it is needed, so that
// plan stays honest:
//
//   - OnChange: when one of these resources (IDs as plan prints them, like
//     repo[/srv/app] or compose[shop]) changed earlier in the same run;
//   - Unless: when this check fails (it runs during plan too, so it must only
//     read);
//   - both: when a resource changed and the check fails;
//   - Always: on every apply, shown as "run (always)".
//
// Run and Unless go through sh, in Dir when set, as User (runuser) when set.
// They appear in commands and "plan -v": never put secrets in them.
type Command struct {
	Name     string
	Run      string
	Dir      string
	User     string
	Unless   string
	OnChange []string
	Always   bool
	// Manual commands never run in plan or apply, only with "nxgans run".
	Manual bool

	fired   []string // OnChange IDs that changed, set by the engine
	invoked bool     // a manual command asked for with "nxgans run"
}

// Invoke returns the command as asked for with "nxgans run": a manual
// command then plans its run.
func (c Command) Invoke() Command {
	c.invoked = true
	return c
}

func (c Command) ID() string { return "command[" + c.Name + "]" }

func (c Command) Triggers() []string { return c.OnChange }

func (c Command) Fired(ids []string) ports.Resource {
	c.fired = ids
	return c
}

func (c Command) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if c.Manual {
		if !c.invoked {
			return nil, nil
		}
		return []domain.Change{{Resource: c.ID(), Summary: "run (manual)", Commands: []string{c.shell(c.Run)}}}, nil
	}
	summary := "run (always)"
	if len(c.OnChange) > 0 {
		if len(c.fired) == 0 {
			return nil, nil
		}
		summary = "run (" + strings.Join(c.fired, ", ") + " changed)"
	}
	if c.Unless != "" {
		out, err := t.Run(ctx, c.shell(c.Unless))
		if err != nil {
			return nil, fmt.Errorf("%s: cannot run the unless check: %w", c.ID(), err)
		}
		if out.ExitCode == 0 {
			return nil, nil
		}
		if len(c.OnChange) == 0 {
			summary = "run (unless check failed)"
		}
	}
	return []domain.Change{{Resource: c.ID(), Summary: summary, Commands: []string{c.shell(c.Run)}}}, nil
}

// shell runs script with sh, in Dir, as User.
func (c Command) shell(script string) string {
	if c.Dir != "" {
		script = "cd -- " + q(c.Dir) + " && " + script
	}
	if c.User != "" {
		return asUser(c.User, "sh -c "+q(script))
	}
	return "sh -c " + q(script)
}

func (c Command) validate() error {
	switch {
	case !commandName.MatchString(c.Name):
		return fmt.Errorf("invalid command name %q (letters, digits, _, . and -)", c.Name)
	case strings.TrimSpace(c.Run) == "":
		return fmt.Errorf("%s: needs run", c.ID())
	case strings.ContainsRune(c.Run+c.Unless, 0):
		return fmt.Errorf("%s: run and unless cannot contain NUL", c.ID())
	case c.Manual && (c.Always || c.Unless != "" || len(c.OnChange) > 0):
		return fmt.Errorf("%s: manual cannot be combined with always, unless or on_change", c.ID())
	case c.Always && (c.Unless != "" || len(c.OnChange) > 0):
		return fmt.Errorf("%s: always cannot be combined with unless or on_change", c.ID())
	case !c.Manual && !c.Always && c.Unless == "" && len(c.OnChange) == 0:
		return fmt.Errorf("%s: needs unless, on_change, always: true or manual: true (a command that runs on every apply must say so)", c.ID())
	case c.Dir != "" && (!path.IsAbs(c.Dir) || path.Clean(c.Dir) != c.Dir || strings.ContainsAny(c.Dir, "\n\x00")):
		return fmt.Errorf("%s: dir must be absolute and canonical", c.ID())
	}
	if c.User != "" {
		if err := validName("user", c.User); err != nil {
			return fmt.Errorf("%s: %w", c.ID(), err)
		}
	}
	return nil
}
