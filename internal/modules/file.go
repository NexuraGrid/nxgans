package modules

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var octalMode = regexp.MustCompile(`^[0-7]{3,4}$`)

// File manages ownership and permissions of an existing file or directory, such
// as an application's .env or an Apache .htaccess. Empty fields are left
// untouched. It never creates files.
//
// Symlink safety: the path itself must not be a symlink, chown/chgrp use -h, and
// every parent directory must be root-owned and writable only by root. Without
// the parent check a user able to write the directory could swap the file for a
// symlink between plan and apply and redirect chmod (which always follows
// links) to a file such as /etc/shadow.
type File struct {
	Path  string
	Owner string
	Group string
	Mode  string // octal, e.g. "0640"
}

func (f File) ID() string { return "file[" + f.Path + "]" }

func (f File) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	out, err := run(ctx, t, "stat -c '%f:%U:%G:%a' -- "+q(f.Path))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot inspect file: %w", f.ID(), err)
	}
	fields := strings.Split(strings.TrimSpace(out.Stdout), ":")
	if len(fields) != 4 {
		return nil, fmt.Errorf("%s: unexpected stat output %q", f.ID(), out.Stdout)
	}
	kind, owner, group, mode := fileType(fields[0]), fields[1], fields[2], fields[3]
	if kind == "symbolic link" {
		return nil, fmt.Errorf("%s: refusing to manage a symbolic link", f.ID())
	}
	if err := f.checkParents(ctx, t); err != nil {
		return nil, err
	}

	var changes []domain.Change
	ownerDiff := f.Owner != "" && f.Owner != owner
	groupDiff := f.Group != "" && f.Group != group
	switch {
	case ownerDiff && f.Group != "":
		changes = append(changes, f.change(fmt.Sprintf("owner %s:%s -> %s:%s", owner, group, f.Owner, f.Group), "chown -h "+q(f.Owner)+":"+q(f.Group)+" -- "+q(f.Path)))
	case ownerDiff:
		changes = append(changes, f.change(fmt.Sprintf("owner %s -> %s", owner, f.Owner), "chown -h "+q(f.Owner)+" -- "+q(f.Path)))
	case groupDiff:
		changes = append(changes, f.change(fmt.Sprintf("group %s -> %s", group, f.Group), "chgrp -h "+q(f.Group)+" -- "+q(f.Path)))
	}
	if f.Mode != "" && !sameMode(f.Mode, mode) {
		want := normalizeMode(f.Mode)
		changes = append(changes, f.change(fmt.Sprintf("mode %s -> %s", mode, want), "chmod "+want+" -- "+q(f.Path)))
	}
	return changes, nil
}

// checkParents fails when any parent directory could be modified by a non-root
// user: not owned by root, writable by a non-root group, or world-writable.
func (f File) checkParents(ctx context.Context, t ports.Transport) error {
	parents := parentDirs(f.Path)
	args := make([]string, len(parents))
	for i, p := range parents {
		args[i] = q(p)
	}
	out, err := run(ctx, t, "stat -c '%U:%G:%a:%n' -- "+strings.Join(args, " "))
	if err != nil {
		return fmt.Errorf("%s: cannot inspect parent directories: %w", f.ID(), err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out.Stdout), "\n") {
		fields := strings.SplitN(line, ":", 4) // the name is last and may contain ':'
		if len(fields) != 4 {
			return fmt.Errorf("%s: unexpected stat output %q", f.ID(), line)
		}
		owner, group, name := fields[0], fields[1], fields[3]
		mode, err := strconv.ParseUint(fields[2], 8, 32)
		if err != nil {
			return fmt.Errorf("%s: unexpected mode %q for %s", f.ID(), fields[2], name)
		}
		var who string
		switch {
		case owner != "root":
			who = "user " + owner
		case mode&0o020 != 0 && group != "root":
			who = "group " + group
		case mode&0o002 != 0:
			who = "everyone"
		}
		if who != "" {
			return fmt.Errorf("%s: refusing: parent directory %s is writable by %s, so the file could be swapped for a symlink; make it owned by root and not writable by others (a files entry listed before this one can do it)", f.ID(), name, who)
		}
	}
	return nil
}

// parentDirs returns every ancestor of p, from "/" down to its direct parent.
func parentDirs(p string) []string {
	var dirs []string
	for d := path.Dir(path.Clean(p)); ; d = path.Dir(d) {
		dirs = append([]string{d}, dirs...)
		if d == "/" {
			return dirs
		}
	}
}

func (f File) validate() error {
	if err := f.validateFields(); err != nil {
		return err
	}
	if f.Owner == "" && f.Group == "" && f.Mode == "" {
		return fmt.Errorf("%s: nothing to manage (set owner, group or mode)", f.ID())
	}
	return nil
}

// validateFields checks the path and every field that is set.
func (f File) validateFields() error {
	if !path.IsAbs(f.Path) || strings.ContainsAny(f.Path, "\n\x00") {
		return fmt.Errorf("%s: path must be absolute", f.ID())
	}
	// The parent check must inspect exactly the directories the commands use,
	// so reject "..", "." and repeated or trailing slashes.
	if path.Clean(f.Path) != f.Path {
		return fmt.Errorf("%s: path must be canonical (use %s)", f.ID(), path.Clean(f.Path))
	}
	if f.Owner != "" {
		if err := validName("user", f.Owner); err != nil {
			return fmt.Errorf("%s: %w", f.ID(), err)
		}
	}
	if f.Group != "" {
		if err := validName("group", f.Group); err != nil {
			return fmt.Errorf("%s: %w", f.ID(), err)
		}
	}
	if f.Mode != "" && !octalMode.MatchString(f.Mode) {
		return fmt.Errorf("%s: invalid mode %q (want octal like 0640)", f.ID(), f.Mode)
	}
	return nil
}

func (f File) change(summary, cmd string) domain.Change {
	return domain.Change{Resource: f.ID(), Summary: summary, Commands: []string{cmd}}
}

func sameMode(a, b string) bool {
	x, err1 := strconv.ParseUint(a, 8, 32)
	y, err2 := strconv.ParseUint(b, 8, 32)
	return err1 == nil && err2 == nil && x == y
}

func normalizeMode(m string) string {
	v, _ := strconv.ParseUint(m, 8, 32)
	return fmt.Sprintf("%04o", v)
}

// fileType names the type encoded in a raw hex st_mode ("stat -c %f"). The
// raw mode is used instead of "%F" because that text is translated by the
// server locale ("fichero regular", "enlace simbólico", ...).
func fileType(rawMode string) string {
	m, err := strconv.ParseUint(rawMode, 16, 32)
	if err != nil {
		return "file of unknown type " + strconv.Quote(rawMode)
	}
	switch m & 0o170000 {
	case 0o100000:
		return "regular file"
	case 0o040000:
		return "directory"
	case 0o120000:
		return "symbolic link"
	}
	return "special file"
}
