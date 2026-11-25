package modules

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var (
	commitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)
	gitRefName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+-]*$`)
	// sshURL accepts user@host:path and ssh://user@host[:port]/path. Nothing
	// may start with "-" (it would reach ssh as an option) and no shell
	// characters are allowed.
	sshURL = regexp.MustCompile(`^(?:ssh://([A-Za-z0-9_][A-Za-z0-9._-]*)@([A-Za-z0-9][A-Za-z0-9.-]*)(?::[0-9]{1,5})?/|([A-Za-z0-9_][A-Za-z0-9._-]*)@([A-Za-z0-9][A-Za-z0-9.-]*):)[A-Za-z0-9_][A-Za-z0-9._/-]*$`)
)

// gitEnv runs git without prompting for credentials and only over https, so a
// URL cannot select a transport that runs commands (ext::, file helpers).
const gitEnv = "env GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=https git"

// RepoSSHHost returns the host of an ssh repository URL and whether the URL
// is one Repo accepts with a deploy key.
func RepoSSHHost(url string) (string, bool) {
	m := sshURL.FindStringSubmatch(url)
	if m == nil {
		return "", false
	}
	if m[2] != "" {
		return m[2], true
	}
	return m[4], true
}

// Exit codes of the inspect query.
const (
	repoMissing    = 4
	repoSymlink    = 5
	repoNotDir     = 6
	repoNotGitRepo = 7
)

// Repo keeps a git working tree at Path checked out at Ref (a tag, a branch or
// a full commit hash), detached at the commit the ref points to. A tag or a
// commit pins the code; a branch is resolved with "git ls-remote" on every
// plan, so a moved branch shows up as an update.
//
// Every git command that touches the working tree runs as Owner (runuser), so
// the files belong to the application user and git never runs as root inside
// a directory that user controls (its .git/config could run commands). Each
// parent of Path must be root-owned or owned by Owner, and not writable by
// anyone else. When one is owned by Owner (a home directory), Owner can swap
// anything below it, so every command for the repo runs as Owner, root
// included ones like the mkdir of the clone and the rm -rf of state absent.
// Only https URLs are accepted for public repositories.
//
// A private repository has a Key (kept on the host by its RepoKey resource,
// planned right before it): git then runs only over ssh with that key and
// its known host keys. While the key on the host is missing or outdated,
// plan cannot ask the remote for the ref, so the ref is fetched by name.
//
// Generated lists the files that templates write inside the tree (relative
// paths). Git ignores them through a block in .git/info/exclude (local to
// this clone), plan refuses one the checked-out commit tracks, and apply
// refuses to check out a commit that tracks one: git would overwrite an
// ignored file without asking.
type Repo struct {
	Path      string
	URL       string
	Ref       string
	Owner     string
	State     string
	Key       *RepoKey // nil for a public repository
	Generated []string

	ownerPath bool // a parent is owned by Owner: run everything as Owner
}

func (r Repo) ID() string { return "repo[" + r.Path + "]" }

func (r Repo) git() string {
	if r.Key == nil {
		return gitEnv
	}
	return "env GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=ssh GIT_SSH_COMMAND=" + q(r.Key.sshCommand()) + " git"
}

// ownerGit runs git as the owner of the working tree.
func (r Repo) ownerGit(args string) string {
	return "runuser -u " + q(r.Owner) + " -- " + r.git() + " " + args
}

func (r Repo) inTree(args string) string { return r.ownerGit("-C " + q(r.Path) + " " + args) }

// sh runs a command as root, or as Owner when the path is owner-controlled.
func (r Repo) sh(cmd string) string {
	if r.ownerPath {
		return "runuser -u " + q(r.Owner) + " -- " + cmd
	}
	return cmd
}

// script is sh for a shell script.
func (r Repo) script(s string) string {
	if r.ownerPath {
		return r.sh("sh -c " + q(s))
	}
	return s
}

func (r Repo) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	// The parents first: they decide who may run the inspection below.
	owned, err := checkOwnedParentDirs(ctx, t, r.ID(), r.Path, r.Owner)
	if err != nil {
		return nil, err
	}
	r.ownerPath = owned
	inspect := "p=" + q(r.Path) + `; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 4; fi; if [ ! -d "$p" ]; then exit 6; fi; if [ ! -d "$p/.git" ]; then exit 7; fi; stat -c %U -- "$p"`
	out, err := run(ctx, t, r.script(inspect), repoMissing, repoSymlink, repoNotDir, repoNotGitRepo)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot inspect path: %w", r.ID(), err)
	}
	switch out.ExitCode {
	case repoSymlink:
		return nil, fmt.Errorf("%s: refusing to manage a symbolic link", r.ID())
	case repoNotDir:
		return nil, fmt.Errorf("%s: exists and is not a directory", r.ID())
	case repoNotGitRepo:
		return nil, fmt.Errorf("%s: exists and is not a git repository (move it away or choose another path)", r.ID())
	}
	absent := r.State == StateAbsent
	if out.ExitCode == repoMissing {
		if absent {
			return nil, nil
		}
		return r.planClone(ctx, t)
	}
	if owner := strings.TrimSpace(out.Stdout); owner != r.Owner {
		return nil, fmt.Errorf("%s: owned by %s, not %s (fix it with chown -R %s %s)", r.ID(), owner, r.Owner, r.Owner, r.Path)
	}
	if absent {
		return r.planDelete(ctx, t)
	}
	return r.planUpdate(ctx, t)
}

func (r Repo) planClone(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	refspec, sha, err := r.resolve(ctx, t)
	summary := "clone " + r.URL + " at " + r.Ref + " (" + short(sha) + ")"
	switch {
	case err == errGitMissing: // git may be installed by packages in this same apply
		summary, sha = "clone "+r.URL+" at "+r.Ref+" (git is not installed yet)", "FETCH_HEAD"
	case err == errKeyPending:
		summary, sha = "clone "+r.URL+" at "+r.Ref+" (deploy key is installed first)", "FETCH_HEAD"
	case err != nil:
		return nil, err
	}
	cmds := []string{
		r.sh("mkdir -p -- " + q(path.Dir(r.Path))),
		r.sh("mkdir -m 0755 -- " + q(r.Path)),
	}
	if !r.ownerPath { // created as Owner, it already belongs to Owner
		cmds = append(cmds, "chown -h "+q(r.Owner)+" -- "+q(r.Path))
	}
	cmds = append(cmds,
		r.ownerGit("init -q -- "+q(r.Path)),
		r.inTree("remote add origin "+q(r.URL)),
	)
	cmds = append(cmds, r.checkout(refspec, sha)...)
	changes := []domain.Change{{Resource: r.ID(), Summary: summary, Commands: cmds}}
	if ch, ok, _ := r.excludeChange(""); ok { // after the clone: it writes into .git
		changes = append(changes, ch)
	}
	return changes, nil
}

func (r Repo) planUpdate(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	read := "head=$(" + r.inTree("rev-parse --verify -q 'HEAD^{commit}'") + ") || head=; url=$(" +
		r.inTree("config --get remote.origin.url") + `) || url=; printf '%s\n%s\n' "$head" "$url"`
	out, err := run(ctx, t, read)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the working tree: %w", r.ID(), err)
	}
	lines := strings.Split(strings.TrimRight(out.Stdout, "\n"), "\n")
	if len(lines) != 2 {
		return nil, fmt.Errorf("%s: unexpected git output %q", r.ID(), out.Stdout)
	}
	head, url := lines[0], lines[1]
	exclude, err := r.readExclude(ctx, t)
	if err != nil {
		return nil, err
	}
	excludeCh, excludeChanged, err := r.excludeChange(exclude)
	if err != nil {
		return nil, err
	}
	refspec, sha, err := r.resolve(ctx, t)
	pending := err == errKeyPending
	if pending {
		sha = "FETCH_HEAD"
	} else if err != nil {
		return nil, err
	}
	// Only a tree that stays where it is must not track a generated file: a
	// checkout is guarded against the target commit instead, so an upstream
	// fix that stops tracking the file can still be checked out.
	if head != "" && !pending && head == sha {
		if err := r.checkUntracked(ctx, t); err != nil {
			return nil, err
		}
	}
	var cmds, summaries []string
	if url != r.URL {
		cmds = append(cmds, r.inTree("remote set-url origin "+q(r.URL)))
		summaries = append(summaries, "set origin "+url+" -> "+r.URL)
	}
	if pending || head != sha {
		if err := r.checkHostEdits(ctx, t); err != nil {
			return nil, err
		}
	}
	switch {
	case pending:
		cmds = append(cmds, r.checkout(refspec, sha)...)
		summaries = append(summaries, "update "+short(head)+" -> "+r.Ref+" (deploy key is installed first)")
	case head != sha:
		cmds = append(cmds, r.checkout(refspec, sha)...)
		summaries = append(summaries, "update "+short(head)+" -> "+short(sha)+" ("+r.Ref+")")
	case strings.HasPrefix(refspec, "refs/tags/"):
		// At the tag's commit, but a clone made by an older nxgans (or by hand
		// without tags) may lack the tag itself.
		summary, err := r.checkLocalTag(ctx, t, refspec, sha)
		if err != nil {
			return nil, err
		}
		if summary != "" {
			cmds = append(cmds, r.fetch(refspec))
			summaries = append(summaries, summary)
		}
	}
	var changes []domain.Change
	if len(cmds) > 0 {
		changes = append(changes, domain.Change{Resource: r.ID(), Summary: strings.Join(summaries, ", "), Commands: cmds})
	}
	if excludeChanged {
		changes = append(changes, excludeCh)
	}
	return changes, nil
}

// fetch downloads refspec from origin. A tag is also stored under its own
// name in the clone, not only in FETCH_HEAD, so tools that read tags (git
// describe, Go's version stamping) see the release the tree is at.
func (r Repo) fetch(refspec string) string {
	if strings.HasPrefix(refspec, "refs/tags/") {
		refspec = "+" + refspec + ":" + refspec
	}
	return r.inTree("fetch -q --depth 1 origin " + q(refspec))
}

// checkLocalTag returns why the tag must be fetched again, or "" when the
// clone already has it at sha.
func (r Repo) checkLocalTag(ctx context.Context, t ports.Transport, tag, sha string) (string, error) {
	out, err := run(ctx, t, r.inTree("rev-parse -q --verify "+q(tag+"^{commit}")), 1)
	if err != nil {
		return "", fmt.Errorf("%s: cannot read tag %s: %w", r.ID(), r.Ref, err)
	}
	switch local := strings.TrimSpace(out.Stdout); {
	case out.ExitCode == 1 || local == "":
		return "fetch tag " + r.Ref + " (missing in the clone)", nil
	case local != sha:
		return "fetch tag " + r.Ref + " (points at " + short(local) + " in the clone)", nil
	}
	return "", nil
}

func (r Repo) checkout(refspec, target string) []string {
	cmds := []string{r.fetch(refspec)}
	for _, rel := range r.Generated {
		cmds = append(cmds, r.guard(target, rel))
	}
	return append(cmds, r.inTree("checkout -q --detach "+q(target)))
}

// guard fails when the target commit tracks rel, or tracks one of its parent
// directories as a file or symlink: git would overwrite or remove the
// generated file. Each path is listed on its own (ls-tree hides a parent
// listed together with its children), and a git error fails the guard.
func (r Repo) guard(target, rel string) string {
	ls := func(p string) string { return r.inTree("ls-tree " + q(target) + " -- " + q(p)) }
	parts := strings.Split(rel, "/")
	parents := "p="
	if len(parts) > 1 {
		var cmds []string
		for i := 1; i < len(parts); i++ {
			cmds = append(cmds, ls(strings.Join(parts[:i], "/")))
		}
		parents = "p=$(" + strings.Join(cmds, " && ") + ")"
	}
	msg := rel + " (or a parent directory) is tracked by the repository at " + r.Ref + "; a template cannot write it"
	return parents + " && f=$(" + ls(rel) + `) || exit 1; if [ -n "$f" ] || printf '%s\n' "$p" | grep -qv -e '^$' -e '^040000 tree '; then echo ` + q(msg) + " >&2; exit 1; fi"
}

// planDelete removes the working tree for state absent, only when nothing on
// the host would be lost: no tracked file edited, and no file outside git
// except the ones nxgans templates wrote (listed in .git/info/exclude).
func (r Repo) planDelete(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	exclude, err := r.readExclude(ctx, t)
	if err != nil {
		return nil, err
	}
	generated := map[string]bool{}
	for _, p := range excludedTemplates(exclude) {
		generated[p] = true
	}
	out, err := run(ctx, t, r.inTree("status --porcelain --untracked-files=all --ignored=matching"))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the working tree status: %w", r.ID(), err)
	}
	// git skips a directory the owner cannot read with only a warning: its
	// files would be deleted without being listed.
	if warn := strings.TrimSpace(out.Stderr); warn != "" {
		return nil, fmt.Errorf("%s: git could not read the whole tree (%s); fix it by hand before state: absent", r.ID(), strings.SplitN(warn, "\n", 2)[0])
	}
	var edited, outside []string
	for _, line := range strings.Split(out.Stdout, "\n") {
		if len(line) <= 3 {
			continue
		}
		switch code, name := line[:2], line[3:]; {
		case code == "!!" && generated[name]:
		case code == "!!" || code == "??":
			outside = append(outside, name)
		default:
			edited = append(edited, name)
		}
	}
	if len(edited) > 0 {
		return nil, fmt.Errorf("%s: modified on the host: %s (copy them elsewhere or discard them by hand first; deleting the tree would lose them)", r.ID(), listSome(edited))
	}
	if len(outside) > 0 {
		return nil, fmt.Errorf("%s: has files that are not in git: %s (move them away or delete them by hand first)", r.ID(), listSome(outside))
	}
	// As root, nothing the owner cannot read hides from it. Under an
	// owner-controlled path it runs as Owner: a directory Owner cannot read
	// makes find fail, which refuses the delete too.
	others, err := run(ctx, t, r.sh("find "+q(r.Path)+" ! -user "+q(r.Owner)+" -print -quit"))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot check file owners: %w", r.ID(), err)
	}
	if f := strings.TrimSpace(others.Stdout); f != "" {
		return nil, fmt.Errorf("%s: has files owned by another user than %s: %s (move them away or delete them by hand first)", r.ID(), r.Owner, f)
	}
	head, err := run(ctx, t, r.inTree("rev-parse --verify -q 'HEAD^{commit}'"), 1)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read HEAD: %w", r.ID(), err)
	}
	sha := strings.TrimSpace(head.Stdout)
	if err := r.checkSavedWork(ctx, t, sha != ""); err != nil {
		return nil, err
	}
	at := "no commit checked out"
	if sha != "" {
		at = "at " + short(sha)
	}
	// With root-owned parents the path cannot be swapped; under an
	// owner-controlled one the delete runs as Owner, so a swapped path can
	// only reach what Owner could delete anyway. rm -rf does not follow
	// symlinks inside the tree.
	del := "p=" + q(r.Path) + `; if [ -L "$p" ] || [ ! -d "$p/.git" ]; then echo 'refusing to delete: not a git working tree' >&2; exit 1; fi; rm -rf -- "$p"`
	return []domain.Change{{Resource: r.ID(), Summary: "delete working tree (" + at + ")", Commands: []string{r.script(del)}}}, nil
}

// checkSavedWork fails when the clone holds work that lives only in .git: a
// stash, a local branch (nxgans checks out detached) or a commit made on the
// host (the HEAD reflog keeps it after HEAD moves away; any entry nxgans
// does not write counts).
func (r Repo) checkSavedWork(ctx context.Context, t ports.Transport, hasHead bool) error {
	saved := func(what string) error {
		return fmt.Errorf("%s: has work saved only in git (%s); push it elsewhere, or delete the directory by hand if it is not needed", r.ID(), what)
	}
	out, err := run(ctx, t, r.inTree("stash list"))
	if err != nil {
		return fmt.Errorf("%s: cannot list stashes: %w", r.ID(), err)
	}
	if strings.TrimSpace(out.Stdout) != "" {
		return saved("a stash")
	}
	if out, err = run(ctx, t, r.inTree("for-each-ref --format='%(refname)' refs/heads")); err != nil {
		return fmt.Errorf("%s: cannot list branches: %w", r.ID(), err)
	}
	if b := strings.Fields(out.Stdout); len(b) > 0 {
		return saved("branch " + strings.TrimPrefix(b[0], "refs/heads/"))
	}
	if !hasHead {
		return nil
	}
	if out, err = run(ctx, t, r.inTree("log -g --format=%gs HEAD")); err != nil {
		return fmt.Errorf("%s: cannot read the HEAD reflog: %w", r.ID(), err)
	}
	// nxgans only writes "checkout:" entries; anything else (commit, revert,
	// am, merge, pull, rebase, reset, ...) may point at a commit made here.
	for _, line := range strings.Split(out.Stdout, "\n") {
		if line != "" && !strings.HasPrefix(line, "checkout: ") {
			return saved("a local commit")
		}
	}
	return nil
}

// listSome joins up to ten names.
func listSome(names []string) string {
	if len(names) <= 10 {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:10], ", "), len(names)-10)
}

// excludedTemplates returns the paths in the nxgans block of an exclude file.
func excludedTemplates(exclude string) []string {
	var paths []string
	inBlock := false
	for _, line := range strings.Split(exclude, "\n") {
		switch {
		case line == excludeBegin:
			inBlock = true
		case line == excludeEnd:
			inBlock = false
		case inBlock && strings.HasPrefix(line, "/"):
			paths = append(paths, unescapePattern(line[1:]))
		}
	}
	return paths
}

// unescapePattern reverses excludePattern.
func unescapePattern(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] == '\\' && i+1 < len(p) {
			i++
		}
		b.WriteByte(p[i])
	}
	return b.String()
}

// checkHostEdits fails when a tracked file was changed on the host: a
// checkout would carry the edit along or stop half-way, and nxgans never
// discards it. Untracked files are left to git, which refuses a checkout
// that would overwrite one.
func (r Repo) checkHostEdits(ctx context.Context, t ports.Transport) error {
	out, err := run(ctx, t, r.inTree("status --porcelain --untracked-files=no"))
	if err != nil {
		return fmt.Errorf("%s: cannot read the working tree status: %w", r.ID(), err)
	}
	var edited []string
	for _, line := range strings.Split(out.Stdout, "\n") {
		if len(line) > 3 {
			edited = append(edited, line[3:])
		}
	}
	if len(edited) > 0 {
		return fmt.Errorf("%s: modified on the host: %s (commit, stash or discard them by hand; nxgans never discards host edits)", r.ID(), listSome(edited))
	}
	return nil
}

// checkUntracked fails when the checked-out commit tracks a generated file.
func (r Repo) checkUntracked(ctx context.Context, t ports.Transport) error {
	if len(r.Generated) == 0 {
		return nil
	}
	specs := make([]string, len(r.Generated))
	for i, rel := range r.Generated {
		specs[i] = q(":(literal)" + rel)
	}
	out, err := run(ctx, t, r.inTree("ls-files -- "+strings.Join(specs, " ")))
	if err != nil {
		return fmt.Errorf("%s: cannot list tracked files: %w", r.ID(), err)
	}
	if tracked := strings.Fields(out.Stdout); len(tracked) > 0 {
		return fmt.Errorf("%s: %s is tracked by the repository; a template cannot write it (remove it from git or write it elsewhere)", r.ID(), tracked[0])
	}
	return nil
}

const (
	excludeBegin = "# BEGIN nxgans templates"
	excludeEnd   = "# END nxgans templates"
)

func (r Repo) excludePath() string { return r.Path + "/.git/info/exclude" }

// readExclude returns .git/info/exclude, read as Owner ("" when missing).
func (r Repo) readExclude(ctx context.Context, t ports.Transport) (string, error) {
	script := "p=" + q(r.excludePath()) + `; if [ -e "$p" ]; then cat -- "$p"; else exit 3; fi`
	out, err := run(ctx, t, "runuser -u "+q(r.Owner)+" -- sh -c "+q(script), 3)
	if err != nil {
		return "", fmt.Errorf("%s: cannot read .git/info/exclude: %w", r.ID(), err)
	}
	return out.Stdout, nil
}

// excludeChange rewrites the nxgans block of .git/info/exclude when it is not
// the wanted one, keeping every other line. A file without the block is left
// alone while there is nothing to exclude.
func (r Repo) excludeChange(current string) (domain.Change, bool, error) {
	var kept []string
	inBlock, found := false, false
	for _, line := range strings.SplitAfter(current, "\n") {
		switch trimmed := strings.TrimRight(line, "\n"); {
		case trimmed == excludeBegin:
			inBlock, found = true, true
		case trimmed == excludeEnd:
			inBlock = false
		case !inBlock && line != "":
			kept = append(kept, line)
		}
	}
	if inBlock {
		return domain.Change{}, false, fmt.Errorf("%s: .git/info/exclude has %q without %q (fix it by hand)", r.ID(), excludeBegin, excludeEnd)
	}
	if !found && len(r.Generated) == 0 {
		return domain.Change{}, false, nil
	}
	want := strings.Join(kept, "")
	if want != "" && !strings.HasSuffix(want, "\n") {
		want += "\n"
	}
	if len(r.Generated) > 0 {
		want += excludeBegin + "\n"
		for _, rel := range r.Generated {
			want += "/" + excludePattern(rel) + "\n"
		}
		want += excludeEnd + "\n"
	}
	if want == current {
		return domain.Change{}, false, nil
	}
	summary := fmt.Sprintf("exclude %d template file(s) from git in .git/info/exclude", len(r.Generated))
	if len(r.Generated) == 0 {
		summary = "remove the nxgans block from .git/info/exclude"
	}
	return domain.Change{
		Resource: r.ID(),
		Summary:  summary,
		Uploads:  []domain.Upload{{Path: r.excludePath(), Content: []byte(want), Mode: 0o644, User: r.Owner}},
	}, true, nil
}

// excludePattern escapes the gitignore pattern characters of a path.
func excludePattern(rel string) string {
	var b strings.Builder
	for _, c := range rel {
		if strings.ContainsRune(`\*?[`, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	s := b.String()
	if strings.HasSuffix(s, " ") { // a trailing space would be dropped by git
		s = strings.TrimSuffix(s, " ") + `\ `
	}
	return s
}

var (
	errGitMissing = errors.New("git is not installed")
	errKeyPending = errors.New("deploy key is not installed yet")
)

// resolve returns what to fetch and the commit it points to. A commit hash
// needs no network; a tag (peeled to its commit) wins over a branch with the
// same name, as in git. ls-remote runs outside any working tree, so it is
// safe as the connecting user and works before Owner exists.
func (r Repo) resolve(ctx context.Context, t ports.Transport) (refspec, sha string, err error) {
	if commitHash.MatchString(r.Ref) {
		return r.Ref, r.Ref, nil
	}
	if r.Key != nil {
		current, err := r.Key.current(ctx, t)
		if err != nil {
			return "", "", err
		}
		if !current {
			return r.Ref, "", errKeyPending
		}
	}
	tag, peeled, branch := "refs/tags/"+r.Ref, "refs/tags/"+r.Ref+"^{}", "refs/heads/"+r.Ref
	cmd := r.git() + " ls-remote -- " + q(r.URL) + " " + q(tag) + " " + q(peeled) + " " + q(branch)
	out, err := run(ctx, t, cmd, 127)
	if err != nil {
		return "", "", fmt.Errorf("%s: cannot resolve ref %q: %w", r.ID(), r.Ref, err)
	}
	if out.ExitCode == 127 {
		return r.Ref, "", errGitMissing
	}
	refs := map[string]string{}
	for _, line := range strings.Split(out.Stdout, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			refs[f[1]] = f[0]
		}
	}
	switch {
	case refs[peeled] != "":
		return tag, refs[peeled], nil
	case refs[tag] != "":
		return tag, refs[tag], nil
	case refs[branch] != "":
		return branch, refs[branch], nil
	}
	return "", "", fmt.Errorf("%s: ref %q not found in %s (want a tag, a branch or a full commit hash)", r.ID(), r.Ref, r.URL)
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func (r Repo) validate() error {
	if !path.IsAbs(r.Path) || strings.ContainsAny(r.Path, "\n\x00") {
		return fmt.Errorf("%s: path must be absolute", r.ID())
	}
	if path.Clean(r.Path) != r.Path {
		return fmt.Errorf("%s: path must be canonical (use %s)", r.ID(), path.Clean(r.Path))
	}
	if r.Path == "/" {
		return fmt.Errorf("%s: path cannot be the root directory", r.ID())
	}
	state, err := validState(r.State)
	if err != nil {
		return fmt.Errorf("%s: %w", r.ID(), err)
	}
	if state == StateAbsent {
		if r.Key != nil || len(r.Generated) > 0 {
			return fmt.Errorf("%s: state absent takes no deploy key or templates", r.ID())
		}
		if r.Owner == "" {
			return fmt.Errorf("%s: owner is required (git runs as this user)", r.ID())
		}
		if err := validName("user", r.Owner); err != nil {
			return fmt.Errorf("%s: %w", r.ID(), err)
		}
		return nil
	}
	_, isSSH := RepoSSHHost(r.URL)
	switch {
	case r.Key != nil && !isSSH:
		return fmt.Errorf("%s: url must be ssh (git@host:org/app.git or ssh://git@host/org/app.git) when deploy_key is set", r.ID())
	case r.Key == nil && isSSH:
		return fmt.Errorf("%s: ssh urls need deploy_key (a public repo uses its https:// url)", r.ID())
	case r.Key == nil && !httpsURL.MatchString(r.URL):
		return fmt.Errorf("%s: url must be an https:// URL without spaces or quotes", r.ID())
	}
	if r.Key != nil && (r.Key.Repo != r.Path || r.Key.Owner != r.Owner) {
		return fmt.Errorf("%s: deploy key belongs to another repo or owner", r.ID())
	}
	if r.Ref == "" {
		return fmt.Errorf("%s: ref is required (a tag, a branch or a full commit hash)", r.ID())
	}
	if !gitRefName.MatchString(r.Ref) || strings.Contains(r.Ref, "..") || strings.Contains(r.Ref, "//") ||
		strings.HasSuffix(r.Ref, "/") || strings.HasSuffix(r.Ref, ".") || strings.HasSuffix(r.Ref, ".lock") {
		return fmt.Errorf("%s: invalid ref %q", r.ID(), r.Ref)
	}
	if r.Owner == "" {
		return fmt.Errorf("%s: owner is required (git runs as this user)", r.ID())
	}
	for _, rel := range r.Generated {
		if rel == "" || path.IsAbs(rel) || path.Clean(rel) != rel || strings.HasPrefix(rel, "../") || rel == ".." ||
			rel == ".git" || strings.HasPrefix(rel, ".git/") || strings.ContainsAny(rel, "\n\x00") {
			return fmt.Errorf("%s: invalid generated file %q", r.ID(), rel)
		}
	}
	if err := validName("user", r.Owner); err != nil {
		return fmt.Errorf("%s: %w", r.ID(), err)
	}
	return nil
}
