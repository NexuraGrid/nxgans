package modules

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// winEdit changes part of an existing file on a Windows host (env_files and
// blocks). The path and its parents must not be symbolic links or junctions.
// UTF-8 is edited with or without a BOM (kept); CRLF files keep CRLF, and mixed
// line endings are made the same as most lines when the file is written. The write
// goes over stdin to a temporary file that replaces the original (keeping its
// ACL), the owner it had is set back, and it fails when the file changed after
// plan read it.
type winEdit struct {
	id, path string // path is canonical (see WindowsPath)
	kind     string // section name, for messages
}

func (f winEdit) plan(ctx context.Context, t ports.Transport, edit func(string) (string, string, error)) ([]domain.Change, error) {
	cur, err := winInspect(ctx, t, f.id, f.path, "", true)
	if err != nil {
		return nil, err
	}
	switch cur.kind {
	case "missing":
		return nil, fmt.Errorf("%s: does not exist (%s only edits an existing file; create it with templates)", f.id, f.kind)
	case "directory":
		return nil, fmt.Errorf("%s: is not a regular file; refusing to edit it", f.id)
	}
	read := `$ErrorActionPreference = 'Stop'
try { [Convert]::ToBase64String([IO.File]::ReadAllBytes(` + psv(f.path) + `)) } catch { [Console]::Error.WriteLine($_.Exception.Message); exit 1 }`
	out, err := t.Run(ctx, read)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the file: %w", f.id, err)
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("%s: cannot read the file: exited %d: %s", f.id, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(out.Stdout))
	if err != nil {
		return nil, fmt.Errorf("%s: cannot read the file: unexpected output", f.id)
	}
	if hashHex(raw) != cur.hash {
		return nil, fmt.Errorf("%s: changed while plan read it; run plan again", f.id)
	}
	text, enc, err := decodeWinText(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.id, err)
	}
	content, summary, err := edit(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.id, err)
	}
	if content == text {
		return nil, nil
	}
	if note := enc.normalized(); note != "" {
		summary += ", " + note
	}
	write := `$ErrorActionPreference = 'Stop'
$p = ` + psv(f.path) + `
$tmp = $p + '.nxgans-tmp'
try {
if ((Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() -ne ` + psv(cur.hash) + `) { [Console]::Error.WriteLine($p + ' changed after plan read it; run apply again'); exit 1 }
$in = [Console]::OpenStandardInput(); $ms = New-Object IO.MemoryStream; $in.CopyTo($ms)
[IO.File]::WriteAllBytes($tmp, $ms.ToArray())
[IO.File]::Replace($tmp, $p, [NullString]::Value)
} catch { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue; [Console]::Error.WriteLine($_.Exception.Message); exit 1 }`
	ch := domain.Change{
		Resource: f.id,
		Summary:  summary,
		Uploads:  []domain.Upload{{Path: f.path, Content: enc.encode(content), Command: write}},
	}
	if cur.ownerSID != "" {
		// Replace keeps the ACL but not the owner.
		ch.Commands = []string{setOwner(f.path, cur.ownerSID)}
	}
	return []domain.Change{ch}, nil
}

// winText is how a Windows text file was written: with a UTF-8 BOM, and with
// CRLF line endings. odd counts the lines that had the other line ending and
// are written with this one.
type winText struct {
	bom, crlf bool
	odd       int
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// decodeWinText returns the content of raw with LF line endings and without a
// BOM, and how to write it back. UTF-16 is refused, and so is a NUL byte:
// UTF-16 appended to a UTF-8 file has no BOM to tell it apart. Mixed line endings (a line
// appended with echo >> on the host, for example) are written back as most of
// the lines are, CRLF when there are as many of each; plan says so.
func decodeWinText(raw []byte) (string, winText, error) {
	var enc winText
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		return "", enc, errors.New("is UTF-16; only UTF-8 files can be edited (save it as UTF-8 first)")
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return "", enc, errors.New(`has NUL bytes: part of it was written as UTF-16 (PowerShell 5.1 ">>" does this); rewrite those lines as UTF-8`)
	}
	if bytes.HasPrefix(raw, utf8BOM) {
		enc.bom, raw = true, raw[len(utf8BOM):]
	}
	s := string(raw)
	crlf := strings.Count(s, "\r\n")
	lf := strings.Count(s, "\n") - crlf
	if crlf > 0 {
		enc.crlf, s = crlf >= lf, strings.ReplaceAll(s, "\r\n", "\n")
		enc.odd = min(crlf, lf)
	}
	return s, enc, nil
}

// normalized describes the line endings the write changes, "" when none.
func (e winText) normalized() string {
	if e.odd == 0 {
		return ""
	}
	to, from := "LF", "CRLF"
	if e.crlf {
		to, from = "CRLF", "LF"
	}
	lines := "line"
	if e.odd > 1 {
		lines = "lines"
	}
	return fmt.Sprintf("normalize line endings to %s (%d %s %s)", to, e.odd, from, lines)
}

func (e winText) encode(s string) []byte {
	if e.crlf {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	if e.bom {
		return append(append([]byte{}, utf8BOM...), s...)
	}
	return []byte(s)
}
