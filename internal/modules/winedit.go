package modules

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// winEdit changes part of an existing file on a Windows host (env_files and
// blocks). The path and its parents must not be symbolic links or junctions.
// UTF-8 is edited with or without a BOM (kept); CRLF files keep CRLF, and mixed
// line endings are made the same as most lines when the file is written, and
// lines appended at the end as UTF-16 (PowerShell 5.1 ">>") are repaired. The write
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
	if content == text && enc.repaired == 0 {
		return nil, nil // a repair is written even alone: the file is broken for the app
	}
	summary = enc.describe(summary)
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
// are written with this one; repaired the lines that were UTF-16.
type winText struct {
	bom, crlf     bool
	odd, repaired int
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// decodeWinText returns the content of raw with LF line endings and without a
// BOM, and how to write it back. UTF-16 is refused. NUL bytes are UTF-16
// appended to a UTF-8 file, which has no BOM to tell it apart: the tail is
// repaired when it can be (see repairUTF16Tail), else the file is refused. Mixed line endings (a line
// appended with echo >> on the host, for example) are written back as most of
// the lines are, CRLF when there are as many of each; plan says so.
func decodeWinText(raw []byte) (string, winText, error) {
	var enc winText
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		return "", enc, errors.New("is UTF-16; only UTF-8 files can be edited (save it as UTF-8 first)")
	}
	if bytes.HasPrefix(raw, utf8BOM) {
		enc.bom, raw = true, raw[len(utf8BOM):]
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		fixed, lines, ok := repairUTF16Tail(raw)
		if !ok {
			return "", enc, errors.New(`has NUL bytes that nxgans cannot repair (it repairs only lines added at the end in UTF-16, as PowerShell 5.1 ">>" writes them); fix the file by hand`)
		}
		raw, enc.repaired = fixed, lines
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

// repairUTF16Tail decodes the UTF-16LE tail that PowerShell 5.1 ">>" appends
// to a UTF-8 file, with or without a BOM before it, and returns the file as
// UTF-8 and how many lines the tail had. It refuses (ok false) anything less
// certain: NUL bytes before the tail, a head that is not UTF-8, or a tail with
// a character beyond U+00FF, since then where the tail starts is a guess.
func repairUTF16Tail(raw []byte) (fixed []byte, lines int, ok bool) {
	start := bytes.IndexByte(raw, 0) - 1
	if start < 0 {
		return nil, 0, false
	}
	head, tail := raw[:start], raw[start:]
	if bytes.HasSuffix(head, []byte{0xFF, 0xFE}) {
		head = head[:len(head)-2]
	}
	if !utf8.Valid(head) || len(tail)%2 != 0 {
		return nil, 0, false
	}
	var b strings.Builder
	for i := 0; i < len(tail); i += 2 {
		if tail[i] == 0 || tail[i+1] != 0 {
			return nil, 0, false
		}
		b.WriteRune(rune(tail[i])) // below U+0100 the code unit is the code point
	}
	text := b.String()
	lines = strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		lines++
	}
	return append(append([]byte{}, head...), text...), lines, true
}

// describe adds to summary what the write changes besides it: repaired UTF-16
// lines and normalized line endings.
func (e winText) describe(summary string) string {
	var notes []string
	if summary != "" {
		notes = append(notes, summary)
	}
	if e.repaired > 0 {
		notes = append(notes, fmt.Sprintf("repair lines written as UTF-16 (%d %s)", e.repaired, plural(e.repaired, "line")))
	}
	if e.odd > 0 {
		to, from := "LF", "CRLF"
		if e.crlf {
			to, from = "CRLF", "LF"
		}
		notes = append(notes, fmt.Sprintf("normalize line endings to %s (%d %s %s)", to, e.odd, from, plural(e.odd, "line")))
	}
	return strings.Join(notes, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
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
