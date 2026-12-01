package modules_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/NexuraGrid/nxgans/internal/modules"
)

// Windows PowerShell 5.1 behind Win32-OpenSSH hangs forever when a script
// drains more than 4 KiB of stdin in a tight loop (CopyTo included); reading
// in chunks with a short pause between them gets everything. A hang needs a
// real host, so this pins the shape of the reader and runs it with a local
// pwsh to prove it still reads every byte.
func TestWinUploadScriptsReadStdinInPausedChunks(t *testing.T) {
	tp := tmpl("hello\n")
	changes, err := tp.Plan(context.Background(), inspected("missing|||"+userSID+"||yes"))
	if err != nil || len(changes) != 1 {
		t.Fatalf("template: %+v err=%v", changes, err)
	}
	ef := onlyChange(t, modules.EnvFile{Path: winEnv, Windows: true, Set: map[string]string{"A": "1"}}, winFileWith("B=2\r\n")).Uploads[0].Command
	scripts := map[string]string{"template": changes[0].Uploads[0].Command, "env_file": ef}
	for name, s := range scripts {
		if !strings.Contains(s, modules.PsReadStdin) {
			t.Errorf("%s writer does not read stdin with psReadStdin:\n%s", name, s)
		}
		if strings.Contains(s, ".CopyTo(") {
			t.Errorf("%s writer drains stdin with CopyTo, which hangs past 4 KiB on Windows PowerShell 5.1:\n%s", name, s)
		}
	}
	if !strings.Contains(modules.PsReadStdin, "Start-Sleep -Milliseconds 1") {
		t.Fatalf("modules.PsReadStdin must pause between chunks:\n%s", modules.PsReadStdin)
	}
}

func TestPsReadStdinReadsEveryByte(t *testing.T) {
	bin, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	in := bytes.Repeat([]byte("0123456789abcdef\x00\xff\r\n"), 10000) // 200 KB, binary
	script := modules.PsReadStdin + "\n[Console]::Out.Write([Convert]::ToBase64String($ms.ToArray()))"
	cmd := exec.Command(bin, "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePS(script))
	cmd.Stdin = bytes.NewReader(in)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("pwsh: %v", err)
	}
	got, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || !bytes.Equal(got, in) {
		t.Fatalf("read %d bytes (err=%v), want the %d sent", len(got), err, len(in))
	}
}

func encodePS(s string) string {
	units := utf16.Encode([]rune(s))
	raw := make([]byte, 2*len(units))
	for i, u := range units {
		raw[2*i], raw[2*i+1] = byte(u), byte(u>>8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}
