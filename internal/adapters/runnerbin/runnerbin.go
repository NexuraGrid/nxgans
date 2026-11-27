// Package runnerbin puts the nxgans binary a detached job runs on the
// target. The operator's PC sends it over the host's own connection, so the
// target never needs internet for it. It is kept at a fixed place, one
// version at a time, and reused while its SHA-256 matches:
//
//	/var/lib/nxgans/bin/<version>/nxgans          root jobs
//	~/.local/lib/nxgans/bin/<version>/nxgans      rootless jobs
package runnerbin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Dir is where a Linux target keeps its runner binaries.
func Dir(root bool, home string) string {
	if root {
		return "/var/lib/nxgans/bin"
	}
	return path.Join(home, ".local/lib/nxgans/bin")
}

// validVersion is a version that may name a directory.
var validVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// Platform asks a Linux target for its OS and architecture, as Go names
// them (linux/amd64, linux/arm64). An architecture nxgans is not built for
// keeps the machine's own name (linux/armv7l).
func Platform(ctx context.Context, t ports.Transport) (goos, goarch string, err error) {
	out, err := t.Run(ctx, "uname -sm")
	if err != nil {
		return "", "", fmt.Errorf("find the platform: %w", err)
	}
	f := strings.Fields(out.Stdout)
	if out.ExitCode != 0 || len(f) != 2 {
		return "", "", fmt.Errorf("find the platform: uname -sm gave %q", strings.TrimSpace(out.Stdout+out.Stderr))
	}
	goos, goarch = strings.ToLower(f[0]), strings.ToLower(f[1])
	switch goarch {
	case "x86_64", "amd64":
		goarch = "amd64"
	case "aarch64", "arm64":
		goarch = "arm64"
	}
	return goos, goarch, nil
}

// Binary is a runner binary to put on a target.
type Binary struct {
	Data []byte
	// Version is the nxgans version it must report with -V; empty for a
	// binary given with --runner-binary, which may be another version.
	Version string
}

// Install puts bin in dir on the target, unless a binary with the same
// SHA-256 is already there under its version, and runs it with -V to learn
// its version (and check it runs there at all). It keeps only that version
// in dir and returns the binary's path and its version.
func Install(ctx context.Context, t ports.Transport, dir string, bin Binary) (string, string, error) {
	sum := sha256.Sum256(bin.Data)
	want := hex.EncodeToString(sum[:])

	found, err := lookup(ctx, t, dir, want)
	if err != nil {
		return "", "", err
	}
	if found != "" {
		v, err := versionOf(ctx, t, found)
		if err == nil && found == path.Join(dir, v, "nxgans") && (bin.Version == "" || v == bin.Version) {
			return found, v, keepOnly(ctx, t, dir, v, "")
		}
		// Not usable as it is (another version's name, or it does not
		// run): send it again.
	}

	tmp, err := upload(ctx, t, dir, want, bin.Data)
	if err != nil {
		return "", "", err
	}
	discard := func() { t.Run(context.WithoutCancel(ctx), "rm -rf -- "+q(tmp)) }
	v, err := versionOf(ctx, t, path.Join(tmp, "nxgans"))
	if err == nil && bin.Version != "" && v != bin.Version {
		err = fmt.Errorf("the runner binary reports nxgans %s, want %s", v, bin.Version)
	}
	if err == nil {
		err = keepOnly(ctx, t, dir, v, tmp)
	}
	if err != nil {
		discard()
		return "", "", err
	}
	return path.Join(dir, v, "nxgans"), v, nil
}

// lookup returns a binary with checksum sum in a version directory of dir,
// or "".
func lookup(ctx context.Context, t ports.Transport, dir, sum string) (string, error) {
	out, err := t.Run(ctx, "for f in "+q(dir)+"/*/nxgans; do\n"+
		"  [ -f \"$f\" ] && [ ! -L \"$f\" ] || continue\n"+
		"  [ \"$(sha256sum < \"$f\" | cut -d' ' -f1)\" = "+sum+" ] && { printf '%s' \"$f\"; exit 0; }\n"+
		"done\nexit 3")
	if err != nil {
		return "", fmt.Errorf("look for the runner binary: %w", err)
	}
	switch out.ExitCode {
	case 0:
		return out.Stdout, nil
	case 3:
		return "", nil
	}
	return "", fmt.Errorf("look for the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}

// upload sends data to a new temporary directory of dir, checks it arrived
// whole and returns that directory.
func upload(ctx context.Context, t ports.Transport, dir, sum string, data []byte) (string, error) {
	out, err := t.RunInput(ctx, "set -e\numask 022\nmkdir -p -- "+q(dir)+"\n"+
		"tmp=$(mktemp -d -- "+q(path.Join(dir, ".upload.XXXXXX"))+")\n"+
		"cat > \"$tmp/nxgans\"\n"+
		"[ \"$(sha256sum < \"$tmp/nxgans\" | cut -d' ' -f1)\" = "+sum+" ] || { rm -rf -- \"$tmp\"; echo 'the upload arrived damaged' >&2; exit 1; }\n"+
		"chmod 0755 -- \"$tmp\" \"$tmp/nxgans\"\nprintf '%s' \"$tmp\"", data)
	if err != nil {
		return "", fmt.Errorf("upload the runner binary: %w", err)
	}
	if out.ExitCode != 0 || !strings.HasPrefix(out.Stdout, dir+"/.upload.") {
		return "", fmt.Errorf("upload the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return out.Stdout, nil
}

// keepOnly moves the binary uploaded to tmp (if any) to version's directory
// and deletes every other version in dir.
func keepOnly(ctx context.Context, t ports.Transport, dir, version, tmp string) error {
	final := path.Join(dir, version, "nxgans")
	script := "set -e\n"
	if tmp != "" {
		script += "mkdir -p -- " + q(path.Dir(final)) + "\nmv -f -- " + q(path.Join(tmp, "nxgans")) + " " + q(final) + "\nrmdir -- " + q(tmp) + "\n"
	}
	script += "cd -- " + q(dir) + "\nfor e in *; do [ \"$e\" = " + q(version) + " ] || [ ! -e \"$e\" ] || rm -rf -- \"$e\"; done\n" +
		// Uploads an interrupted launch left behind; a recent one may be
		// another launch's, still going.
		"find . -mindepth 1 -maxdepth 1 -name '.upload.*' -mmin +60 -exec rm -rf -- {} +\n"
	out, err := t.Run(ctx, script)
	if err != nil {
		return fmt.Errorf("install the runner binary: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("install the runner binary: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// versionOf runs file -V on the target and returns the version it reports.
func versionOf(ctx context.Context, t ports.Transport, file string) (string, error) {
	out, err := t.Run(ctx, q(file)+" -V")
	if err != nil {
		return "", fmt.Errorf("run the runner binary: %w", err)
	}
	f := strings.Fields(out.Stdout)
	if out.ExitCode != 0 || len(f) < 2 || f[0] != "nxgans" {
		return "", fmt.Errorf("the runner binary does not run on the host (%s -V exited %d): %s", file, out.ExitCode, strings.TrimSpace(out.Stderr+out.Stdout))
	}
	if !validVersion.MatchString(f[1]) {
		return "", fmt.Errorf("the runner binary reports an unusable version %q", f[1])
	}
	return f[1], nil
}

// ErrNoBinary is matched (errors.Is) by the error Pick returns when no
// runner binary of the operator's version is at hand for the target's
// platform.
var ErrNoBinary = errors.New("no runner binary")

// noBinary is that error; its text is the refusal alone.
type noBinary struct{ msg string }

func (e *noBinary) Error() string        { return e.msg }
func (e *noBinary) Is(target error) bool { return target == ErrNoBinary }

// Source says where runner binaries can come from.
type Source struct {
	Version string // the operator's nxgans version
	// Override is a binary given with --runner-binary; it wins.
	Override string
	// Own is the operator's own binary, for LocalOS/LocalArch.
	Own                func() (string, error)
	LocalOS, LocalArch string
	// BaseURL is the installer site, which publishes the latest version only.
	BaseURL string
	Client  *http.Client
}

// Pick returns the runner binary for a goos/goarch target.
func Pick(ctx context.Context, s Source, goos, goarch string) (Binary, error) {
	if s.Override != "" {
		data, err := os.ReadFile(s.Override)
		if err != nil {
			return Binary{}, fmt.Errorf("--runner-binary: %w", err)
		}
		return Binary{Data: data}, nil
	}
	if goos == s.LocalOS && goarch == s.LocalArch {
		exe, err := s.Own()
		if err != nil {
			return Binary{}, fmt.Errorf("find this nxgans binary: %w", err)
		}
		data, err := os.ReadFile(exe)
		if err != nil {
			return Binary{}, fmt.Errorf("read this nxgans binary: %w", err)
		}
		return Binary{Data: data, Version: s.Version}, nil
	}
	none := &noBinary{fmt.Sprintf("no nxgans %s binary for %s/%s: pass --runner-binary", s.Version, goos, goarch)}
	if s.BaseURL == "" || (goarch != "amd64" && goarch != "arm64") {
		return Binary{}, none
	}
	site, err := fetch(ctx, s, "/version", 64)
	if err != nil || strings.TrimSpace(string(site)) != s.Version {
		return Binary{}, none // the site has another version, or cannot be reached
	}
	sums, err := fetch(ctx, s, "/bin/SHA256SUMS", 1<<16)
	if err != nil {
		return Binary{}, fmt.Errorf("download the nxgans %s binary for %s/%s: %w", s.Version, goos, goarch, err)
	}
	name := goos + "-" + goarch + "/nxgans"
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			want = f[0]
		}
	}
	if want == "" {
		return Binary{}, none
	}
	data, err := fetch(ctx, s, "/bin/"+name, 256<<20)
	if err != nil {
		return Binary{}, fmt.Errorf("download the nxgans %s binary for %s/%s: %w", s.Version, goos, goarch, err)
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want {
		return Binary{}, fmt.Errorf("download the nxgans %s binary for %s/%s: its checksum does not match %s/bin/SHA256SUMS", s.Version, goos, goarch, s.BaseURL)
	}
	return Binary{Data: data, Version: s.Version}, nil
}

func fetch(ctx context.Context, s Source, p string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(s.BaseURL, "/")+p, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{}
	if s.Client != nil {
		client = *s.Client
	}
	// The checksums come from the same site, so the connection to it is
	// what vouches for the binary: never follow it off HTTPS.
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return fmt.Errorf("refusing a redirect from HTTPS to %s", r.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", req.URL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes", req.URL, limit)
	}
	return data, nil
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
