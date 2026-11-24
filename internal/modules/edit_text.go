package modules

import (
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
// the wanted one is left as written. changed lists "add K" and "update K",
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

	lines := splitLines(content)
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
			lines = append(lines, k+"="+envValue(set[k]))
			added = append(added, "add "+k)
		default:
			i := where[k][0]
			_, current, prefix, _ := parseEnvLine(lines[i])
			if current != set[k] {
				lines[i] = prefix + k + "=" + envValue(set[k])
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
// block at the top or the bottom. Everything outside the block is kept.
func setBlock(content, name, comment, body string, top bool) (string, error) {
	begin, end := comment+" BEGIN nxgans "+name, comment+" END nxgans "+name
	inner := splitLines(body)
	for _, l := range inner {
		if l == begin || l == end {
			return "", fmt.Errorf("content cannot contain the marker line %q", l)
		}
	}
	lines := splitLines(content)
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
	block := append(append([]string{begin}, inner...), end)
	switch {
	case b >= 0 && e < 0:
		return "", fmt.Errorf("the markers of block %s are incomplete (%q without %q); fix them by hand", name, begin, end)
	case b >= 0 && slices.Equal(lines[b+1:e], inner):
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
	lines := splitLines(content)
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
	block := append(append([]string{begin}, inner...), end)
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

// joinLines ends the content with a newline.
func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// unmanagedEnvNote names the variables of a dotenv file that are neither set
// nor ignored, or returns nil.
func unmanagedEnvNote(content string, set map[string]string, ignore []string) []string {
	seen := map[string]bool{}
	var keys []string
	for _, line := range splitLines(content) {
		k, _, _, ok := parseEnvLine(line)
		if !ok || seen[k] || hasKey(set, k) || slices.Contains(ignore, k) || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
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
	n := 0
	for _, line := range unmanagedLines(content, comment) {
		if !slices.Contains(ignore, line) && !ignoredSetEnv(line, ignore) {
			n++
		}
	}
	switch n {
	case 0:
		return nil
	case 1:
		return []string{"1 line is not managed (run nxgans adopt)"}
	}
	return []string{fmt.Sprintf("%d lines are not managed (run nxgans adopt)", n)}
}

// unmanagedLines returns the lines, trimmed, outside every
// "<comment> BEGIN nxgans <name>" ... "<comment> END nxgans <name>" pair,
// without blank lines and comments.
func unmanagedLines(content, comment string) []string {
	var out []string
	inside := ""
	for _, line := range splitLines(content) {
		l := strings.TrimSpace(line)
		switch {
		case inside == "" && strings.HasPrefix(l, comment+" BEGIN nxgans "):
			inside = strings.TrimPrefix(l, comment+" BEGIN nxgans ")
		case inside != "":
			if l == comment+" END nxgans "+inside {
				inside = ""
			}
		case l == "" || strings.HasPrefix(l, comment):
		default:
			out = append(out, l)
		}
	}
	return out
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
