package modules

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// WindowsPath returns p as a canonical absolute Windows path: drive letter in
// upper case, backslashes ("/" is accepted), no empty or "." components and
// no trailing backslash. Relative and UNC paths, "..", a bare drive root and
// characters Windows does not allow in names are errors.
func WindowsPath(p string) (string, error) {
	s := strings.ReplaceAll(p, "/", `\`)
	if len(s) < 3 || s[1] != ':' || s[2] != '\\' || !isLetter(s[0]) {
		return "", fmt.Errorf(`path must be an absolute Windows path with a drive letter (for example C:\app\config.ini), got %q`, p)
	}
	var parts []string
	for _, c := range strings.Split(s[3:], `\`) {
		switch c {
		case "", ".":
			continue
		case "..":
			return "", fmt.Errorf(`path %q must not contain ".."`, p)
		}
		if strings.ContainsAny(c, "<>:\"|?*") || strings.IndexFunc(c, func(r rune) bool { return r < 32 }) >= 0 {
			return "", fmt.Errorf("path %q has a character Windows does not allow in names", p)
		}
		if strings.HasSuffix(c, ".") || strings.HasSuffix(c, " ") {
			// Windows drops them, so C:\app. would be C:\app under another name.
			return "", fmt.Errorf("path %q has a name that ends with a dot or a space", p)
		}
		parts = append(parts, c)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("path %q is a drive root; manage a file or folder below it", p)
	}
	return strings.ToUpper(s[:1]) + `:\` + strings.Join(parts, `\`), nil
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// winParents returns the parent folders of a canonical Windows path, from the
// drive root down: C:\a\b -> C:\, C:\a.
func winParents(p string) []string {
	parts := strings.Split(p, `\`)
	dirs := []string{parts[0] + `\`}
	for i := 2; i < len(parts); i++ {
		dirs = append(dirs, strings.Join(parts[:i], `\`))
	}
	return dirs
}

// WinParent returns the folder that contains a canonical Windows path.
func WinParent(p string) string {
	dirs := winParents(p)
	return dirs[len(dirs)-1]
}

// WinFile is a files entry on a Windows host: an existing file or folder whose
// owner is managed, or a folder created when missing. Permissions are inherited
// from the parent folder. Path is canonical (see WindowsPath).
type WinFile struct {
	Path  string
	Owner string // account name, compared by SID; empty leaves it as is
	State string // "" (must exist) or "directory" (created when missing)
}

func (f WinFile) ID() string { return "file[" + f.Path + "]" }

func (f WinFile) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	switch {
	case f.State != "" && f.State != StateDirectory:
		return nil, fmt.Errorf("%s: invalid state %q (want directory, or leave it empty for an existing path)", f.ID(), f.State)
	case f.State == "" && f.Owner == "":
		return nil, fmt.Errorf("%s: nothing to manage (set owner, or state: directory)", f.ID())
	}
	cur, err := winInspect(ctx, t, f.ID(), f.Path, f.Owner, false)
	if err != nil {
		return nil, err
	}
	switch {
	case cur.kind == "missing" && f.State == StateDirectory:
		cmds := []string{"$p = " + psv(f.Path) + "; [IO.Directory]::CreateDirectory($p) | Out-Null"}
		if cur.wantSID != "" {
			cmds = append(cmds, setOwner(f.Path, cur.wantSID))
		}
		return []domain.Change{{Resource: f.ID(), Summary: "create directory", Commands: cmds}}, nil
	case cur.kind == "missing":
		return nil, fmt.Errorf("%s: does not exist (use state: directory to create a directory, or a template to create a file)", f.ID())
	case f.State == StateDirectory && cur.kind != "directory":
		return nil, fmt.Errorf("%s: exists and is not a directory", f.ID())
	}
	return cur.ownerChange(f.ID(), f.Path, f.Owner), nil
}

// winState is what the inspection script found at a path.
type winState struct {
	kind            string // "file", "directory" or "missing"
	ownerSID, owner string // current owner (SID and account name)
	wantSID         string // SID of the wanted owner, when one was given
	hash            string // SHA-256 of a file, when asked for
	parentExists    bool
}

// ownerChange returns the change that gives path the wanted owner, if any.
func (s winState) ownerChange(id, path, owner string) []domain.Change {
	if s.wantSID == "" || s.wantSID == s.ownerSID {
		return nil
	}
	return []domain.Change{{Resource: id, Summary: fmt.Sprintf("owner %s -> %s", s.owner, owner), Commands: []string{setOwner(path, s.wantSID)}}}
}

// setOwner gives path the owner sid; icacls enables the privilege needed to
// give a file to another account.
func setOwner(path, sid string) string {
	return "$p = " + psv(path) + "; icacls $p /setowner '*" + sid + "' /Q | Out-Null; exit $LASTEXITCODE"
}

// psv returns a PowerShell expression giving s. User values never appear in
// a script as string literals: PowerShell also ends a '...' string at the
// quotes U+2018-U+201B, so they travel base64-encoded.
func psv(s string) string {
	return "[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(s)) + "'))"
}

// sidPattern is a security identifier as the inspection prints it; it is
// checked before a SID goes into a command.
var sidPattern = regexp.MustCompile(`^S-1(-[0-9]+)+$`)

// Exit codes of the inspection script.
const (
	winReparse       = 5 // the path itself is a symbolic link or junction
	winReparseParent = 6 // a parent is; stderr names it
	winNoAccount     = 7 // the owner account does not exist
	winParentFile    = 8 // a parent is a file; stderr names it
)

// winInspect runs the inspection script. It refuses reparse points in path and
// its existing parents, resolves owner to a SID and, with hash, returns the
// SHA-256 of a file. Errors are written as plain text: PowerShell 5.1 would
// otherwise send them as CLIXML when stdin is not a console.
func winInspect(ctx context.Context, t ports.Transport, id, path, owner string, hash bool) (winState, error) {
	withHash := "$false"
	if hash {
		withHash = "$true"
	}
	// Each value appears once; the parents are worked out on the host, so the
	// script stays small for long paths (cmd.exe takes at most 8191 characters).
	// A missing item is an ItemNotFoundException, or no item at all on
	// PowerShell 5.1 when a parent's name has [ ].
	script := `$ErrorActionPreference = 'Stop'
try {
$p = ` + psv(path) + `
$owner = ` + psv(owner) + `
$want = ''
if ($owner -ne '') {
  try { $want = (New-Object Security.Principal.NTAccount($owner)).Translate([Security.Principal.SecurityIdentifier]).Value } catch { exit 7 }
}
$parts = $p.Split('\'); $parents = @($parts[0] + '\')
for ($n = 1; $n -lt $parts.Length - 1; $n++) { $parents += ($parts[0..$n] -join '\') }
$parent = 'yes'
foreach ($d in $parents) {
  try { $i = Get-Item -LiteralPath $d -Force } catch [Management.Automation.ItemNotFoundException] { $i = $null }
  if ($null -eq $i) { $parent = 'no'; break }
  if ($i.Attributes -band [IO.FileAttributes]::ReparsePoint) { [Console]::Error.WriteLine($d); exit 6 }
  if (-not $i.PSIsContainer) { [Console]::Error.WriteLine($d); exit 8 }
}
try { $i = Get-Item -LiteralPath $p -Force } catch [Management.Automation.ItemNotFoundException] { $i = $null }
if ($null -eq $i) { Write-Output "missing|||$want||$parent"; exit 0 }
if ($i.Attributes -band [IO.FileAttributes]::ReparsePoint) { exit 5 }
$kind = 'file'; if ($i.PSIsContainer) { $kind = 'directory' }
$acl = Get-Acl -LiteralPath $p
$hash = ''
if (` + withHash + ` -and $kind -eq 'file') { $hash = (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() }
Write-Output ($kind + '|' + $acl.GetOwner([Security.Principal.SecurityIdentifier]).Value + '|' + $acl.Owner + '|' + $want + '|' + $hash + '|yes')
} catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }`
	out, err := t.Run(ctx, script)
	if err != nil {
		return winState{}, fmt.Errorf("%s: cannot inspect: %w", id, err)
	}
	switch out.ExitCode {
	case 0:
	case winReparse:
		return winState{}, fmt.Errorf("%s: refusing to manage a symbolic link or junction", id)
	case winReparseParent:
		return winState{}, fmt.Errorf("%s: refusing a path below a symbolic link or junction (%s)", id, strings.TrimSpace(out.Stderr))
	case winParentFile:
		return winState{}, fmt.Errorf("%s: parent %s is not a directory", id, strings.TrimSpace(out.Stderr))
	case winNoAccount:
		return winState{}, fmt.Errorf("%s: owner %q: no such account on the host", id, owner)
	default:
		return winState{}, fmt.Errorf("%s: cannot inspect: exited %d: %s", id, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	fields := strings.Split(strings.TrimSpace(out.Stdout), "|")
	if len(fields) != 6 {
		return winState{}, fmt.Errorf("%s: unexpected inspection output %q", id, out.Stdout)
	}
	s := winState{kind: fields[0], ownerSID: fields[1], owner: fields[2], wantSID: fields[3], hash: fields[4], parentExists: fields[5] == "yes"}
	if s.kind != "file" && s.kind != "directory" && s.kind != "missing" ||
		s.ownerSID != "" && !sidPattern.MatchString(s.ownerSID) || s.wantSID != "" && !sidPattern.MatchString(s.wantSID) {
		return winState{}, fmt.Errorf("%s: unexpected inspection output %q", id, out.Stdout)
	}
	return s, nil
}

// WinTemplate is a templates entry on a Windows host: Content (already
// rendered) is written as it is, over stdin, to a temporary file next to Path
// that then replaces it. Permissions are inherited from the parent folder.
type WinTemplate struct {
	Path    string // canonical (see WindowsPath)
	Owner   string // account name, compared by SID; empty leaves it as is
	Content []byte
	Source  string // local template path, shown in summaries
	Dir     string // parent folder a files entry (state: directory) creates earlier in the run, if any
}

func (t WinTemplate) ID() string { return "template[" + t.Path + "]" }

func (t WinTemplate) Plan(ctx context.Context, tr ports.Transport) ([]domain.Change, error) {
	cur, err := winInspect(ctx, tr, t.ID(), t.Path, t.Owner, true)
	if err != nil {
		return nil, err
	}
	switch {
	case cur.kind == "directory":
		return nil, fmt.Errorf("%s: refusing to overwrite a directory", t.ID())
	case cur.kind == "missing" && !cur.parentExists:
		// The files entry that creates Dir runs earlier in the same apply, and
		// the template is planned again right before it is written.
		if t.Dir != "" && strings.EqualFold(t.Dir, WinParent(t.Path)) {
			return []domain.Change{t.upload(cur, "create from template "+t.Source+" (after its directory is created)")}, nil
		}
		return nil, fmt.Errorf("%s: folder %s does not exist (create it with a files entry with state: directory)", t.ID(), WinParent(t.Path))
	case cur.kind == "missing":
		return []domain.Change{t.upload(cur, "create from template "+t.Source)}, nil
	case cur.hash != hashHex(t.Content):
		return []domain.Change{t.upload(cur, "update content from template "+t.Source)}, nil
	}
	return cur.ownerChange(t.ID(), t.Path, t.Owner), nil // content is right: only the owner may differ
}

// upload writes the content, then gives the file its owner, also when it had
// it already: a replaced file keeps its permissions ([IO.File]::Replace) but
// not its owner; a new one inherits its permissions.
func (t WinTemplate) upload(cur winState, summary string) domain.Change {
	write := `$ErrorActionPreference = 'Stop'
$p = ` + psv(t.Path) + `
$tmp = $p + '.nxgans-tmp'
try {
$in = [Console]::OpenStandardInput(); $ms = New-Object IO.MemoryStream; $in.CopyTo($ms)
[IO.File]::WriteAllBytes($tmp, $ms.ToArray())
if (Test-Path -LiteralPath $p) { [IO.File]::Replace($tmp, $p, [NullString]::Value) } else { [IO.File]::Move($tmp, $p) }
} catch { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue; [Console]::Error.WriteLine($_.Exception.Message); exit 1 }`
	ch := domain.Change{
		Resource: t.ID(),
		Summary:  fmt.Sprintf("%s (%d bytes)", summary, len(t.Content)),
		Uploads:  []domain.Upload{{Path: t.Path, Content: t.Content, Command: write}},
	}
	if cur.wantSID != "" {
		ch.Commands = []string{setOwner(t.Path, cur.wantSID)}
	}
	return ch
}
