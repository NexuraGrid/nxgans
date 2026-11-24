package yaml

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
)

// StateFile is one state file opened for editing (by nxgans adopt). Edits
// insert lines into the text as written, so comments, spacing and blank lines
// stay byte for byte; a map or list written on one line ({A: 1}, [x]) has
// only that line rewritten. After each edit the text is parsed again and
// compared with the expected result: an edit that would change anything else
// is refused, and nothing is written until Save.
type StateFile struct {
	path    string
	text    []byte
	mode    os.FileMode
	changed bool
}

// OpenStateFile reads the state file at path.
func OpenStateFile(path string) (*StateFile, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(text, []byte("\r\n")) {
		return nil, fmt.Errorf("%s: has CRLF line endings; nxgans adopt edits LF files only", path)
	}
	return &StateFile{path: path, text: text, mode: info.Mode().Perm()}, nil
}

// SetEnv sets key to value in the set of the env_files entry with path (as
// written in the file), creating set when it is missing. It reports whether
// the file changed: false when key already has value; another value is an
// error.
func (f *StateFile) SetEnv(path, key, value string) (bool, error) {
	changed, err := f.setEnv(path, key, value)
	return changed, f.wrap(err)
}

func (f *StateFile) setEnv(path, key, value string) (bool, error) {
	root, err := f.root()
	if err != nil {
		return false, err
	}
	entry, err := findEntry(root, "env_files", path)
	if err != nil {
		return false, err
	}
	set := mapValue(entry, "set")
	if set != nil && set.Kind == yaml.MappingNode {
		if v := mapValue(set, key); v != nil {
			if v.Value == value {
				return false, nil
			}
			return false, fmt.Errorf("env_files entry %s already sets %s to another value", path, key)
		}
	}
	valueNode := scalar(value, valueStyle(value))
	expect := func(doc any) error {
		e := expectedEntry(doc, "env_files", path)
		m, _ := e["set"].(map[string]any)
		if m == nil {
			m = map[string]any{}
			e["set"] = m
		}
		m[key] = value
		return nil
	}
	ind := strings.Repeat(" ", entryIndent(entry))
	switch {
	case set == nil:
		end, err := endLine(entry)
		if err != nil {
			return false, err
		}
		return true, f.edit(insertAfter(end, ind+"set:", ind+"  "+key+": "+render(valueNode)), expect)
	case set.Kind == yaml.MappingNode && set.Style&yaml.FlowStyle != 0:
		set.Content = append(set.Content, scalar(key, 0), valueNode)
		return true, f.edit(rewriteFlow(set), expect)
	case set.Kind == yaml.MappingNode && len(set.Content) > 0:
		end, err := endLine(set)
		if err != nil {
			return false, err
		}
		childInd := strings.Repeat(" ", set.Content[0].Column-1)
		return true, f.edit(insertAfter(end, childInd+key+": "+render(valueNode)), expect)
	}
	return false, fmt.Errorf("env_files entry %s: set is not a map", path)
}

// Ignore adds items to the ignore list of the env_files or blocks entry with
// path, creating the list when it is missing, and returns how many it added
// (items already there are skipped).
func (f *StateFile) Ignore(section, path string, items ...string) (int, error) {
	n, err := f.ignore(section, path, items)
	return n, f.wrap(err)
}

func (f *StateFile) ignore(section, path string, items []string) (int, error) {
	if section != "env_files" && section != "blocks" {
		return 0, fmt.Errorf("ignore is only for env_files and blocks, not %q", section)
	}
	find := func(root *yaml.Node) (*yaml.Node, error) { return findEntry(root, section, path) }
	expected := func(doc any) map[string]any { return expectedEntry(doc, section, path) }
	return f.addIgnore(section, path, items, find, expected)
}

// IgnoreBlock adds items to the ignore list of the blocks entry with path and
// name, for a file that has several blocks entries (Ignore finds an entry by
// path alone), and returns how many it added (items already there are
// skipped). Every blocks entry of a file counts its ignore list.
func (f *StateFile) IgnoreBlock(path, name string, items ...string) (int, error) {
	find := func(root *yaml.Node) (*yaml.Node, error) { return findBlock(root, path, name) }
	expected := func(doc any) map[string]any { return expectedBlock(doc, path, name) }
	n, err := f.addIgnore("blocks", path, items, find, expected)
	return n, f.wrap(err)
}

// addIgnore adds items to the ignore list of the entry find returns;
// expected returns that entry in the decoded document.
func (f *StateFile) addIgnore(section, path string, items []string, find func(*yaml.Node) (*yaml.Node, error), expected func(any) map[string]any) (int, error) {
	added := 0
	for _, item := range items {
		root, err := f.root()
		if err != nil {
			return added, err
		}
		entry, err := find(root)
		if err != nil {
			return added, err
		}
		list := mapValue(entry, "ignore")
		if list != nil && list.Kind == yaml.SequenceNode && hasItem(list, item) {
			continue
		}
		expect := func(doc any) error {
			e := expected(doc)
			l, _ := e["ignore"].([]any)
			e["ignore"] = append(l, item)
			return nil
		}
		ind := strings.Repeat(" ", entryIndent(entry))
		node := scalar(item, 0)
		switch {
		case list == nil:
			end, err := endLine(entry)
			if err != nil {
				return added, err
			}
			err = f.edit(insertAfter(end, ind+"ignore:", ind+"  - "+render(node)), expect)
			if err != nil {
				return added, err
			}
		case list.Kind == yaml.SequenceNode && list.Style&yaml.FlowStyle != 0:
			list.Content = append(list.Content, node)
			if err := f.edit(rewriteFlow(list), expect); err != nil {
				return added, err
			}
		case list.Kind == yaml.SequenceNode && len(list.Content) > 0:
			end, err := endLine(list)
			if err != nil {
				return added, err
			}
			dash := strings.Repeat(" ", list.Content[0].Column-3)
			if err := f.edit(insertAfter(end, dash+"- "+render(node)), expect); err != nil {
				return added, err
			}
		default:
			return added, fmt.Errorf("%s entry %s: ignore is not a list", section, path)
		}
		added++
	}
	return added, nil
}

// OnlyEnv limits the variable key of the env_files entry with path to hosts
// (inventory names), writing it to the entry's only map, which is created when
// it is missing. key must be in the entry's set. It reports whether the file
// changed: false when key already has these hosts; other hosts are an error.
func (f *StateFile) OnlyEnv(path, key string, hosts ...string) (bool, error) {
	changed, err := f.onlyEnv(path, key, hosts)
	return changed, f.wrap(err)
}

func (f *StateFile) onlyEnv(path, key string, hosts []string) (bool, error) {
	if err := checkOnly(hosts); err != nil {
		return false, err
	}
	root, err := f.root()
	if err != nil {
		return false, err
	}
	entry, err := findEntry(root, "env_files", path)
	if err != nil {
		return false, err
	}
	if mapValue(mapValue(entry, "set"), key) == nil {
		return false, fmt.Errorf("env_files entry %s does not set %s", path, key)
	}
	only := mapValue(entry, "only")
	if v := mapValue(only, key); v != nil {
		if sameHosts(v, hosts) {
			return false, nil
		}
		return false, fmt.Errorf("env_files entry %s already limits %s to other hosts", path, key)
	}
	list := hostList(hosts)
	expect := func(doc any) error {
		e := expectedEntry(doc, "env_files", path)
		m, _ := e["only"].(map[string]any)
		if m == nil {
			m = map[string]any{}
			e["only"] = m
		}
		m[key] = expectedHosts(hosts)
		return nil
	}
	ind := strings.Repeat(" ", entryIndent(entry))
	switch {
	case only == nil:
		end, err := endLine(entry)
		if err != nil {
			return false, err
		}
		return true, f.edit(insertAfter(end, ind+"only:", ind+"  "+key+": "+render(list)), expect)
	case only.Kind == yaml.MappingNode && only.Style&yaml.FlowStyle != 0:
		only.Content = append(only.Content, scalar(key, 0), list)
		return true, f.edit(rewriteFlow(only), expect)
	case only.Kind == yaml.MappingNode && len(only.Content) > 0:
		end, err := endLine(only)
		if err != nil {
			return false, err
		}
		childInd := strings.Repeat(" ", only.Content[0].Column-1)
		return true, f.edit(insertAfter(end, childInd+key+": "+render(list)), expect)
	}
	return false, fmt.Errorf("env_files entry %s: only is not a map", path)
}

// OnlyBlock limits the blocks entry with path and name to hosts (inventory
// names), writing its only list. It reports whether the file changed: false
// when the entry already has these hosts; other hosts are an error.
func (f *StateFile) OnlyBlock(path, name string, hosts ...string) (bool, error) {
	changed, err := f.onlyBlock(path, name, hosts)
	return changed, f.wrap(err)
}

func (f *StateFile) onlyBlock(path, name string, hosts []string) (bool, error) {
	if err := checkOnly(hosts); err != nil {
		return false, err
	}
	root, err := f.root()
	if err != nil {
		return false, err
	}
	entry, err := findBlock(root, path, name)
	if err != nil {
		return false, err
	}
	if only := mapValue(entry, "only"); only != nil {
		if sameHosts(only, hosts) {
			return false, nil
		}
		return false, fmt.Errorf("block %s of %s already has only with other hosts", name, path)
	}
	expect := func(doc any) error {
		e := expectedBlock(doc, path, name)
		e["only"] = expectedHosts(hosts)
		return nil
	}
	end, err := endLine(entry)
	if err != nil {
		return false, err
	}
	ind := strings.Repeat(" ", entryIndent(entry))
	return true, f.edit(insertAfter(end, ind+"only: "+render(hostList(hosts))), expect)
}

// BlockOptions are the optional fields of a new blocks entry.
type BlockOptions struct {
	InPlace bool     // position: in-place
	Only    []string // only: the hosts that get the block (nil: every host)
}

// AddBlock adds a blocks entry for path with name and content, after the last
// blocks entry of the same path (or at the end of blocks, creating the section
// when there is none).
func (f *StateFile) AddBlock(path, name, content string) error {
	return f.wrap(f.addBlock(path, name, content, BlockOptions{}))
}

// AddBlockWith is AddBlock with the fields of opts written in the entry.
func (f *StateFile) AddBlockWith(path, name, content string, opts BlockOptions) error {
	return f.wrap(f.addBlock(path, name, content, opts))
}

func (f *StateFile) addBlock(path, name, content string, opts BlockOptions) error {
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if strings.HasPrefix(content, " ") || strings.HasPrefix(content, "\t") {
		return errors.New("block content cannot start with a space")
	}
	if opts.Only != nil {
		if err := checkOnly(opts.Only); err != nil {
			return err
		}
	}
	root, err := f.root()
	if err != nil {
		return err
	}
	expect := func(doc any) error {
		m := doc.(map[string]any)
		l, _ := m["blocks"].([]any)
		e := map[string]any{"path": path, "name": name, "content": content}
		if opts.InPlace {
			e["position"] = "in-place"
		}
		if opts.Only != nil {
			e["only"] = expectedHosts(opts.Only)
		}
		m["blocks"] = append(l, e)
		return nil
	}
	entry := func(dash string) []string {
		lines := []string{
			dash + "- path: " + render(scalar(path, 0)),
			dash + "  name: " + render(scalar(name, 0)),
		}
		if opts.InPlace {
			lines = append(lines, dash+"  position: in-place")
		}
		if opts.Only != nil {
			lines = append(lines, dash+"  only: "+render(hostList(opts.Only)))
		}
		lines = append(lines, dash+"  content: |")
		for _, l := range strings.Split(strings.TrimSuffix(content, "\n"), "\n") {
			if l == "" {
				lines = append(lines, "")
			} else {
				lines = append(lines, dash+"    "+l)
			}
		}
		return lines
	}
	blocks := mapValue(root, "blocks")
	if blocks == nil {
		return f.edit(appendLines(append([]string{"blocks:"}, entry("  ")...)...), expect)
	}
	if blocks.Kind != yaml.SequenceNode || blocks.Style&yaml.FlowStyle != 0 || len(blocks.Content) == 0 {
		return errors.New("blocks is not a list written one entry per line")
	}
	after := blocks.Content[len(blocks.Content)-1]
	for _, b := range blocks.Content {
		if p := mapValue(b, "path"); p != nil && p.Value == path {
			if n := mapValue(b, "name"); n != nil && n.Value == name {
				return fmt.Errorf("already has a block %s for %s", name, path)
			}
			after = b
		}
	}
	end, err := endLine(after)
	if err != nil {
		return err
	}
	return f.edit(insertAfter(end, entry(strings.Repeat(" ", entryIndent(after)-2))...), expect)
}

// Path is the file's path, as given to OpenStateFile.
func (f *StateFile) Path() string { return f.path }

// Save writes the file when an edit changed it, keeping its mode.
func (f *StateFile) Save() error {
	if !f.changed {
		return nil
	}
	return f.wrap(secretsfile.WriteAtomic(f.path, f.text, f.mode))
}

// FindStateFile returns the file of the state at root (root itself or a file
// it includes) that holds the section entry with path, as written.
func FindStateFile(root, section, path string) (string, error) {
	var found []string
	var walk func(file string, seen map[string]bool) error
	walk = func(file string, seen map[string]bool) error {
		if seen[file] {
			return nil // decodeState reports cycles and repeats
		}
		seen[file] = true
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(text, &doc); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if len(doc.Content) == 0 {
			return nil
		}
		if _, err := findEntry(doc.Content[0], section, path); err == nil {
			found = append(found, file)
		}
		if inc := mapValue(doc.Content[0], "include"); inc != nil {
			for _, p := range inc.Content {
				if err := walk(relativeTo(file, p.Value), seen); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, map[string]bool{}); err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("%s: no %s entry with path %s in it or the files it includes", root, section, path)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%s: %s entries with path %s are in %s", root, section, path, strings.Join(found, " and "))
}

func (f *StateFile) wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", f.path, err)
}

func (f *StateFile) root() (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(f.text, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("top level must be a map of sections")
	}
	return doc.Content[0], nil
}

// textEdit changes the lines of the file.
type textEdit func(lines []string) ([]string, error)

// edit applies change to the text, then checks that the parsed result is the
// parsed original with expect applied to it, and nothing else.
func (f *StateFile) edit(change textEdit, expect func(doc any) error) error {
	var want any
	if err := yaml.Unmarshal(f.text, &want); err != nil {
		return err
	}
	if want == nil {
		want = map[string]any{}
	}
	if err := expect(want); err != nil {
		return err
	}
	lines := strings.Split(string(f.text), "\n")
	lines, err := change(lines)
	if err != nil {
		return err
	}
	text := []byte(strings.Join(lines, "\n"))
	var got any
	if err := yaml.Unmarshal(text, &got); err != nil || !reflect.DeepEqual(got, want) {
		return errors.New("cannot edit it safely (the result would not read as expected); add it by hand")
	}
	f.text, f.changed = text, true
	return nil
}

// insertAfter inserts lines after line n (1-based).
func insertAfter(n int, add ...string) textEdit {
	return func(lines []string) ([]string, error) {
		if n < 1 || n > len(lines) {
			return nil, errors.New("cannot find where to add it; add it by hand")
		}
		out := append(append(append([]string{}, lines[:n]...), add...), lines[n:]...)
		return out, nil
	}
}

// appendLines adds lines at the end of the file.
func appendLines(add ...string) textEdit {
	return func(lines []string) ([]string, error) {
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = lines[:n-1] // the text ended with a newline
		}
		return append(append(lines, add...), ""), nil
	}
}

// rewriteFlow rewrites the line of the one-line map or list node, already
// changed in memory, keeping what is before it and its comment.
func rewriteFlow(node *yaml.Node) textEdit {
	return func(lines []string) ([]string, error) {
		i := node.Line - 1
		if i < 0 || i >= len(lines) || node.Column-1 > len(lines[i]) {
			return nil, errors.New("cannot find where to add it; add it by hand")
		}
		line := lines[i][:node.Column-1] + render(node)
		comment := node.LineComment
		if comment == "" && len(node.Content) > 0 {
			comment = node.Content[len(node.Content)-1].LineComment
		}
		if comment != "" {
			line += " " + comment
		}
		out := append([]string{}, lines...)
		out[i] = line
		return out, nil
	}
}

// endLine returns the last line (1-based) that node takes in the file.
func endLine(node *yaml.Node) (int, error) {
	switch node.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		if node.Style&yaml.FlowStyle != 0 || len(node.Content) == 0 {
			return node.Line, nil // one line, checked by edit
		}
		return endLine(node.Content[len(node.Content)-1])
	case yaml.ScalarNode:
		switch {
		case node.Style&yaml.LiteralStyle != 0:
			return node.Line + strings.Count(strings.TrimRight(node.Value, "\n"), "\n") + 1, nil
		case node.Style&yaml.FoldedStyle != 0, strings.Contains(node.Value, "\n"):
			return 0, errors.New("cannot add after a value written on several lines; add it by hand")
		}
		return node.Line, nil
	}
	return 0, errors.New("cannot find where to add it; add it by hand")
}

// findEntry returns the item of the section list whose path is path.
func findEntry(root *yaml.Node, section, path string) (*yaml.Node, error) {
	list := mapValue(root, section)
	var found *yaml.Node
	if list != nil && list.Kind == yaml.SequenceNode {
		for _, item := range list.Content {
			if p := mapValue(item, "path"); p != nil && p.Value == path {
				if found != nil {
					return nil, fmt.Errorf("has two %s entries with path %s", section, path)
				}
				found = item
			}
		}
	}
	if found == nil {
		return nil, fmt.Errorf("has no %s entry with path %s", section, path)
	}
	if found.Style&yaml.FlowStyle != 0 {
		return nil, fmt.Errorf("%s entry %s is written on one line; write it one field per line first", section, path)
	}
	return found, nil
}

// findBlock returns the blocks entry with path and name.
func findBlock(root *yaml.Node, path, name string) (*yaml.Node, error) {
	list := mapValue(root, "blocks")
	if list != nil && list.Kind == yaml.SequenceNode {
		for _, item := range list.Content {
			p, n := mapValue(item, "path"), mapValue(item, "name")
			if p == nil || n == nil || p.Value != path || n.Value != name {
				continue
			}
			if item.Style&yaml.FlowStyle != 0 {
				return nil, fmt.Errorf("block %s of %s is written on one line; write it one field per line first", name, path)
			}
			return item, nil // checkDuplicates refuses a second one
		}
	}
	return nil, fmt.Errorf("has no blocks entry with path %s and name %s", path, name)
}

// expectedBlock returns the decoded blocks entry with path and name in doc.
func expectedBlock(doc any, path, name string) map[string]any {
	for _, item := range doc.(map[string]any)["blocks"].([]any) {
		if e, ok := item.(map[string]any); ok && fmt.Sprint(e["path"]) == path && fmt.Sprint(e["name"]) == name {
			return e
		}
	}
	return map[string]any{}
}

// checkOnly refuses an only list without hosts or with an empty host name.
func checkOnly(hosts []string) error {
	if len(hosts) == 0 {
		return errors.New("only needs at least one host")
	}
	if err := checkHosts(hosts); err != nil {
		return fmt.Errorf("only %w", err)
	}
	return nil
}

// hostList is hosts as a YAML list, written on one line.
func hostList(hosts []string) *yaml.Node {
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, h := range hosts {
		list.Content = append(list.Content, scalar(h, 0))
	}
	return list
}

func expectedHosts(hosts []string) []any {
	out := make([]any, len(hosts))
	for i, h := range hosts {
		out[i] = h
	}
	return out
}

// sameHosts reports whether the list node holds hosts, in that order.
func sameHosts(list *yaml.Node, hosts []string) bool {
	if list.Kind != yaml.SequenceNode || len(list.Content) != len(hosts) {
		return false
	}
	for i, n := range list.Content {
		if n.Value != hosts[i] {
			return false
		}
	}
	return true
}

// expectedEntry returns the decoded section entry with path in doc.
func expectedEntry(doc any, section, path string) map[string]any {
	for _, item := range doc.(map[string]any)[section].([]any) {
		if e, ok := item.(map[string]any); ok && fmt.Sprint(e["path"]) == path {
			return e
		}
	}
	return map[string]any{}
}

// entryIndent is the column (0-based) of the first key of a list item.
func entryIndent(item *yaml.Node) int {
	if len(item.Content) > 0 {
		return item.Content[0].Column - 1
	}
	return item.Column - 1
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func hasItem(list *yaml.Node, item string) bool {
	for _, n := range list.Content {
		if n.Value == item {
			return true
		}
	}
	return false
}

func scalar(v string, style yaml.Style) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: style}
}

// valueStyle single-quotes values that use {{ }} (they hold double quotes).
func valueStyle(v string) yaml.Style {
	if strings.Contains(v, "{{") && !strings.Contains(v, "'") {
		return yaml.SingleQuotedStyle
	}
	return 0
}

// render writes node as YAML on one line.
func render(node *yaml.Node) string {
	n := *node
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	if n.Kind != yaml.ScalarNode {
		n.Style |= yaml.FlowStyle
	}
	out, err := yaml.Marshal(&n)
	if err != nil {
		return node.Value
	}
	return strings.TrimSuffix(string(out), "\n")
}
