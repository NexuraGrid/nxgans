package ssh_test

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
)

// decodePS returns the script of a "powershell ... -EncodedCommand <b64>" line.
func decodePS(t *testing.T, line string) string {
	t.Helper()
	const prefix = "powershell -NoProfile -NonInteractive -EncodedCommand "
	if !strings.HasPrefix(line, prefix) {
		t.Fatalf("not a PowerShell command line: %q", line)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, prefix))
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("bad base64 UTF-16LE: %v", err)
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

func lastReceived() string {
	received.Lock()
	defer received.Unlock()
	return received.cmds[len(received.cmds)-1]
}

func TestWindowsHostRunsEncodedPowerShell(t *testing.T) {
	cfg := setup(t, true)
	cfg.OS = "windows"
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	tr.Run(context.Background(), "Write-Output 'héllo'; exit 3")

	script := decodePS(t, lastReceived())
	if !strings.HasSuffix(script, "Write-Output 'héllo'; exit 3") || !strings.Contains(script, "$ProgressPreference = 'SilentlyContinue'") {
		t.Fatalf("script:\n%s", script)
	}
	if strings.ContainsAny(lastReceived(), `'"$;&|`) {
		t.Fatalf("the command line must hold no characters cmd or PowerShell would interpret: %q", lastReceived())
	}
}

// TestWindowsHostRoundTripWithPwsh runs the encoded command through a real
// PowerShell (pwsh behind a "powershell" shim): exit code, output and stdin.
func TestWindowsHostRoundTripWithPwsh(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "powershell"), []byte("#!/bin/sh\nexec "+pwsh+" \"$@\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg := setup(t, true)
	cfg.OS = "windows"
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	out, err := tr.Run(context.Background(), "Write-Output 'héllo'; [Console]::Error.WriteLine('oops'); exit 3")
	if err != nil || out.ExitCode != 3 || out.Stdout != "héllo\n" || out.Stderr != "oops\n" {
		t.Fatalf("got %+v err=%v", out, err)
	}

	out, err = tr.RunInput(context.Background(), "$s = [Console]::In.ReadToEnd(); Write-Output $s.Length", []byte("secret\nvalue"))
	if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) != "12" {
		t.Fatalf("stdin: got %+v err=%v", out, err)
	}
}

func TestLinuxHostStillRunsPOSIXShell(t *testing.T) {
	cfg := setup(t, true)
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	out, err := tr.Run(context.Background(), "echo ok")

	if err != nil || out.Stdout != "ok\n" || !strings.HasPrefix(lastReceived(), "sh -c ") {
		t.Fatalf("got %+v err=%v cmd=%q", out, err, lastReceived())
	}
}

func TestWindowsHostRefusesAScriptTooLongForCmd(t *testing.T) {
	cfg := setup(t, true)
	cfg.OS = "windows"
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()

	_, err = tr.Run(context.Background(), "Write-Output '"+strings.Repeat("x", 4000)+"'")

	if err == nil || !strings.Contains(err.Error(), "the PowerShell script is too long for cmd.exe") {
		t.Fatalf("err=%v", err)
	}
}
