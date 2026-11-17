package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const (
	// AppImageDir holds every managed AppImage. It is fixed and root-owned so
	// no other user can swap a file between the download and the rename.
	AppImageDir     = "/opt/appimages"
	appImageMode    = "755"
	appImageMissing = 4
)

var (
	appImageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	sha256Hex    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	httpsURL     = regexp.MustCompile(`^https://[^\s'"\\]+$`)
)

// AppImage manages a single-file application downloaded from URL into
// /opt/appimages/<Name>.AppImage with mode 0755. SHA256 is mandatory: the file
// is downloaded to a temporary file, checked, and only then moved into place.
// The host needs curl or wget.
type AppImage struct {
	Name   string
	State  string
	URL    string
	SHA256 string
}

func (a AppImage) ID() string { return "appimage[" + a.Name + "]" }

// Path is where the AppImage is installed.
func (a AppImage) Path() string { return AppImageDir + "/" + a.Name + ".AppImage" }

func (a AppImage) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := a.validate()
	if err != nil {
		return nil, err
	}
	query := "p=" + q(a.Path()) + `; if [ -L "$p" ] || [ ! -f "$p" ]; then exit 4; fi; sha256sum -- "$p" | cut -d ' ' -f 1; stat -c '%u:%g %a' -- "$p"`
	out, err := run(ctx, t, query, appImageMissing)
	if err != nil {
		return nil, err
	}
	present := out.ExitCode == 0
	if err := checkAppImageDir(ctx, t); err != nil {
		return nil, fmt.Errorf("%s: %w", a.ID(), err)
	}
	if state == StateAbsent {
		if !present {
			return nil, nil
		}
		return []domain.Change{a.change("remove AppImage", "rm -f -- "+q(a.Path()))}, nil
	}
	if !present {
		return []domain.Change{a.change("download AppImage", a.downloadCmd())}, nil
	}
	fields := strings.Fields(out.Stdout)
	if len(fields) != 3 || fields[0] != a.SHA256 {
		return []domain.Change{a.change("replace AppImage (sha256 differs)", a.downloadCmd())}, nil
	}
	// Only root can write into the directory, but a file could still have
	// been given to another user, who could then rewrite the program.
	var summary []string
	var cmds []string
	if fields[1] != "0:0" {
		summary = append(summary, "owner root:root")
		cmds = append(cmds, "chown 0:0 -- "+q(a.Path()))
	}
	if fields[2] != appImageMode {
		summary = append(summary, "mode "+fields[2]+" -> 0"+appImageMode)
		cmds = append(cmds, "chmod 0"+appImageMode+" -- "+q(a.Path()))
	}
	if len(cmds) == 0 {
		return nil, nil
	}
	return []domain.Change{{Resource: a.ID(), Summary: "set " + strings.Join(summary, ", "), Commands: cmds}}, nil
}

// downloadCmd downloads into a temporary file in the same directory, checks
// the sha256, and renames it into place; on any failure the temporary file is
// removed and the installed file is left untouched, also when the session is
// cut (hangup) or the run is stopped. A download that stalls fails instead of
// hanging the apply: curl gives up after 30s without a connection or 60s below
// 1 KB/s, wget (GNU or BusyBox) after 60s without data.
func (a AppImage) downloadCmd() string {
	fetch := `if command -v curl >/dev/null 2>&1; then curl -fsSL --proto '=https' --connect-timeout 30 --speed-limit 1024 --speed-time 60 -o "$tmp" -- ` + q(a.URL) +
		`; else wget -q -T 60 -O "$tmp" -- ` + q(a.URL) + `; fi`
	return "mkdir -p -m 0755 " + AppImageDir + " && tmp=$(mktemp " + AppImageDir + "/.nxgans.XXXXXX) && trap 'rm -f -- \"$tmp\"; exit 129' HUP INT TERM && { " +
		fetch + " && echo '" + a.SHA256 + `  '"$tmp" | sha256sum -c - >/dev/null && chmod 0` + appImageMode + ` "$tmp" && mv -f -- "$tmp" ` + q(a.Path()) +
		`; } || { rc=$?; [ -n "$tmp" ] && rm -f -- "$tmp"; exit "$rc"; }`
}

// checkAppImageDir refuses a directory that another user could write to.
func checkAppImageDir(ctx context.Context, t ports.Transport) error {
	out, err := run(ctx, t, "[ -d "+AppImageDir+" ] || exit 4; stat -c '%u %a' -- "+AppImageDir, appImageMissing)
	if err != nil || out.ExitCode != 0 {
		return err
	}
	var uid int
	var mode uint32
	if _, err := fmt.Sscanf(strings.TrimSpace(out.Stdout), "%d %o", &uid, &mode); err != nil {
		return fmt.Errorf("unexpected stat output for %s: %q", AppImageDir, out.Stdout)
	}
	if uid != 0 || mode&0o022 != 0 {
		return fmt.Errorf("refusing: %s must be owned by root and not writable by group or others (sudo chown root:root %s && sudo chmod 755 %s)", AppImageDir, AppImageDir, AppImageDir)
	}
	return nil
}

func (a AppImage) validate() (string, error) {
	if !appImageName.MatchString(a.Name) || strings.Contains(a.Name, "..") {
		return "", fmt.Errorf("invalid AppImage name %q (letters, digits, . _ -)", a.Name)
	}
	state, err := validState(a.State)
	if err != nil {
		return "", fmt.Errorf("%s: %w", a.ID(), err)
	}
	if state == StateAbsent {
		return state, nil
	}
	if !httpsURL.MatchString(a.URL) {
		return "", fmt.Errorf("%s: url must be an https:// URL without spaces or quotes", a.ID())
	}
	if !sha256Hex.MatchString(a.SHA256) {
		return "", fmt.Errorf("%s: sha256 is required (64 lowercase hex characters)", a.ID())
	}
	return state, nil
}

func (a AppImage) change(summary, cmd string) domain.Change {
	return domain.Change{Resource: a.ID(), Summary: summary, Commands: []string{cmd}}
}
