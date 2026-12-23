package modules

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var octalMode = regexp.MustCompile(`^[0-7]{3,4}$`)

// File manages ownership and permissions of an existing file or directory, such
// as an application's .env or an Apache .htaccess. Empty fields are left
// untouched. It never creates files; with State "directory" it creates the
// directory (and missing parents, like mkdir -p) when it does not exist.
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
	State string // "" (must exist) or "directory" (created when missing)
}

// StateDirectory makes a files entry create its directory when missing.
const StateDirectory = "directory"

func (f File) ID() string { return "file[" + f.Path + "]" }

func (f File) PlansTogether() bool { return true }

func (f File) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	if f.State == StateDirectory {
		return f.planDirectory(ctx, t)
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
	user, err := f.parentUser(ctx, t)
	if err != nil {
		return nil, err
	}
	if user != "" {
		return f.attrChangesAs(ctx, t, user, owner, group, mode)
	}
	return f.attrChanges(owner, group, mode), nil
}

// planDirectory creates the directory when it is missing, then sets its
// owner, group and mode. Existing parents get the same safety check as files;
// parents that mkdir -p creates belong to the user running the commands.
func (f File) planDirectory(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	query := "p=" + q(f.Path) + `; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`
	out, err := run(ctx, t, query, 4)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot inspect directory: %w", f.ID(), err)
	}
	if out.ExitCode == 0 {
		fields := strings.Split(strings.TrimSpace(out.Stdout), ":")
		if len(fields) != 4 {
			return nil, fmt.Errorf("%s: unexpected stat output %q", f.ID(), out.Stdout)
		}
		if kind := fileType(fields[0]); kind != "directory" {
			return nil, fmt.Errorf("%s: exists and is not a directory (%s)", f.ID(), kind)
		}
		user, err := existingParentUser(ctx, t, f.ID(), f.Path)
		if err != nil {
			return nil, err
		}
		if user != "" {
			return f.attrChangesAs(ctx, t, user, fields[1], fields[2], fields[3])
		}
		return f.attrChanges(fields[1], fields[2], fields[3]), nil
	}

	user, err := existingParentUser(ctx, t, f.ID(), f.Path)
	if err != nil {
		return nil, err
	}
	if user != "" {
		return f.createDirectoryAs(ctx, t, user)
	}
	mkdir := "mkdir -p -- " + q(f.Path)
	if f.Mode != "" {
		mkdir = "mkdir -p -m " + normalizeMode(f.Mode) + " -- " + q(f.Path)
	}
	cmds := []string{mkdir}
	switch {
	case f.Owner != "" && f.Group != "":
		cmds = append(cmds, "chown -h "+q(f.Owner)+":"+q(f.Group)+" -- "+q(f.Path))
	case f.Owner != "":
		cmds = append(cmds, "chown -h "+q(f.Owner)+" -- "+q(f.Path))
	case f.Group != "":
		cmds = append(cmds, "chgrp -h "+q(f.Group)+" -- "+q(f.Path))
	}
	return []domain.Change{{Resource: f.ID(), Summary: "create directory", Commands: cmds}}, nil
}

// attrChanges returns the owner, group and mode changes from the current values.
func (f File) attrChanges(owner, group, mode string) []domain.Change {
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
	return changes
}

// checkExistingParentDirs checks the parents of p that exist; id prefixes errors.
func checkExistingParentDirs(ctx context.Context, t ports.Transport, id, p string) error {
	_, err := checkOwnedParentDirs(ctx, t, id, p, "")
	return err
}

// checkOwnedParentDirs is checkExistingParentDirs that also accepts parents
// owned by user (when not empty). It reports whether any parent is owned by
// user: that user can then rename or swap everything below it, so every
// command under such a path must run as that user, never as root.
func checkOwnedParentDirs(ctx context.Context, t ports.Transport, id, p, user string) (bool, error) {
	parents := parentDirs(p)
	args := make([]string, len(parents))
	for i, d := range parents {
		args[i] = q(d)
	}
	cmd := "for d in " + strings.Join(args, " ") + `; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	out, err := run(ctx, t, cmd)
	if err != nil {
		return false, fmt.Errorf("%s: cannot inspect parent directories: %w", id, err)
	}
	return checkParentStat(id, out.Stdout, user)
}

// checkParentStat checks "owner:group:mode:name" lines from stat. A parent
// owned by user (when not empty) passes too; the result says whether one did.
func checkParentStat(id, stdout, user string) (bool, error) {
	return checkParentStatGroup(id, stdout, user, "")
}

// checkParentStatGroup is checkParentStat that also accepts directories owned
// by user and writable by privateGroup (user's own private group, when set).
func checkParentStatGroup(id, stdout, user, privateGroup string) (bool, error) {
	owned := false
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		fields := strings.SplitN(line, ":", 4) // the name is last and may contain ':'
		if len(fields) != 4 {
			return false, fmt.Errorf("%s: unexpected stat output %q", id, line)
		}
		owner, group, name := fields[0], fields[1], fields[3]
		mode, err := strconv.ParseUint(fields[2], 8, 32)
		if err != nil {
			return false, fmt.Errorf("%s: unexpected mode %q for %s", id, fields[2], name)
		}
		byUser := user != "" && owner == user
		var who string
		switch {
		case owner != "root" && !byUser:
			who = "user " + owner
		case mode&0o020 != 0 && group != "root" && !(byUser && privateGroup != "" && group == privateGroup):
			who = "group " + group
		case mode&0o002 != 0:
			who = "everyone"
		}
		if who != "" {
			if user != "" {
				return false, fmt.Errorf("%s: refusing: parent directory %s is writable by %s, so the path could be swapped for a symlink; make it owned by root or %s and not writable by others (a files entry listed before this one can do it)", id, name, who, user)
			}
			return false, fmt.Errorf("%s: refusing: parent directory %s is writable by %s, so the file could be swapped for a symlink; make it owned by root and not writable by others (a files entry listed before this one can do it)", id, name, who)
		}
		owned = owned || byUser
	}
	return owned, nil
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
	switch f.State {
	case "", StateDirectory:
	default:
		return fmt.Errorf("%s: invalid state %q (want directory, or leave it empty for an existing path)", f.ID(), f.State)
	}
	if f.State == "" && f.Owner == "" && f.Group == "" && f.Mode == "" {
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

// parentUser is checkParents that also accepts parents owned by one regular
// user: it returns that user ("" when every parent belongs to root).
func (f File) parentUser(ctx context.Context, t ports.Transport) (string, error) {
	parents := parentDirs(f.Path)
	args := make([]string, len(parents))
	for i, p := range parents {
		args[i] = q(p)
	}
	out, err := run(ctx, t, "stat -c '%U:%G:%a:%n' -- "+strings.Join(args, " "))
	if err != nil {
		return "", fmt.Errorf("%s: cannot inspect parent directories: %w", f.ID(), err)
	}
	return parentWriter(ctx, t, f.ID(), out.Stdout)
}

// existingParentUser is parentUser for a path whose parents may not all exist
// yet: missing ones are skipped (mkdir -p creates them).
func existingParentUser(ctx context.Context, t ports.Transport, id, p string) (string, error) {
	parents := parentDirs(p)
	args := make([]string, len(parents))
	for i, d := range parents {
		args[i] = q(d)
	}
	cmd := "for d in " + strings.Join(args, " ") + `; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	out, err := run(ctx, t, cmd)
	if err != nil {
		return "", fmt.Errorf("%s: cannot inspect parent directories: %w", id, err)
	}
	return parentWriter(ctx, t, id, out.Stdout)
}

// parentWriter is parentsUser that also accepts folders of the user that its
// own private group can write: an SSH login on Ubuntu has umask 0002, so a
// folder the user makes is 775 with that group. The group is the user alone
// when it has no members and is no other account's primary group.
func parentWriter(ctx context.Context, t ports.Transport, id, stdout string) (string, error) {
	user := soleUser(stdout)
	if user == "" || !groupWritableBy(stdout, user) {
		return parentsUser(id, stdout, "")
	}
	// The user's primary group must be the only group with its gid (groups can
	// share one: groupadd -o), named like the user, with no members, and no
	// other account's primary group: then only the user is in it.
	check := `gid=$(id -g -- ` + q(user) + `) || exit 1; [ "$(getent group | cut -d: -f1,3,4 | grep -e "^[^:]*:$gid:")" = ` + q(user+":") + `"$gid:" ] || exit 1; [ -z "$(getent passwd | cut -d: -f1,4 | grep -x -e ".*:$gid" | grep -Fxv -e ` + q(user+":") + `"$gid")" ]`
	out, err := t.Run(ctx, check)
	if err != nil {
		return "", fmt.Errorf("%s: cannot read group %s: %w", id, user, err)
	}
	if out.ExitCode == 0 {
		return parentsUser(id, stdout, user)
	}
	_, err = parentsUser(id, stdout, "")
	if err != nil {
		err = fmt.Errorf("%w (group %s has other members, so its write access is not safe; remove it with chmod g-w)", err, user)
	}
	return "", err
}

// soleUser returns the one regular user that owns parents in stat output, or
// "" when there is none or more than one.
func soleUser(stdout string) string {
	user := ""
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		f := strings.SplitN(line, ":", 4)
		if len(f) != 4 || f[0] == "root" {
			continue
		}
		if user != "" && f[0] != user {
			return ""
		}
		user = f[0]
	}
	return user
}

// groupWritableBy reports whether a parent owned by user is writable by the
// group named like user.
func groupWritableBy(stdout, user string) bool {
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		f := strings.SplitN(line, ":", 4)
		if len(f) != 4 || f[0] != user || f[1] != user {
			continue
		}
		if m, err := strconv.ParseUint(f[2], 8, 32); err == nil && m&0o020 != 0 {
			return true
		}
	}
	return false
}

// parentsUser decides, from "owner:group:mode:name" stat lines of the parent
// directories, who may write below them: "" (root) when all belong to root,
// or the one regular user that owns some of them. That user can rename or
// swap anything below its folder, so everything there must be done as that
// user, never as root. Parents of two different users, or writable by a group
// other than root or by everyone, are refused.
func parentsUser(id, stdout, privateGroup string) (string, error) {
	user, first := "", ""
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		fields := strings.SplitN(line, ":", 4)
		if len(fields) != 4 || fields[0] == "root" {
			continue // checkParentStat reports malformed lines
		}
		switch owner, name := fields[0], fields[3]; {
		case user == "":
			user, first = owner, name
		case owner != user:
			return "", fmt.Errorf("%s: refusing: parent directories belong to two users (%s owns %s, %s owns %s); below a user's folder nxgans writes only as that user, so every parent must be owned by root or by one user", id, user, first, owner, name)
		}
	}
	if _, err := checkParentStatGroup(id, stdout, user, privateGroup); err != nil {
		return "", err
	}
	return user, nil
}

// asUser runs cmd as user.
func asUser(user, cmd string) string { return "runuser -u " + q(user) + " -- " + cmd }

// checkUserFields checks owner and group of an entry below a folder owned by
// user, where every command runs as that user. why ends the error messages.
func checkUserFields(ctx context.Context, t ports.Transport, id, user, owner, group, why string) error {
	if owner != "" && owner != user {
		return fmt.Errorf("%s: owner must be empty or %s (%s)", id, user, why)
	}
	if group == "" {
		return nil
	}
	out, err := run(ctx, t, "id -Gn -- "+q(user))
	if err != nil {
		return fmt.Errorf("%s: cannot read the groups of %s: %w", id, user, err)
	}
	if !slices.Contains(strings.Fields(out.Stdout), group) {
		return fmt.Errorf("%s: %s is not in group %s (%s, who can only give them its own groups)", id, user, group, why)
	}
	return nil
}

func filesWhy(user string) string {
	return "files in a folder owned by " + user + " are managed as that user"
}

// attrChangesAs is attrChanges below a folder owned by user: the path must
// belong to user, and group and mode are set as user.
func (f File) attrChangesAs(ctx context.Context, t ports.Transport, user, owner, group, mode string) ([]domain.Change, error) {
	why := filesWhy(user)
	if f.Owner != "" && f.Owner != user {
		return nil, fmt.Errorf("%s: owner must be empty or %s (%s)", f.ID(), user, why)
	}
	if owner != user {
		return nil, fmt.Errorf("%s: owned by %s, not %s (%s; fix it with chown %s %s)", f.ID(), owner, user, why, user, f.Path)
	}
	var changes []domain.Change
	if f.Group != "" && f.Group != group {
		if err := checkUserFields(ctx, t, f.ID(), user, "", f.Group, why); err != nil {
			return nil, err
		}
		changes = append(changes, f.change(fmt.Sprintf("group %s -> %s", group, f.Group), asUser(user, "chgrp -h "+q(f.Group)+" -- "+q(f.Path))))
		if m, err := strconv.ParseUint(mode, 8, 32); err == nil && m&0o7000 != 0 {
			mode = "" // chgrp clears setuid/setgid: set the mode again below
		}
	}
	if f.Mode != "" && !sameMode(f.Mode, mode) {
		want := normalizeMode(f.Mode)
		changes = append(changes, f.change(fmt.Sprintf("mode %s -> %s", mode, want), asUser(user, "chmod "+want+" -- "+q(f.Path))))
	}
	return changes, nil
}

// createDirectoryAs creates the missing directory as user, below its folder.
func (f File) createDirectoryAs(ctx context.Context, t ports.Transport, user string) ([]domain.Change, error) {
	if err := checkUserFields(ctx, t, f.ID(), user, f.Owner, f.Group, filesWhy(user)); err != nil {
		return nil, err
	}
	mkdir := "mkdir -p -- " + q(f.Path)
	if f.Mode != "" {
		mkdir = "mkdir -p -m " + normalizeMode(f.Mode) + " -- " + q(f.Path)
	}
	cmds := []string{asUser(user, mkdir)}
	if f.Group != "" {
		cmds = append(cmds, asUser(user, "chgrp -h "+q(f.Group)+" -- "+q(f.Path)))
	}
	return []domain.Change{{Resource: f.ID(), Summary: "create directory", Commands: cmds}}, nil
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
