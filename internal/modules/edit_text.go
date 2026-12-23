package modules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var (
	dotenvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	// A value made only of these is written as is; anything else is single-quoted.
	envPlain = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)
)

// setEnv sets the keys of set in the content of a dotenv file and keeps every
// other line (comments, blank lines, order, other keys) exactly as it is. A
// key that is missing is appended; a key whose current value already equals
// the wanted one is left as written. An updated line keeps its line ending and
// a new one gets that of the file (see fileEnding). changed lists "add K" and "update K",
// sorted, never the values.
func setEnv(content string, set map[string]string) (string, []string, error) {
	keys := make([]string, 0, len(set))
	for k, v := range set {
		if !dotenvKey.MatchString(k) {
			return "", nil, fmt.Errorf("invalid variable name %q", k)
		}
		if strings.ContainsAny(v, "'\n\r\x00") {
			return "", nil, fmt.Errorf("value of %s cannot contain ' or a line break", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	lines := fileLines(content)
	eol := fileEnding(lines)
	where := map[string][]int{}
	for i, line := range lines {
		if k, _, _, ok := parseEnvLine(line); ok && hasKey(set, k) {
			where[k] = append(where[k], i)
		}
	}
	var added, updated []string
	for _, k := range keys {
		switch n := len(where[k]); {
		case n > 1:
			return "", nil, fmt.Errorf("%s appears %d times; leave one by hand first", k, n)
		case n == 0:
			lines = append(lines, k+"="+envValue(set[k])+eol)
			added = append(added, "add "+k)
		default:
			i := where[k][0]
			_, current, prefix, _ := parseEnvLine(lines[i])
			if current != set[k] {
				old := lines[i]
				lines[i] = prefix + k + "=" + envValue(set[k])
				if strings.HasSuffix(old, "\r") {
					lines[i] += "\r"
				}
				updated = append(updated, "update "+k)
			}
		}
	}
	if len(added)+len(updated) == 0 {
		return content, nil, nil // untouched, even without a final newline
	}
	return joinLines(lines), append(added, updated...), nil
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// parseEnvLine reads "KEY=value", "export KEY=value" and indented forms. The
// value is unquoted: '...' is literal, "..." honours \" and \\, and a bare
// value ends at " #". prefix is what precedes the key, kept on update.
func parseEnvLine(line string) (key, value, prefix string, ok bool) {
	rest := strings.TrimLeft(line, " \t")
	indent := line[:len(line)-len(rest)]
	if after, found := strings.CutPrefix(rest, "export "); found {
		indent += "export "
		rest = strings.TrimLeft(after, " \t")
	}
	k, v, found := strings.Cut(rest, "=")
	k = strings.TrimSpace(k)
	if !found || !dotenvKey.MatchString(k) {
		return "", "", "", false
	}
	v = strings.TrimSpace(v)
	switch {
	case len(v) >= 2 && v[0] == '\'' && strings.LastIndexByte(v, '\'') > 0:
		v = v[1:strings.LastIndexByte(v, '\'')]
	case len(v) >= 2 && v[0] == '"' && strings.LastIndexByte(v, '"') > 0:
		v = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(v[1:strings.LastIndexByte(v, '"')])
	default:
		if i := strings.Index(v, " #"); i >= 0 {
			v = strings.TrimSpace(v[:i])
		}
	}
	return k, v, indent, true
}

func envValue(v string) string {
	if envPlain.MatchString(v) {
		return v
	}
	return "'" + v + "'"
}

// setBlock puts body between "<comment> BEGIN nxgans <name>" and
// "<comment> END nxgans <name>" lines, replacing what was there, or adds the
// block at the top or the bottom. Everything outside the block is kept, and
// the block gets the line ending of the lines around it (see fileEnding).
func setBlock(content, name, comment, body string, top bool) (string, error) {
	begin, end := comment+" BEGIN nxgans "+name, comment+" END nxgans "+name
	inner := splitLines(body)
	for _, l := range inner {
		if l == begin || l == end {
			return "", fmt.Errorf("content cannot contain the marker line %q", l)
		}
	}
	lines := fileLines(content)
	b, e := -1, -1
	for i, l := range lines {
		switch strings.TrimRight(l, " \t\r") {
		case begin:
			if b >= 0 {
				return "", fmt.Errorf("the markers of block %s appear more than once; fix them by hand", name)
			}
			b = i
		case end:
			if e >= 0 || b < 0 {
				return "", fmt.Errorf("the markers of block %s are out of order or repeated; fix them by hand", name)
			}
			e = i
		}
	}
	around := lines
	if b >= 0 && e >= 0 {
		around = without(lines, b, e+1)
	}
	block := withEnding(append(append([]string{begin}, inner...), end), fileEnding(around))
	switch {
	case b >= 0 && e < 0:
		return "", fmt.Errorf("the markers of block %s are incomplete (%q without %q); fix them by hand", name, begin, end)
	case b >= 0 && (slices.Equal(lines[b+1:e], inner) || slices.Equal(lines[b+1:e], block[1:len(block)-1])):
		return content, nil // untouched, even without a final newline
	case b >= 0:
		lines = append(append(append([]string{}, lines[:b]...), block...), lines[e+1:]...)
	case top:
		lines = append(block, lines...)
	default:
		lines = append(lines, block...)
	}
	return joinLines(lines), nil
}

// wrapBlock puts the markers of block name around the lines of body when the
// markers are not in content and those lines are there exactly once, in a
// row, outside every nxgans block (each line compared without trailing
// spaces and "\r"; the block is written with the lines of body). It returns
// how many lines it wrapped, or 0 and content unchanged: then the block is
// added as any other (see setBlock).
func wrapBlock(content, name, comment, body string) (string, int, error) {
	begin, end := comment+" BEGIN nxgans "+name, comment+" END nxgans "+name
	inner := splitLines(body)
	lines := fileLines(content)
	if len(inner) == 0 {
		return content, 0, nil
	}
	for _, l := range append(append([]string{}, inner...), lines...) {
		if t := strings.TrimRight(l, " \t\r"); t == begin || t == end {
			return content, 0, nil // setBlock updates or refuses
		}
	}
	trim := func(l string) string { return strings.TrimRight(l, " \t\r") }
	outside := outsideBlocks(lines)
	at, found := -1, 0
	for i := 0; i+len(inner) <= len(lines); i++ {
		match := true
		for j, l := range inner {
			if trim(lines[i+j]) != trim(l) {
				match = false
				break
			}
		}
		if match {
			at, found = i, found+1
		}
	}
	if found != 1 {
		return content, 0, nil
	}
	for i := at; i < at+len(inner); i++ {
		if !outside[i] {
			return content, 0, nil
		}
	}
	block := withEnding(append(append([]string{begin}, inner...), end), fileEnding(without(lines, at, at+len(inner))))
	lines = append(append(append([]string{}, lines[:at]...), block...), lines[at+len(inner):]...)
	return joinLines(lines), len(inner), nil
}

// outsideBlocks reports, for each line, whether it is outside every
// "<marker> BEGIN nxgans <name>" ... "<marker> END nxgans <name>" pair, with
// any marker (a block of the same file may use another comment), so in-place
// never wraps lines another block holds. Marker lines are inside.
func outsideBlocks(lines []string) []bool {
	out := make([]bool, len(lines))
	end := ""
	for i, line := range lines {
		l := strings.TrimSpace(line)
		switch {
		case end != "":
			if l == end {
				end = ""
			}
		default:
			marker, name, ok := beginMarker(l)
			if ok {
				end = marker + " END nxgans " + name
				continue
			}
			out[i] = true
		}
	}
	return out
}

// beginMarker reads "<marker> BEGIN nxgans <name>", the marker being one word.
func beginMarker(l string) (marker, name string, ok bool) {
	marker, rest, found := strings.Cut(l, " BEGIN nxgans ")
	if !found || marker == "" || strings.ContainsAny(marker, " \t") || rest == "" || strings.ContainsAny(rest, " \t") {
		return "", "", false
	}
	return marker, rest, true
}

// splitLines splits on "\n" without a trailing empty element.
func splitLines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// fileLines is splitLines for a file that is going to be written with
// joinLines: a last line without a newline gets the line ending of the file.
// The "\r" of CRLF stays at the end of each line.
func fileLines(content string) []string {
	lines := splitLines(content)
	if n := len(lines); n > 0 && !strings.HasSuffix(content, "\n") && !strings.HasSuffix(lines[n-1], "\r") {
		lines[n-1] += fileEnding(lines)
	}
	return lines
}

// fileEnding is what new lines need before "\n" to match lines: "\r" when most
// of them, or as many as not, end with CRLF (the same rule as on Windows).
func fileEnding(lines []string) string {
	crlf := 0
	for _, l := range lines {
		if strings.HasSuffix(l, "\r") {
			crlf++
		}
	}
	if crlf > 0 && 2*crlf >= len(lines) {
		return "\r"
	}
	return ""
}

// withEnding returns lines ending with eol (see fileEnding).
func withEnding(lines []string, eol string) []string {
	if eol == "" {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimSuffix(l, eol) + eol
	}
	return out
}

// without returns lines except those in [from, to), or all of them when no
// other is left.
func without(lines []string, from, to int) []string {
	if to-from == len(lines) {
		return lines
	}
	return slices.Concat(lines[:from], lines[to:])
}

// hasBlock reports whether content has the BEGIN marker of block name.
func hasBlock(content, name, comment string) bool {
	return slices.ContainsFunc(splitLines(content), func(l string) bool {
		return strings.TrimRight(l, " \t\r") == comment+" BEGIN nxgans "+name
	})
}

// joinLines ends the content with a newline.
func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// EnvVar is a variable of a dotenv file that the state neither sets nor
// ignores (see UnmanagedVars).
type EnvVar struct {
	Key   string
	Value string // unquoted, as parseEnvLine reads it
	Line  int    // 1-based line of the first time the key is written
	// Count is how many times the key is written. Value and Line are those of
	// the first one; a caller should refuse to adopt a key written more than
	// once (setEnv refuses to set it too).
	Count int
}

// UnmanagedVars returns the variables of a dotenv file that are neither in
// set nor in ignore, sorted by key, or nil. Comments are never listed.
func UnmanagedVars(content string, set map[string]string, ignore []string) []EnvVar {
	at := map[string]int{}
	var vars []EnvVar
	for i, line := range splitLines(content) {
		k, v, _, ok := parseEnvLine(line)
		if !ok || hasKey(set, k) || slices.Contains(ignore, k) || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if j, seen := at[k]; seen {
			vars[j].Count++
			continue
		}
		at[k] = len(vars)
		vars = append(vars, EnvVar{Key: k, Value: v, Line: i + 1, Count: 1})
	}
	sort.Slice(vars, func(i, j int) bool { return vars[i].Key < vars[j].Key })
	return vars
}

// unmanagedEnvNote names the variables of a dotenv file that are neither set
// nor ignored, or returns nil.
func unmanagedEnvNote(content string, set map[string]string, ignore []string) []string {
	vars := UnmanagedVars(content, set, ignore)
	if len(vars) == 0 {
		return nil
	}
	keys := make([]string, len(vars))
	for i, v := range vars {
		keys[i] = v.Key
	}
	names := strings.Join(keys, ", ")
	if len(keys) > 5 {
		names = strings.Join(keys[:5], ", ") + fmt.Sprintf(" and %d more", len(keys)-5)
	}
	if len(keys) == 1 {
		return []string{"1 variable is not managed: " + names + " (run nxgans adopt)"}
	}
	return []string{fmt.Sprintf("%d variables are not managed: %s (run nxgans adopt)", len(keys), names)}
}

// unmanagedLinesNote counts the lines outside every nxgans block that are not
// blank, not comments and not ignored, or returns nil. It never shows them.
func unmanagedLinesNote(content, comment string, ignore []string) []string {
	switch n := len(UnmanagedLines(content, comment, ignore)); n {
	case 0:
		return nil
	case 1:
		return []string{"1 line is not managed (run nxgans adopt)"}
	default:
		return []string{fmt.Sprintf("%d lines are not managed (run nxgans adopt)", n)}
	}
}

// Line is a line of a file managed with blocks that is outside every nxgans
// block (see UnmanagedLines).
type Line struct {
	Number int    // 1-based
	Text   string // as in the file, without a trailing "\r"
	// SetEnv is set when the line is "SetEnv NAME value"; a "SetEnv NAME"
	// line without a value is a plain directive and leaves it nil.
	SetEnv *SetEnv
}

// SetEnv is the name and value of a "SetEnv NAME value" line.
type SetEnv struct {
	Name string
	// Value is unquoted when it is one word or one quoted string ("a b" or
	// 'a b', without that quote inside); otherwise it is the rest of the line
	// as written, and Writable is false.
	Value string
	// Writable reports whether a block can write the line back with Value as
	// a secret: the directive is written "SetEnv", the value is well formed
	// and SetEnvValue accepts it (no \, no control character, no " in a value
	// that needs quotes).
	Writable bool
}

// UnmanagedLines returns, in file order, the lines outside every
// "<comment> BEGIN nxgans <name>" ... "<comment> END nxgans <name>" pair
// (of any name), without blank lines, comments and ignored lines. A line is
// ignored when, trimmed, it is an item of ignore, or when it is a SetEnv line
// whose name is ignored by an item "SetEnv NAME" (see ignoredSetEnv).
func UnmanagedLines(content, comment string, ignore []string) []Line {
	var out []Line
	inside := ""
	for i, line := range splitLines(content) {
		l := strings.TrimSpace(line)
		switch {
		case inside == "" && strings.HasPrefix(l, comment+" BEGIN nxgans "):
			inside = strings.TrimPrefix(l, comment+" BEGIN nxgans ")
		case inside != "":
			if l == comment+" END nxgans "+inside {
				inside = ""
			}
		case l == "" || strings.HasPrefix(l, comment):
		case slices.Contains(ignore, l) || ignoredSetEnv(l, ignore):
		default:
			out = append(out, Line{Number: i + 1, Text: strings.TrimSuffix(line, "\r"), SetEnv: parseSetEnv(l)})
		}
	}
	return out
}

// parseSetEnv reads a trimmed "SetEnv NAME value" line (the directive name in
// any case, as Apache reads it), or returns nil.
func parseSetEnv(l string) *SetEnv {
	f := strings.Fields(l)
	if len(f) < 3 || !strings.EqualFold(f[0], "SetEnv") {
		return nil
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(l, f[0])), f[1]))
	value, ok := rest, false
	switch q := rest[0]; {
	case q == '"' || q == '\'':
		if inner := rest[1:]; len(inner) > 0 && inner[len(inner)-1] == q && !strings.ContainsRune(inner[:len(inner)-1], rune(q)) {
			value, ok = inner[:len(inner)-1], true
		}
	case len(f) == 3:
		value, ok = f[2], true
	}
	if ok && f[0] == "SetEnv" {
		_, err := SetEnvValue(f[1], value)
		ok = err == nil
	} else {
		ok = false
	}
	return &SetEnv{Name: f[1], Value: value, Writable: ok}
}

// SetEnvValue writes v, the value of secret key, as one SetEnv argument: as
// it is when it has no space and does not start with a quote, else in double
// quotes. Apache has no escape that works for every value: a \ is refused
// (at the end of a line it joins the next line to the directive), and so is
// " in a value that needs quotes, like a line break or a control character.
func SetEnvValue(key, v string) (string, error) {
	for _, c := range v {
		if c < 0x20 || c == 0x7f {
			return "", fmt.Errorf("the value of secret %s has a line break or a control character; SetEnv takes one line", key)
		}
	}
	if strings.Contains(v, `\`) {
		return "", errors.New(`the value of secret ` + key + ` has \, which Apache reads as an escape or as a line continuation; SetEnv cannot hold it`)
	}
	if v != "" && !strings.Contains(v, " ") && v[0] != '"' && v[0] != '\'' {
		return v, nil
	}
	if strings.Contains(v, `"`) {
		return "", errors.New(`the value of secret ` + key + ` needs quotes (it has a space or starts with a quote) and has "; SetEnv cannot hold it`)
	}
	return `"` + v + `"`, nil
}

// ignoredSetEnv reports whether line is a SetEnv line whose name is ignored
// by an item "SetEnv NAME" (two fields), whatever its value: nxgans adopt
// ignores a SetEnv line by name, so its value is never written to the state.
func ignoredSetEnv(line string, ignore []string) bool {
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "SetEnv" {
		return false
	}
	for _, item := range ignore {
		if i := strings.Fields(item); len(i) == 2 && i[0] == "SetEnv" && i[1] == f[1] {
			return true
		}
	}
	return false
}
