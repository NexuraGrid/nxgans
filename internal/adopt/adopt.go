// Package adopt builds what nxgans adopt writes: it groups the variables and
// lines that the state does not manage, as every host has them, and turns
// the answers into edits of the state files (names and secret references)
// and secrets (values). It never connects to a host and never writes a file:
// the caller reads the hosts, asks the questions, and saves the result.
package adopt

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
)

// Answer is what to do with an item.
type Answer int

const (
	Skip   Answer = iota // leave it as it is (plan keeps reporting it)
	Every                // manage it on every host that read the file
	Only                 // manage it only on the hosts that have it
	Ignore               // add it to the entry's ignore list
)

// Item is a variable or a line that some hosts have and the state does not
// manage, grouped across hosts: a variable by name, a plain line by its
// trimmed text, a SetEnv line by "SetEnv NAME".
type Item struct {
	Key    string            // the group key
	Name   string            // variable or SetEnv name; "" for a plain line
	Line   string            // a plain line, trimmed (shown in the question)
	Hosts  []string          // hosts that have it, in host order
	Values map[string]string // value on each host (variables and SetEnv lines)
	// Unmanageable says why the item cannot be managed, naming no value.
	Unmanageable string
	// Unignorable says why the item cannot be ignored.
	Unignorable string
	Answer      Answer
	// Extra holds the values entered for the hosts that lack the item, when
	// it is managed on every host.
	Extra map[string]string
}

// NeedsValue reports whether managing the item on a host that lacks it
// needs a value (variables and SetEnv lines do; plain lines do not).
func (it *Item) NeedsValue() bool { return it.Name != "" }

// SameValue reports whether every host that has the item has the same value.
func (it *Item) SameValue() bool {
	for _, h := range it.Hosts {
		if it.Values[h] != it.Values[it.Hosts[0]] {
			return false
		}
	}
	return true
}

// File is an env_files or blocks file of the state with its unmanaged items.
type File struct {
	Section string // "env_files" or "blocks"
	// Entry is the entry adopt edits: the env_files entry of the file, or the
	// first blocks entry of the file in state order (its ignore list counts
	// on every host).
	Entry nxyaml.AdoptEntry
	Hosts []string // hosts that read the file, in host order
	Items []*Item  // in file order (of the first host that has them)

	order int                       // position of Entry in the state
	texts map[string]string         // blocks: the file on each host
	lines map[string][]modules.Line // blocks: the unmanaged lines on each host
	names map[string]bool           // blocks: names in use (state and markers on hosts)
}

// Reading is a file as one host has it: the text of the file of Entry,
// whose Resource is what that host gets.
type Reading struct {
	Host  string
	Entry nxyaml.AdoptEntry
	Text  string
}

var keyName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Collect groups the unmanaged items of readings (in host order) per file.
// entries are the env_files and blocks entries of the state, as written, in
// state order (AdoptEntries of any host). Files come in state order.
func Collect(entries []nxyaml.AdoptEntry, readings []Reading) []*File {
	index := func(e nxyaml.AdoptEntry) int {
		for i, x := range entries {
			if x.Section == e.Section && x.File == e.File && x.Path == e.Path && x.Name == e.Name {
				return i
			}
		}
		return len(entries)
	}
	byKey := map[string]*File{}
	var files []*File
	for _, r := range readings {
		target := r.Entry
		if r.Entry.Section == "blocks" {
			for _, e := range entries { // the first blocks entry of the file
				if e.Section == "blocks" && e.Path == r.Entry.Path {
					target = e
					break
				}
			}
		}
		k := target.Section + "\x00" + target.Path
		f := byKey[k]
		if f == nil {
			target.Resource = nil
			f = &File{Section: target.Section, Entry: target, order: index(target),
				texts: map[string]string{}, lines: map[string][]modules.Line{}, names: map[string]bool{}}
			for _, e := range entries {
				if e.Section == "blocks" && e.Path == target.Path {
					f.names[e.Name] = true
				}
			}
			byKey[k] = f
			files = append(files, f)
		}
		f.Hosts = append(f.Hosts, r.Host)
		switch res := r.Entry.Resource.(type) {
		case modules.EnvFile:
			f.addVars(r.Host, res, r.Text)
		case modules.Block:
			f.addLines(r.Host, res, r.Text)
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].order < files[j].order })
	return files
}

func (f *File) item(key string) *Item {
	for _, it := range f.Items {
		if it.Key == key {
			return it
		}
	}
	it := &Item{Key: key, Values: map[string]string{}, Extra: map[string]string{}}
	f.Items = append(f.Items, it)
	return it
}

func (f *File) addVars(host string, e modules.EnvFile, text string) {
	vars := modules.UnmanagedVars(text, e.Set, e.Ignore)
	sort.SliceStable(vars, func(i, j int) bool { return vars[i].Line < vars[j].Line })
	for _, v := range vars {
		it := f.item(v.Key)
		it.Name = v.Key
		it.Hosts = append(it.Hosts, host)
		it.Values[host] = v.Value
		if v.Count > 1 && it.Unmanageable == "" {
			it.Unmanageable = fmt.Sprintf("it is written %d times in the file on %s; leave one and run adopt again", v.Count, host)
		}
	}
}

func (f *File) addLines(host string, b modules.Block, text string) {
	comment := b.Comment
	if comment == "" {
		comment = "#"
	}
	f.texts[host] = text
	for _, l := range strings.Split(text, "\n") {
		if _, rest, ok := strings.Cut(strings.TrimSpace(l), " BEGIN nxgans "); ok && rest != "" {
			f.names[rest] = true
		}
	}
	lines := modules.UnmanagedLines(text, comment, b.Ignore)
	f.lines[host] = lines
	count := map[string]int{}
	for _, l := range lines {
		count[lineKey(l)]++
	}
	for _, l := range lines {
		key := lineKey(l)
		it := f.item(key)
		if len(it.Hosts) > 0 && it.Hosts[len(it.Hosts)-1] == host {
			continue // written twice: already counted
		}
		it.Hosts = append(it.Hosts, host)
		if count[key] > 1 && it.Unmanageable == "" {
			it.Unmanageable = fmt.Sprintf("it is written %d times in the file on %s; leave one and run adopt again", count[key], host)
		}
		if l.SetEnv == nil {
			it.Line = strings.TrimSpace(l.Text)
			continue
		}
		it.Name = l.SetEnv.Name
		it.Values[host] = l.SetEnv.Value
		switch {
		case it.Unmanageable != "":
		case !l.SetEnv.Writable:
			it.Unmanageable = fmt.Sprintf("its value on %s cannot be written back as a secret (SetEnv written another way, a \\, a control character, or a \" in a value that needs quotes)", host)
		case !keyName.MatchString(l.SetEnv.Name):
			it.Unmanageable = "its name cannot be part of a secret key (letters, digits, _, . and -)"
		}
		if strings.Fields(l.Text)[0] != "SetEnv" && it.Unignorable == "" {
			it.Unignorable = "ignore matches SetEnv lines written \"SetEnv\" only"
		}
	}
}

// lineKey groups a line: "SetEnv NAME" for a SetEnv line, else its text trimmed.
func lineKey(l modules.Line) string {
	if l.SetEnv != nil {
		return "SetEnv " + l.SetEnv.Name
	}
	return strings.TrimSpace(l.Text)
}
