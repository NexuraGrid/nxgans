package runnerbin_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh/pwshtest"
	"github.com/NexuraGrid/nxgans/internal/adapters/runnerbin"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func TestWinPlatformNamesArchitecturesAsGoDoes(t *testing.T) {
	for arch, want := range map[string]string{
		"AMD64\r\n": "windows/amd64",
		"ARM64\r\n": "windows/arm64",
		"x86\r\n":   "windows/x86",
	} {
		fake := porttest.NewFake().On("if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }", ports.Output{Stdout: arch})
		goos, goarch, err := runnerbin.WinPlatform(ctx, fake)
		if err != nil || goos+"/"+goarch != want {
			t.Fatalf("%q: %s/%s %v", arch, goos, goarch, err)
		}
	}
}

func TestPickDownloadsTheWindowsExe(t *testing.T) {
	bin := []byte("windows binary")
	sum := sha256.Sum256(bin)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			w.Write([]byte("v1.5.0\n"))
		case "/bin/SHA256SUMS":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  windows-amd64/nxgans.exe\n"))
		case "/bin/windows-amd64/nxgans.exe":
			w.Write(bin)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	b, err := runnerbin.Pick(ctx, source(srv.URL), "windows", "amd64")

	if err != nil || string(b.Data) != "windows binary" || b.Version != "v1.5.0" {
		t.Fatalf("%v %q", err, b.Data)
	}
}

// winHost answers the scripts of WinInstall by what they do.
type winHost struct {
	unsafe  bool   // the base directory is not safe
	found   string // what the lookup finds
	version string // what -V reports
}

func (h winHost) answer(cmd string) ports.Output {
	switch {
	case strings.Contains(cmd, "NxSecureDir"):
		if h.unsafe {
			return ports.Output{ExitCode: 9, Stderr: `C:\ProgramData\nxgans inherits its permissions`}
		}
	case strings.Contains(cmd, "Get-FileHash") && strings.Contains(cmd, "exit 3"):
		if h.found == "" {
			return ports.Output{ExitCode: 3}
		}
		return ports.Output{Stdout: h.found}
	case strings.Contains(cmd, "OpenStandardInput"):
		return ports.Output{Stdout: runnerbin.WinDir + `\.upload.0123abcd`}
	case strings.Contains(cmd, " -V "):
		return ports.Output{Stdout: "nxgans " + h.version + " (abc1234, 2026-11-30)\r\n"}
	}
	return ports.Output{}
}

func TestWinInstallUploadsAndKeepsOneVersion(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: winHost{version: "v1.5.0"}.answer}

	file, v, err := runnerbin.WinInstall(ctx, rec, runnerbin.WinDir, runnerbin.Binary{Data: []byte("exe"), Version: "v1.5.0"})

	if err != nil || v != "v1.5.0" || file != `C:\ProgramData\nxgans\bin\v1.5.0\nxgans.exe` {
		t.Fatalf("%q %q %v", file, v, err)
	}
	if len(rec.Scripts) != 5 || !strings.Contains(rec.Scripts[0], "NxSecureDir") || string(rec.Stdins[2]) != "exe" ||
		!strings.Contains(rec.Scripts[4], "[IO.File]::Move(") {
		t.Fatalf("scripts: %d, stdin %q", len(rec.Scripts), rec.Stdins)
	}
	for _, s := range rec.Scripts {
		pwshtest.Parse(t, s)
	}
}

func TestWinInstallReusesAMatchingBinary(t *testing.T) {
	found := `C:\ProgramData\nxgans\bin\v1.5.0\nxgans.exe`
	rec := &pwshtest.Recorder{Answer: winHost{found: found, version: "v1.5.0"}.answer}

	file, _, err := runnerbin.WinInstall(ctx, rec, runnerbin.WinDir, runnerbin.Binary{Data: []byte("exe"), Version: "v1.5.0"})

	if err != nil || file != found {
		t.Fatalf("%q %v", file, err)
	}
	for _, in := range rec.Stdins {
		if in != nil {
			t.Fatal("a matching binary was sent again")
		}
	}
}

func TestWinInstallRefusesAnUnsafeBaseBeforeSendingAnything(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: winHost{unsafe: true}.answer}

	_, _, err := runnerbin.WinInstall(ctx, rec, runnerbin.WinDir, runnerbin.Binary{Data: []byte("exe")})

	if !errors.Is(err, jobdir.ErrUnsafe) || len(rec.Scripts) != 1 {
		t.Fatalf("err = %v after %d scripts", err, len(rec.Scripts))
	}
}

func TestWinInstallDiscardsABinaryOfAnotherVersion(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: winHost{version: "v1.4.0"}.answer}

	_, _, err := runnerbin.WinInstall(ctx, rec, runnerbin.WinDir, runnerbin.Binary{Data: []byte("exe"), Version: "v1.5.0"})

	if err == nil || err.Error() != "the runner binary reports nxgans v1.4.0, want v1.5.0" {
		t.Fatalf("err = %v", err)
	}
	last := rec.Scripts[len(rec.Scripts)-1]
	if !strings.Contains(last, "Remove-Item") || strings.Contains(last, "[IO.File]::Move(") {
		t.Fatalf("the upload was not discarded:\n%s", last)
	}
}

// The lookup and the cleanup run here with a local pwsh: plain file logic.
func TestWinLookupAndKeepOnlyOnFiles(t *testing.T) {
	p := pwshtest.New(t)
	dir := t.TempDir()
	write := func(rel, content string) {
		f := filepath.Join(dir, rel)
		must(t, os.MkdirAll(filepath.Dir(f), 0o700))
		must(t, os.WriteFile(f, []byte(content), 0o600))
	}
	write("v1.4.0/nxgans.exe", "old")
	write("v1.5.0/nxgans.exe", "new")
	write(".upload.recent/nxgans.exe", "another launch's")
	sum := sha256.Sum256([]byte("new"))

	found, err := runnerbin.WinLookup(ctx, p, dir, hex.EncodeToString(sum[:]))
	if err != nil || found != filepath.Join(dir, "v1.5.0", "nxgans.exe") {
		t.Fatalf("found %q %v", found, err)
	}
	none, err := runnerbin.WinLookup(ctx, p, dir, strings.Repeat("0", 64))
	if err != nil || none != "" {
		t.Fatalf("found %q %v", none, err)
	}
	must(t, runnerbin.WinKeepOnly(ctx, p, dir, "v1.5.0", ""))
	var left []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != ".upload.recent v1.5.0" {
		t.Fatalf("left %v", left)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Windows PowerShell 5.1 behind OpenSSH hangs when a script drains more than
// 4 KiB of stdin with CopyTo, so the binary is read in paused chunks.
func TestWinInstallReadsStdinInPausedChunks(t *testing.T) {
	rec := &pwshtest.Recorder{Answer: winHost{version: "v1.5.0"}.answer}
	if _, _, err := runnerbin.WinInstall(ctx, rec, runnerbin.WinDir, runnerbin.Binary{Data: []byte("exe"), Version: "v1.5.0"}); err != nil {
		t.Fatal(err)
	}
	scripts := rec.StdinScripts()
	if len(scripts) != 1 || strings.Contains(scripts[0], ".CopyTo(") || !strings.Contains(scripts[0], "Start-Sleep -Milliseconds 1") {
		t.Fatalf("the upload does not read stdin with modules.PSCopyStdin: %q", scripts)
	}
}
