package modules

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// EnvFile sets some variables of a dotenv file that already exists on the
// host (an app's .env), leaving every other line as it is. See setEnv.
type EnvFile struct {
	Path      string
	Set       map[string]string
	Ignore    []string // variables left alone and not reported as unmanaged
	Repo      string   // working tree that contains Path, if any
	RepoOwner string   // owner of Repo
	Windows   bool     // Path is a canonical Windows path on a Windows host
}

func (e EnvFile) ID() string { return "env-file[" + e.Path + "]" }

// PlansTogether is false on Windows: joined commands are POSIX sh.
func (e EnvFile) PlansTogether() bool { return !e.Windows }

func (e EnvFile) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	changes, _, err := e.PlanNotes(ctx, t)
	return changes, err
}

// PlanNotes is Plan with a note naming the variables of the file that are
// neither set nor ignored (see nxgans adopt).
func (e EnvFile) PlanNotes(ctx context.Context, t ports.Transport) ([]domain.Change, []string, error) {
	var notes []string
	edit := func(old string) (string, string, error) {
		notes = unmanagedEnvNote(old, e.Set, e.Ignore)
		content, changed, err := setEnv(old, e.Set)
		return content, strings.Join(changed, ", "), err
	}
	changes, err := e.edit(ctx, t, edit)
	if err != nil {
		return nil, nil, err
	}
	return changes, notes, nil
}

// Current returns the text of the file through the same read and checks as
// Plan, without planning a change (see nxgans adopt). On Linux it is the
// file as it is (CRLF kept); on Windows it has LF line endings and no BOM,
// with lines appended as UTF-16 repaired (see decodeWinText).
func (e EnvFile) Current(ctx context.Context, t ports.Transport) (string, error) {
	return current(func(edit func(string) (string, string, error)) error {
		_, err := e.edit(ctx, t, edit)
		return err
	})
}

func (e EnvFile) edit(ctx context.Context, t ports.Transport, edit func(string) (string, string, error)) ([]domain.Change, error) {
	if e.Windows {
		return winEdit{id: e.ID(), path: e.Path, kind: "env_files"}.plan(ctx, t, edit)
	}
	return fileEdit{id: e.ID(), path: e.Path, repo: e.Repo, repoOwner: e.RepoOwner, kind: "env_files"}.plan(ctx, t, edit)
}

// current runs plan with an edit that keeps the text unchanged and returns
// the text it was given.
func current(plan func(edit func(string) (string, string, error)) error) (string, error) {
	var text string
	err := plan(func(old string) (string, string, error) {
		text = old
		return old, "", nil
	})
	if err != nil {
		return "", err
	}
	return text, nil
}

var blockName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Block keeps Content between "<Comment> BEGIN nxgans <Name>" and
// "<Comment> END nxgans <Name>" lines of a file that already exists on the
// host (an .htaccess, a config), leaving the rest of the file as it is.
type Block struct {
	Path    string
	Name    string
	Content string
	Comment string // marker prefix, default "#"
	Top     bool   // a new block goes first instead of last
	// InPlace, when the markers are missing and the lines of Content are in
	// the file once and contiguous, puts the markers around those lines;
	// otherwise the new block goes last.
	InPlace bool
	// Report, set on one block of each file, notes the lines outside every
	// nxgans block that are not in Ignore (see nxgans adopt).
	Report    bool
	Ignore    []string
	Repo      string
	RepoOwner string
	Windows   bool // Path is a canonical Windows path on a Windows host
}

func (b Block) ID() string { return "block[" + b.Path + "#" + b.Name + "]" }

// PlansTogether is false on Windows: joined commands are POSIX sh.
func (b Block) PlansTogether() bool { return !b.Windows }

func (b Block) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	changes, _, err := b.PlanNotes(ctx, t)
	return changes, err
}

// PlanNotes is Plan with, when Report is set, a note counting the lines
// outside every nxgans block (never showing them: they may hold secrets).
func (b Block) PlanNotes(ctx context.Context, t ports.Transport) ([]domain.Change, []string, error) {
	var notes []string
	changes, err := b.plan(ctx, t, func(old, comment string) {
		if b.Report {
			notes = unmanagedLinesNote(old, comment, b.Ignore)
		}
	})
	if err != nil {
		return nil, nil, err
	}
	return changes, notes, nil
}

// Current returns the text of the file through the same read and checks as
// Plan, without planning a change (see nxgans adopt): markers that Plan
// would refuse are returned as they are. On Linux it is the file as it is
// (CRLF kept); on Windows it has LF line endings and no BOM, with lines
// appended as UTF-16 repaired (see decodeWinText).
func (b Block) Current(ctx context.Context, t ports.Transport) (string, error) {
	return current(func(edit func(string) (string, string, error)) error {
		_, err := b.edit(ctx, t, func(old, _ string) (string, string, error) { return edit(old) })
		return err
	})
}

func (b Block) plan(ctx context.Context, t ports.Transport, read func(old, comment string)) ([]domain.Change, error) {
	return b.edit(ctx, t, func(old, comment string) (string, string, error) {
		read(old, comment)
		if b.InPlace {
			content, wrapped, err := wrapBlock(old, b.Name, comment, b.Content)
			if err != nil {
				return "", "", err
			}
			if wrapped > 0 {
				return content, fmt.Sprintf("wrap %d %s in block %s", wrapped, plural(wrapped, "line"), b.Name), nil
			}
		}
		content, err := setBlock(old, b.Name, comment, b.Content, b.Top)
		if err != nil || content == old {
			return content, "", err
		}
		if strings.Contains(old, comment+" BEGIN nxgans "+b.Name+"\n") {
			return content, "update block " + b.Name, nil
		}
		return content, "add block " + b.Name, nil
	})
}

// edit checks the name and the comment marker, then reads the file and plans
// the content edit returns for it.
func (b Block) edit(ctx context.Context, t ports.Transport, edit func(old, comment string) (string, string, error)) ([]domain.Change, error) {
	comment := b.Comment
	if comment == "" {
		comment = "#"
	}
	if !blockName.MatchString(b.Name) {
		return nil, fmt.Errorf("%s: invalid block name %q (letters, digits, _, . and -)", b.ID(), b.Name)
	}
	if strings.ContainsAny(comment, " \t\n\r\x00") {
		return nil, fmt.Errorf("%s: comment must be a marker without spaces, like # or //", b.ID())
	}
	withComment := func(old string) (string, string, error) { return edit(old, comment) }
	if b.Windows {
		return winEdit{id: b.ID(), path: b.Path, kind: "blocks"}.plan(ctx, t, withComment)
	}
	return fileEdit{id: b.ID(), path: b.Path, repo: b.Repo, repoOwner: b.RepoOwner, kind: "blocks"}.plan(ctx, t, withComment)
}

// fileEdit changes part of an existing file. It is read and written as the
// user who owns a folder above it (a home, a repo), or as root when every
// parent belongs to root, with the same parent rules as files and templates.
// Symlinks, files that are not regular and files tracked by a repo are
// refused. The write keeps owner, group and mode (cp -p to a temporary file,
// then mv), and fails when the file changed after plan read it.
type fileEdit struct {
	id, path, repo, repoOwner string
	kind                      string // section name, for messages
}

const (
	editMissing    = 3
	editSymlink    = 5
	editNotRegular = 6
)

func (f fileEdit) plan(ctx context.Context, t ports.Transport, edit func(string) (string, string, error)) ([]domain.Change, error) {
	if !path.IsAbs(f.path) || path.Clean(f.path) != f.path || strings.ContainsAny(f.path, "\n\x00") {
		return nil, fmt.Errorf("%s: path must be absolute and canonical", f.id)
	}
	user, err := f.user(ctx, t)
	if err != nil {
		return nil, err
	}
	read := "p=" + q(f.path) + `; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%f:%U:%G' -- "$p" && cat -- "$p"`
	out, err := run(ctx, t, f.as(user, read), editMissing, editSymlink, editNotRegular)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the file: %w", f.id, err)
	}
	switch out.ExitCode {
	case editMissing:
		return nil, fmt.Errorf("%s: does not exist (%s only edits an existing file; create it with templates)", f.id, f.kind)
	case editSymlink:
		return nil, fmt.Errorf("%s: is a symbolic link; refusing to edit it", f.id)
	case editNotRegular: // checked before cat, which would hang on a FIFO
		return nil, fmt.Errorf("%s: is not a regular file; refusing to edit it", f.id)
	}
	head, old, _ := strings.Cut(out.Stdout, "\n")
	attrs := strings.SplitN(head, ":", 3)
	if len(attrs) != 3 {
		return nil, fmt.Errorf("%s: unexpected stat output", f.id)
	}
	if kind := fileType(attrs[0]); kind != "regular file" {
		return nil, fmt.Errorf("%s: refusing to edit a %s", f.id, kind)
	}
	if user != "" && attrs[1] != user {
		return nil, fmt.Errorf("%s: owned by %s, not %s (files in a folder owned by %s are edited as that user; fix it with chown %s %s)",
			f.id, attrs[1], user, user, user, f.path)
	}
	if user != "" && attrs[2] != user {
		// cp -p run as user silently drops a group the user is not in.
		groups, err := run(ctx, t, "id -Gn -- "+q(user))
		if err != nil {
			return nil, fmt.Errorf("%s: cannot read the groups of %s: %w", f.id, user, err)
		}
		if !slices.Contains(strings.Fields(groups.Stdout), attrs[2]) {
			return nil, fmt.Errorf("%s: has group %s, and %s is not in it: editing it as %s would lose that group (add %s to %s, or change the file by hand)",
				f.id, attrs[2], user, user, user, attrs[2])
		}
	}
	content, summary, err := edit(old)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.id, err)
	}
	if content == old {
		return nil, nil
	}
	tmp := f.path + ".nxgans-tmp"
	write := "f=" + q(f.path) + "; t=" + q(tmp) + `; [ "$(sha256sum < "$f" | cut -d' ' -f1)" = ` + q(hashHex([]byte(old))) +
		` ] || { echo "$f changed after plan read it; run apply again" >&2; exit 1; }; ` +
		`rm -f -- "$t" && cp -p -- "$f" "$t" && cat > "$t" && mv -f -- "$t" "$f" || { rm -f -- "$t"; exit 1; }`
	return []domain.Change{{
		Resource: f.id,
		Summary:  summary,
		Uploads:  []domain.Upload{{Path: f.path, Content: []byte(content), Command: f.as(user, write)}},
	}}, nil
}

// user returns who reads and writes the file: the repo owner inside a repo,
// the user who owns a parent folder, or "" for root.
func (f fileEdit) user(ctx context.Context, t ports.Transport) (string, error) {
	if f.repo == "" {
		user, err := File{Path: f.path}.parentUser(ctx, t)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.id, stripID(err, "file["+f.path+"]"))
		}
		return user, nil
	}
	rel, inside := strings.CutPrefix(f.path, f.repo+"/")
	switch {
	case !inside:
		return "", fmt.Errorf("%s: not inside repo %s", f.id, f.repo)
	case rel == ".git" || strings.HasPrefix(rel, ".git/"):
		return "", fmt.Errorf("%s: cannot edit inside .git of repo %s", f.id, f.repo)
	}
	if _, err := checkOwnedParentDirs(ctx, t, f.id, f.repo, f.repoOwner); err != nil {
		return "", err
	}
	// The repo would refuse to update over an edited tracked file.
	out, err := run(ctx, t, asUser(f.repoOwner, "git -C "+q(f.repo)+" ls-files -- "+q(":(literal)"+rel)))
	if err != nil {
		return "", fmt.Errorf("%s: cannot list the files tracked by repo %s: %w", f.id, f.repo, err)
	}
	if strings.TrimSpace(out.Stdout) != "" {
		return "", fmt.Errorf("%s: %s is tracked by repo %s; change it in the repo instead", f.id, rel, f.repo)
	}
	return f.repoOwner, nil
}

func (f fileEdit) as(user, script string) string {
	if user == "" {
		return script
	}
	return asUser(user, "sh -c "+q(script))
}
