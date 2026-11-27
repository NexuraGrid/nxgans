package runnerbin_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/adapters/runnerbin"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

var ctx = context.Background()

// fakeBinary is a script that answers -V like nxgans does.
func fakeBinary(version string) []byte {
	return []byte("#!/bin/sh\n[ \"$1\" = -V ] && { echo 'nxgans " + version + " (abc1234, 2026-11-27)'; exit 0; }\nexit 2\n")
}

// uploads counts the commands that sent data.
type uploads struct {
	ports.Transport
	n int
}

func (u *uploads) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	if len(stdin) > 0 {
		u.n++
	}
	return u.Transport.RunInput(ctx, cmd, stdin)
}

func (u *uploads) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return u.RunInput(ctx, cmd, nil)
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func linuxOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("runs the shell scripts of a Linux target")
	}
}

func TestInstallUploadsOnceAndReusesWhileTheChecksumMatches(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	tr := &uploads{Transport: local.New()}
	bin := runnerbin.Binary{Data: fakeBinary("v9.9.9"), Version: "v9.9.9"}

	p, v, err := runnerbin.Install(ctx, tr, dir, bin)
	if err != nil {
		t.Fatal(err)
	}
	if p != filepath.Join(dir, "v9.9.9", "nxgans") || v != "v9.9.9" || tr.n != 1 {
		t.Fatalf("path %s version %s uploads %d", p, v, tr.n)
	}
	if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("binary: %v %v", info, err)
	}
	if _, _, err := runnerbin.Install(ctx, tr, dir, bin); err != nil || tr.n != 1 {
		t.Fatalf("second install: %v, uploads %d", err, tr.n)
	}
	if got := entries(t, dir); !slices.Equal(got, []string{"v9.9.9"}) {
		t.Fatalf("dir holds %v", got)
	}
}

// Only one version is kept: older ones are removed when another is
// installed.
func TestInstallRemovesOtherVersions(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	if _, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: fakeBinary("v1.0.0"), Version: "v1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: fakeBinary("v1.1.0"), Version: "v1.1.0"}); err != nil {
		t.Fatal(err)
	}
	if got := entries(t, dir); !slices.Equal(got, []string{"v1.1.0"}) {
		t.Fatalf("dir holds %v", got)
	}
}

// A binary given with --runner-binary has no expected version: it is
// installed under the version it reports.
func TestInstallOfAGivenBinaryUsesTheVersionItReports(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	p, v, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: fakeBinary("v2.0.0-dev")})
	if err != nil || v != "v2.0.0-dev" || p != filepath.Join(dir, "v2.0.0-dev", "nxgans") {
		t.Fatalf("%s %s %v", p, v, err)
	}
}

// The same bytes found under another version's name are installed again
// under the version they report.
func TestInstallMovesABinaryFoundUnderAnotherName(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	data := fakeBinary("v3.0.0")
	if err := os.MkdirAll(filepath.Join(dir, "v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "v1.0.0", "nxgans"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	p, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: data, Version: "v3.0.0"})
	if err != nil || p != filepath.Join(dir, "v3.0.0", "nxgans") {
		t.Fatalf("%s %v", p, err)
	}
	if got := entries(t, dir); !slices.Equal(got, []string{"v3.0.0"}) {
		t.Fatalf("dir holds %v", got)
	}
}

func TestInstallRefusesABinaryThatIsNotTheExpectedVersion(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	_, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: fakeBinary("v1.0.0"), Version: "v2.0.0"})
	if err == nil || err.Error() != "the runner binary reports nxgans v1.0.0, want v2.0.0" {
		t.Fatalf("err = %v", err)
	}
	if got := entries(t, dir); len(got) != 0 {
		t.Fatalf("left behind: %v", got)
	}
}

func TestInstallRefusesABinaryThatDoesNotRunThere(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	_, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: []byte("\x7fELF not for this machine")})
	if err == nil || !strings.Contains(err.Error(), "the runner binary does not run on the host") {
		t.Fatalf("err = %v", err)
	}
	if got := entries(t, dir); len(got) != 0 {
		t.Fatalf("left behind: %v", got)
	}
}

func TestPlatformNamesArchitecturesAsGoDoes(t *testing.T) {
	for uname, want := range map[string]string{
		"Linux x86_64\n":  "linux/amd64",
		"Linux aarch64\n": "linux/arm64",
		"Linux armv7l\n":  "linux/armv7l",
	} {
		fake := porttest.NewFake().On("uname -sm", ports.Output{Stdout: uname})
		goos, goarch, err := runnerbin.Platform(ctx, fake)
		if err != nil || goos+"/"+goarch != want {
			t.Fatalf("%q: %s/%s %v", uname, goos, goarch, err)
		}
	}
}

// site is an installer site publishing version with a linux/arm64 binary.
func site(t *testing.T, version string, binary []byte, sumOf []byte) *httptest.Server {
	sum := sha256.Sum256(sumOf)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			w.Write([]byte(version + "\n"))
		case "/bin/SHA256SUMS":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  linux-arm64/nxgans\n"))
		case "/bin/linux-arm64/nxgans":
			w.Write(binary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func source(base string) runnerbin.Source {
	return runnerbin.Source{Version: "v1.5.0", LocalOS: "linux", LocalArch: "amd64", BaseURL: base,
		Own: func() (string, error) { return os.Args[0], nil }}
}

func TestPickUsesTheOperatorsOwnBinaryOnTheSamePlatform(t *testing.T) {
	b, err := runnerbin.Pick(ctx, source(""), "linux", "amd64")
	own, _ := os.ReadFile(os.Args[0])
	if err != nil || b.Version != "v1.5.0" || len(b.Data) != len(own) {
		t.Fatalf("%v %s %d", err, b.Version, len(b.Data))
	}
}

func TestPickDownloadsTheSitesBinaryOfTheSameVersion(t *testing.T) {
	bin := []byte("arm64 binary")
	srv := site(t, "v1.5.0", bin, bin)
	b, err := runnerbin.Pick(ctx, source(srv.URL), "linux", "arm64")
	if err != nil || string(b.Data) != "arm64 binary" || b.Version != "v1.5.0" {
		t.Fatalf("%v %q", err, b.Data)
	}
}

func TestPickRefusesWithoutABinaryOfTheOperatorsVersion(t *testing.T) {
	srv := site(t, "v1.6.0", []byte("x"), []byte("x"))
	for name, tc := range map[string]struct {
		base, arch string
	}{
		"the site has another version": {srv.URL, "arm64"},
		"no site":                      {"", "arm64"},
		"an architecture nxgans is not built for": {srv.URL, "armv7l"},
	} {
		_, err := runnerbin.Pick(ctx, source(tc.base), "linux", tc.arch)
		want := "no nxgans v1.5.0 binary for linux/" + tc.arch + ": pass --runner-binary"
		if !errors.Is(err, runnerbin.ErrNoBinary) || err.Error() != want {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestPickRefusesADownloadWhoseChecksumDoesNotMatch(t *testing.T) {
	srv := site(t, "v1.5.0", []byte("tampered"), []byte("original"))
	_, err := runnerbin.Pick(ctx, source(srv.URL), "linux", "arm64")
	if err == nil || !strings.Contains(err.Error(), "its checksum does not match") {
		t.Fatalf("err = %v", err)
	}
}

func TestPickPrefersTheGivenBinary(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nxgans")
	if err := os.WriteFile(p, []byte("given"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := source("")
	s.Override = p
	b, err := runnerbin.Pick(ctx, s, "linux", "amd64")
	if err != nil || string(b.Data) != "given" || b.Version != "" {
		t.Fatalf("%v %q %q", err, b.Data, b.Version)
	}
}

// The checksums come from the same site: a redirect off HTTPS is refused.
func TestPickRefusesARedirectFromHTTPSToHTTP(t *testing.T) {
	bin := []byte("BIN")
	plain := site(t, "v1.5.0", bin, bin)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(tlsSrv.Close)
	s := source(tlsSrv.URL)
	s.Client = tlsSrv.Client()
	if b, err := runnerbin.Pick(ctx, s, "linux", "arm64"); err == nil || len(b.Data) != 0 {
		t.Fatalf("got %q, %v", b.Data, err)
	}
}

// An upload an interrupted launch left behind is removed once it is old;
// a recent one may be another launch's and stays.
func TestInstallRemovesOldLeftoverUploads(t *testing.T) {
	linuxOnly(t)
	dir := filepath.Join(t.TempDir(), "bin")
	for _, name := range []string{".upload.old111", ".upload.new222"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(dir, ".upload.old111"), old, old)
	if _, _, err := runnerbin.Install(ctx, local.New(), dir, runnerbin.Binary{Data: fakeBinary("v1.0.0"), Version: "v1.0.0"}); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(dir)
	var got []string
	for _, e := range es {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, []string{".upload.new222", "v1.0.0"}) {
		t.Fatalf("dir holds %v", got)
	}
}
