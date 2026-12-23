package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Template writes already-rendered content (e.g. an app .env or an Apache
// .htaccess built from a template and secrets) to a file on the host.
//
// The content travels over stdin, is compared by SHA-256 so it is never shown,
// and is written root-owned with Mode (default 0600) before being handed to
// Owner/Group. The same parent-directory rule as File applies, so the write
// cannot be redirected through a symlink.
//
// A template inside a git working tree (Repo, owned by RepoOwner) is written
// as RepoOwner instead: that user controls every directory inside the tree,
// so reading and writing with its permissions is what keeps a planted symlink
// from reaching anything else. Only the parents above Repo are checked, with
// the Repo rule: root-owned or owned by RepoOwner (then the repo inspection
// runs as RepoOwner too).
type Template struct {
	Path      string
	Owner     string
	Group     string
	Mode      string // octal, default "0600"
	Content   []byte
	Source    string // local template path, shown in summaries
	Repo      string // working tree that contains Path, if any
	RepoOwner string // owner of Repo
	Dir       string // parent directory a files entry (state: directory) creates earlier in the run, if any
}

func (t Template) ID() string { return "template[" + t.Path + "]" }

func (t Template) PlansTogether() bool { return true }

func (t Template) file() File {
	mode := t.Mode
	if mode == "" {
		mode = "0600"
	}
	return File{Path: t.Path, Owner: t.Owner, Group: t.Group, Mode: mode}
}

func (t Template) Plan(ctx context.Context, tr ports.Transport) ([]domain.Change, error) {
	f := t.file()
	if err := f.validateFields(); err != nil {
		return nil, fmt.Errorf("%s: %w", t.ID(), stripID(err, f.ID()))
	}
	if t.Repo != "" {
		return t.planInRepo(ctx, tr, f)
	}
	if t.Dir != "" {
		pending, user, err := t.dirPending(ctx, tr)
		if err != nil {
			return nil, err
		}
		if pending && user != "" {
			if err := checkUserFields(ctx, tr, t.ID(), user, t.Owner, t.Group, templatesWhy(user)); err != nil {
				return nil, err
			}
			t.RepoOwner = user
			return []domain.Change{t.write(f, "create from template "+t.Source+" (after its directory is created)")}, nil
		}
		if pending {
			return []domain.Change{t.upload(f, "create from template "+t.Source+" (after its directory is created)")}, nil
		}
	}
	user, err := f.parentUser(ctx, tr)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t.ID(), stripID(err, f.ID()))
	}
	if user != "" {
		if t.Owner != "" && t.Owner != user {
			return nil, fmt.Errorf("%s: owner must be empty or %s (%s)", t.ID(), user, templatesWhy(user))
		}
		t.RepoOwner = user // written as user, like a template inside a repo
		return t.planOwned(ctx, tr, f, templatesWhy(user))
	}
	p := q(t.Path)
	out, err := run(ctx, tr, "if [ -e "+p+" ]; then stat -c '%f' -- "+p+" && sha256sum < "+p+"; else exit 3; fi", 3)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0
	if exists {
		lines := strings.SplitN(strings.TrimSpace(out.Stdout), "\n", 2)
		if kind := fileType(lines[0]); kind != "regular file" {
			return nil, fmt.Errorf("%s: refusing to overwrite a %s", t.ID(), kind)
		}
		current := ""
		if len(lines) == 2 {
			current, _, _ = strings.Cut(lines[1], " ")
		}
		if current == hashHex(t.Content) {
			changes, err := f.Plan(ctx, tr) // content is right: only owner/group/mode may differ
			for i := range changes {
				changes[i].Resource = t.ID()
			}
			return changes, err
		}
	}

	summary := "create from template " + t.Source
	if exists {
		summary = "update content from template " + t.Source
	}
	return []domain.Change{t.upload(f, summary)}, nil
}

// dirPending reports whether Dir is still missing: the files entry that
// creates it runs earlier in the same apply, and the template is planned again
// right before it is written. Parents of Dir that already exist get the usual
// safety check; the user returned owns some of them (see parentsUser).
func (t Template) dirPending(ctx context.Context, tr ports.Transport) (bool, string, error) {
	out, err := run(ctx, tr, "p="+q(t.Dir)+`; if [ -e "$p" ] || [ -L "$p" ]; then exit 0; else exit 4; fi`, 4)
	if err != nil {
		return false, "", fmt.Errorf("%s: cannot inspect directory %s: %w", t.ID(), t.Dir, err)
	}
	if out.ExitCode != 4 {
		return false, "", nil
	}
	user, err := existingParentUser(ctx, tr, t.ID(), t.Path)
	return true, user, err
}

func templatesWhy(user string) string {
	return "templates in a folder owned by " + user + " are written as that user"
}

// upload writes the content root-owned with the mode, then hands it to
// Owner/Group.
func (t Template) upload(f File, summary string) domain.Change {
	p := q(t.Path)
	mode, _ := strconv.ParseUint(f.Mode, 8, 32)
	ch := domain.Change{
		Resource: t.ID(),
		Summary:  fmt.Sprintf("%s (%d bytes)", summary, len(t.Content)),
		Uploads:  []domain.Upload{{Path: t.Path, Content: t.Content, Mode: uint32(mode)}},
	}
	switch {
	case t.Owner != "" && t.Group != "":
		ch.Commands = []string{"chown -h " + q(t.Owner) + ":" + q(t.Group) + " -- " + p}
	case t.Owner != "":
		ch.Commands = []string{"chown -h " + q(t.Owner) + " -- " + p}
	case t.Group != "":
		ch.Commands = []string{"chgrp -h " + q(t.Group) + " -- " + p}
	}
	if len(ch.Commands) > 0 && mode&0o7000 != 0 {
		// chown clears setuid/setgid: set the mode again afterwards.
		ch.Commands = append(ch.Commands, fmt.Sprintf("chmod %04o -- %s", mode, p))
	}
	return ch
}

func (t Template) planInRepo(ctx context.Context, tr ports.Transport, f File) ([]domain.Change, error) {
	rel, inside := strings.CutPrefix(t.Path, t.Repo+"/")
	switch {
	case !inside:
		return nil, fmt.Errorf("%s: not inside repo %s", t.ID(), t.Repo)
	case rel == ".git" || strings.HasPrefix(rel, ".git/"):
		return nil, fmt.Errorf("%s: cannot write inside .git of repo %s", t.ID(), t.Repo)
	case t.Owner != "" && t.Owner != t.RepoOwner:
		return nil, fmt.Errorf("%s: owner must be empty or %s (templates inside repo %s are written as its owner)", t.ID(), t.RepoOwner, t.Repo)
	}
	owned, err := checkOwnedParentDirs(ctx, tr, t.ID(), t.Repo, t.RepoOwner)
	if err != nil {
		return nil, err
	}
	tree := "p=" + q(t.Repo) + `; if [ -L "$p" ]; then exit 5; fi; if [ ! -d "$p" ]; then exit 4; fi`
	if owned {
		tree = t.asOwner("sh -c " + q(tree))
	}
	out, err := run(ctx, tr, tree, 4, 5)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot inspect repo %s: %w", t.ID(), t.Repo, err)
	}
	switch out.ExitCode {
	case 5:
		return nil, fmt.Errorf("%s: repo %s is a symbolic link", t.ID(), t.Repo)
	case 4: // cloned earlier in this apply; planned again right before it is written
		return []domain.Change{t.write(f, "create from template "+t.Source+" (after the repo is cloned)")}, nil
	}
	why := "templates inside repo " + t.Repo + " are written as its owner"
	if err := checkUserFields(ctx, tr, t.ID(), t.RepoOwner, "", t.Group, why); err != nil {
		return nil, err
	}
	// The repo resource refuses this too, but a failed resource does not stop
	// the next one: without this check the template would overwrite the file.
	out, err = run(ctx, tr, t.asOwner("git -C "+q(t.Repo)+" ls-files -- "+q(":(literal)"+strings.TrimPrefix(t.Path, t.Repo+"/"))))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot list the files tracked by repo %s: %w", t.ID(), t.Repo, err)
	}
	if strings.TrimSpace(out.Stdout) != "" {
		return nil, fmt.Errorf("%s: %s is tracked by repo %s; a template cannot write it (remove it from git or write it elsewhere)", t.ID(), strings.TrimSpace(out.Stdout), t.Repo)
	}
	return t.planOwned(ctx, tr, f, why)
}

// planOwned inspects and writes the template as RepoOwner, the user who owns
// a folder above it (a repo, or a home). why ends the error messages.
func (t Template) planOwned(ctx context.Context, tr ports.Transport, f File, why string) ([]domain.Change, error) {
	if t.Repo == "" { // a repo checked the groups already
		if err := checkUserFields(ctx, tr, t.ID(), t.RepoOwner, "", t.Group, why); err != nil {
			return nil, err
		}
	}
	inspect := "p=" + q(t.Path) + `; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
	out, err := run(ctx, tr, t.asOwner("sh -c "+q(inspect)), 3)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot inspect file: %w", t.ID(), err)
	}
	if out.ExitCode == 3 {
		return []domain.Change{t.write(f, "create from template "+t.Source)}, nil
	}
	lines := strings.SplitN(strings.TrimSpace(out.Stdout), "\n", 2)
	attrs := strings.Split(lines[0], ":")
	if len(attrs) != 4 {
		return nil, fmt.Errorf("%s: unexpected stat output %q", t.ID(), out.Stdout)
	}
	if kind := fileType(attrs[0]); kind != "regular file" {
		return nil, fmt.Errorf("%s: refusing to overwrite a %s", t.ID(), kind)
	}
	if attrs[1] != t.RepoOwner {
		return nil, fmt.Errorf("%s: owned by %s, not %s (%s; fix it with chown %s %s)", t.ID(), attrs[1], t.RepoOwner, why, t.RepoOwner, t.Path)
	}
	current := ""
	if len(lines) == 2 {
		current, _, _ = strings.Cut(lines[1], " ")
	}
	if current != hashHex(t.Content) {
		return []domain.Change{t.write(f, "update content from template "+t.Source)}, nil
	}
	var cmds []string
	if t.Group != "" && attrs[2] != t.Group {
		cmds = t.ownerCommands(f) // also sets a setuid/setgid mode again
	}
	if normalizeMode(attrs[3]) != normalizeMode(f.Mode) && len(cmds) < 2 {
		cmds = append(cmds, t.asOwner("chmod "+normalizeMode(f.Mode)+" -- "+q(t.Path)))
	}
	if len(cmds) == 0 {
		return nil, nil
	}
	return []domain.Change{{Resource: t.ID(), Summary: "set group/mode " + t.Group + " " + normalizeMode(f.Mode), Commands: cmds}}, nil
}

func (t Template) asOwner(cmd string) string { return "runuser -u " + q(t.RepoOwner) + " -- " + cmd }

// write uploads the content as RepoOwner, then sets the group.
func (t Template) write(f File, summary string) domain.Change {
	mode, _ := strconv.ParseUint(f.Mode, 8, 32)
	return domain.Change{
		Resource: t.ID(),
		Summary:  fmt.Sprintf("%s (%d bytes)", summary, len(t.Content)),
		Uploads:  []domain.Upload{{Path: t.Path, Content: t.Content, Mode: uint32(mode), User: t.RepoOwner}},
		Commands: t.ownerCommands(f),
	}
}

// ownerCommands sets Group as RepoOwner; chgrp clears setuid/setgid, so the
// mode is set again afterwards when it has them.
func (t Template) ownerCommands(f File) []string {
	if t.Group == "" {
		return nil
	}
	cmds := []string{t.asOwner("chgrp -h " + q(t.Group) + " -- " + q(t.Path))}
	if mode, _ := strconv.ParseUint(f.Mode, 8, 32); mode&0o7000 != 0 {
		cmds = append(cmds, t.asOwner(fmt.Sprintf("chmod %04o -- %s", mode, q(t.Path))))
	}
	return cmds
}

func hashHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// stripID removes a "<id>: " prefix so errors are not prefixed twice.
func stripID(err error, id string) error {
	return fmt.Errorf("%s", strings.TrimPrefix(err.Error(), id+": "))
}
