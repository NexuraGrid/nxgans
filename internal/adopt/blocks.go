package adopt

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
)

// setEnvPrefix is what comes before the value of a SetEnv line.
var setEnvPrefix = regexp.MustCompile(`^[ \t]*SetEnv[ \t]+[^ \t]+[ \t]+`)

// run is chosen lines that are contiguous on a host: one block (Q1, Q3).
type run struct {
	keys    []string
	content []string            // the block's lines: SetEnv values as secret references
	hosts   []string            // hosts that have it
	lines   map[string][]string // the lines on each host, without trailing spaces
	items   []*Item
}

// blocks wraps the chosen lines of a file in blocks adopted, adopted-2, ...
// written in place, and ignores the lines marked so in the first blocks
// entry of the file.
func (b *builder) blocks(f *File, byItem map[*Item]*member) error {
	chosen := map[string]*Item{}
	var ignore []string
	for _, it := range f.Items {
		switch it.Answer {
		case Every, Only:
			chosen[it.Key] = it
		case Ignore:
			ignore = append(ignore, it.Key)
		}
	}
	runs, err := f.runs(chosen, byItem)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if err := b.block(f, r); err != nil {
			return err
		}
	}
	if len(ignore) == 0 {
		return nil
	}
	sf, err := b.state(f.Entry.File)
	if err != nil {
		return err
	}
	if _, err := sf.IgnoreBlock(f.Entry.Path, f.Entry.Name, ignore...); err != nil {
		return err
	}
	b.note(f.Entry.File, "%s: ignore %s in block %s", f.Entry.Path, plural(len(ignore), "line"), f.Entry.Name)
	return nil
}

// runs finds, on each host, the chosen lines that are contiguous, and checks
// that a run is the same (lines and order) on every host that has any of
// its lines.
func (f *File) runs(chosen map[string]*Item, byItem map[*Item]*member) ([]*run, error) {
	var runs []*run
	owner := map[string]*run{}
	for _, h := range f.Hosts {
		var cur *run
		last := -1
		var hostRuns []*run
		for _, l := range f.lines[h] {
			it := chosen[lineKey(l)]
			if it == nil {
				cur = nil
				continue
			}
			if cur == nil || l.Number != last+1 {
				cur = &run{lines: map[string][]string{}}
				hostRuns = append(hostRuns, cur)
			}
			last = l.Number
			text := strings.TrimRight(l.Text, " \t")
			line := text
			if l.SetEnv != nil {
				line = setEnvPrefix.FindString(text) + byItem[it].ref()
			}
			cur.keys = append(cur.keys, it.Key)
			cur.items = append(cur.items, it)
			cur.content = append(cur.content, line)
			cur.lines[h] = append(cur.lines[h], text)
		}
		for _, r := range hostRuns {
			var found *run
			for _, k := range r.keys {
				o, ok := owner[k]
				if ok && found != nil && o != found {
					return nil, f.notTogether(h, found.hosts[0])
				}
				if ok {
					found = o
				}
			}
			if found == nil {
				r.hosts = []string{h}
				for _, k := range r.keys {
					owner[k] = r
				}
				runs = append(runs, r)
				continue
			}
			if !slices.Equal(found.keys, r.keys) || !slices.Equal(found.content, r.content) {
				return nil, f.notTogether(h, found.hosts[0])
			}
			found.hosts = append(found.hosts, h)
			found.lines[h] = r.lines[h]
		}
	}
	return runs, nil
}

func (f *File) notTogether(a, b string) error {
	return fmt.Errorf("%s: the chosen lines are not together and in the same order on %s and %s, so one block cannot wrap them on both; choose them again or adopt them by hand; nothing was written", f.Entry.Path, b, a)
}

// block adds the blocks entry of run r, after checking that it renders, on
// every host that has the lines, to exactly those lines, found once in the
// file (so the next apply wraps them where they are).
func (b *builder) block(f *File, r *run) error {
	every, only := false, false
	for _, it := range r.items {
		every = every || it.Answer == Every
		only = only || it.Answer == Only
	}
	if every && only {
		return fmt.Errorf("%s: lines next to each other are managed on every host and only on some; give them the same answer; nothing was written", f.Entry.Path)
	}
	var hosts []string
	switch {
	case only:
		hosts = r.hosts
	case b.partial(f):
		hosts = f.Hosts
	}
	if c := r.content[0]; strings.HasPrefix(c, " ") || strings.HasPrefix(c, "\t") {
		return fmt.Errorf("%s: a block cannot start with an indented line; adopt these lines by hand; nothing was written", f.Entry.Path)
	}
	name := "adopted"
	for n := 2; f.names[name]; n++ {
		name = fmt.Sprintf("adopted-%d", n)
	}
	f.names[name] = true
	content := strings.Join(r.content, "\n") + "\n"
	for _, h := range r.hosts {
		out, err := nxyaml.RenderBlock(f.Entry.File, content, b.o.Template[h], b.mem)
		if err != nil {
			return fmt.Errorf("%s: block %s cannot be written as the lines are on %s (%v); adopt them by hand; nothing was written", f.Entry.Path, name, h, err)
		}
		var got []string
		for _, l := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			got = append(got, strings.TrimRight(l, " \t"))
		}
		if !slices.Equal(got, r.lines[h]) {
			return fmt.Errorf("%s: block %s would not render to the lines as they are on %s (a value written another way, or {{ in a line); adopt them by hand; nothing was written", f.Entry.Path, name, h)
		}
		if n := occurrences(f.texts[h], r.lines[h]); n != 1 {
			return fmt.Errorf("%s: the lines of block %s are %d times in the file on %s, so they cannot be wrapped where they are; adopt them by hand; nothing was written", f.Entry.Path, name, n, h)
		}
	}
	sf, err := b.state(f.Entry.File)
	if err != nil {
		return err
	}
	if err := sf.AddBlockWith(f.Entry.Path, name, content, nxyaml.BlockOptions{InPlace: true, Only: hosts}); err != nil {
		return err
	}
	var names []string
	for _, it := range r.items {
		if it.Name != "" {
			names = append(names, "SetEnv "+it.Name)
		} else {
			names = append(names, strings.Fields(it.Line)[0])
		}
	}
	where := "every host"
	if hosts != nil {
		where = "only " + strings.Join(hosts, ", ")
	}
	b.note(f.Entry.File, "%s: add block %s in place, %s, on %s: %s", f.Entry.Path, name, plural(len(r.content), "line"), where, strings.Join(names, ", "))
	return nil
}

// occurrences counts where lines are, in a row, in text (lines compared
// without trailing spaces and "\r", as in-place blocks compare them).
func occurrences(text string, lines []string) int {
	var all []string
	for _, l := range strings.Split(text, "\n") {
		all = append(all, strings.TrimRight(l, " \t\r"))
	}
	n := 0
	for i := 0; i+len(lines) <= len(all); i++ {
		if slices.Equal(all[i:i+len(lines)], lines) {
			n++
		}
	}
	return n
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
