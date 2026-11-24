package adopt

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// Options configure Build.
type Options struct {
	// Project is the key level after the host (--project), or "".
	Project string
	// PerFile uses, as the project of each entry, the name of the state file
	// that holds it without its extension (--project-per-file).
	PerFile bool
	// Hosts are every inventory host the state applies to. When a file was
	// not read on all of them (--host, --group, or entries for some hosts
	// only), what is managed on "every host" is limited with only: to the
	// hosts that read it, so the others never need its secrets.
	Hosts []string
	// Template is what templates see of each host that read a file, to check
	// that each new block renders to the lines it wraps.
	Template map[string]templating.Host
}

// Result is every change, built in memory and checked; nothing is written.
type Result struct {
	States  []*nxyaml.StateFile // edited state files, in the order first edited
	Secrets []secretsfile.Entry // one per host and key
	// Summary lists the changes of each state file: files, names, hosts and
	// keys, never values.
	Summary []string
}

var projectName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// CheckProject refuses a --project value that cannot be a key level.
func CheckProject(p string) error {
	if !projectName.MatchString(p) {
		return fmt.Errorf("--project %q: use letters, digits, _ and - only", p)
	}
	return nil
}

// member is a managed variable or SetEnv line, with the hosts that get its
// secret and the level of its key.
type member struct {
	file    *File
	item    *Item
	project string
	perFile bool // project is the name of the file (projectSecret)
	folder  string
	hosts   []string
	values  map[string]string
}

func (m *member) level() string {
	var l string
	for _, s := range []string{m.project, m.folder} {
		if s != "" {
			l += s + "."
		}
	}
	return l
}

// ref is the secret reference written in the state: projectSecret when the
// project is the name of the file that holds it, else hostSecret.
func (m *member) ref() string {
	if m.perFile {
		var folder string
		if m.folder != "" {
			folder = m.folder + "."
		}
		return fmt.Sprintf(`{{ projectSecret "%s%s" }}`, folder, m.item.Name)
	}
	return fmt.Sprintf(`{{ hostSecret "%s%s" }}`, m.level(), m.item.Name)
}

func (m *member) key(host string) []string {
	var k []string
	for _, s := range []string{host, m.project, m.folder, m.item.Name} {
		if s != "" {
			k = append(k, s)
		}
	}
	return k
}

// Build turns the answers of files into edits of the state files and new
// secrets, refusing (with nothing to write) a key that would hold two values
// or a block that would not wrap the lines as they are on every host.
func Build(files []*File, o Options) (*Result, error) {
	members, err := keys(files, o)
	if err != nil {
		return nil, err
	}
	b := &builder{o: o, opened: map[string]*nxyaml.StateFile{}, summary: map[string][]string{}, mem: memSecrets{}}
	for _, m := range members {
		for _, h := range m.hosts {
			e := secretsfile.Entry{Key: m.key(h), Value: m.values[h]}
			flat := strings.Join(e.Key, ".")
			if _, ok := b.mem[flat]; !ok {
				b.secrets = append(b.secrets, e)
			}
			b.mem[flat] = e.Value
		}
	}
	byItem := map[*Item]*member{}
	for _, m := range members {
		byItem[m.item] = m
	}
	for _, f := range files {
		var err error
		if f.Section == "env_files" {
			err = b.envFile(f, byItem)
		} else {
			err = b.blocks(f, byItem)
		}
		if err != nil {
			return nil, err
		}
	}
	r := &Result{Secrets: b.secrets}
	for _, file := range b.order {
		r.States = append(r.States, b.opened[file])
		r.Summary = append(r.Summary, file+":")
		for _, l := range b.summary[file] {
			r.Summary = append(r.Summary, "  "+l)
		}
	}
	return r, nil
}

// keys gives every managed variable and SetEnv line its key level (S6): the
// project, plus the folder of the file when two files of a project have the
// name with different values on a host; a key that still holds two values is
// refused.
func keys(files []*File, o Options) ([]*member, error) {
	var members []*member
	for _, f := range files {
		project := o.Project
		if o.PerFile {
			base := filepath.Base(f.Entry.File)
			project = strings.TrimSuffix(base, filepath.Ext(base))
			if !projectName.MatchString(project) {
				return nil, fmt.Errorf("--project-per-file: the name of %s cannot be a key level (letters, digits, _ and -)", f.Entry.File)
			}
		}
		for _, it := range f.Items {
			if !it.NeedsValue() || (it.Answer != Every && it.Answer != Only) {
				continue
			}
			m := &member{file: f, item: it, project: project, perFile: o.PerFile, values: map[string]string{}}
			m.hosts = it.Hosts
			if it.Answer == Every {
				m.hosts = f.Hosts
			}
			for _, h := range m.hosts {
				if v, ok := it.Values[h]; ok {
					m.values[h] = v
				} else {
					m.values[h] = it.Extra[h]
				}
			}
			members = append(members, m)
		}
	}
	differ := func(a, b *member) bool {
		for h, v := range a.values {
			if w, ok := b.values[h]; ok && w != v {
				return true
			}
		}
		return false
	}
	for i, a := range members {
		for _, b := range members[i+1:] {
			if a.file != b.file && a.project == b.project && a.item.Name == b.item.Name && differ(a, b) {
				for _, m := range []*member{a, b} {
					if m.folder == "" {
						m.folder = folderOf(m.file.Entry.Path)
						if !projectName.MatchString(m.folder) {
							return nil, fmt.Errorf("%s and %s both have %s with different values, and the folder of %s cannot be a key level (letters, digits, _ and -); adopt them in separate runs with --project",
								a.file.Entry.Path, b.file.Entry.Path, a.item.Name, m.file.Entry.Path)
						}
					}
				}
			}
		}
	}
	for i, a := range members {
		for _, b := range members[i+1:] {
			if a.level() == b.level() && a.item.Name == b.item.Name && differ(a, b) {
				for h, v := range a.values {
					if w, ok := b.values[h]; ok && w != v {
						return nil, fmt.Errorf("secret key %s would hold two different values (%s and %s); adopt them in separate runs with --project; nothing was written",
							strings.Join(a.key(h), "."), a.file.Entry.Path, b.file.Entry.Path)
					}
				}
			}
		}
	}
	return members, nil
}

// folderOf is the name of the folder that holds a file (Linux or Windows path).
func folderOf(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	dir := p[:max(strings.LastIndex(p, "/"), 0)]
	return dir[strings.LastIndex(dir, "/")+1:]
}

type builder struct {
	o       Options
	opened  map[string]*nxyaml.StateFile
	order   []string
	summary map[string][]string
	secrets []secretsfile.Entry
	mem     memSecrets
}

func (b *builder) state(file string) (*nxyaml.StateFile, error) {
	if f, ok := b.opened[file]; ok {
		return f, nil
	}
	f, err := nxyaml.OpenStateFile(file)
	if err != nil {
		return nil, err
	}
	b.opened[file] = f
	b.order = append(b.order, file)
	return f, nil
}

func (b *builder) note(file, format string, args ...any) {
	b.summary[file] = append(b.summary[file], fmt.Sprintf(format, args...))
}

// partial reports whether hosts that read a file are not every host of the
// inventory: then "every host" is written as only those hosts.
func (b *builder) partial(f *File) bool {
	for _, h := range b.o.Hosts {
		if !slices.Contains(f.Hosts, h) {
			return true
		}
	}
	return false
}

func (b *builder) envFile(f *File, byItem map[*Item]*member) error {
	var ignore []string
	for _, it := range f.Items {
		switch it.Answer {
		case Ignore:
			ignore = append(ignore, it.Name)
			continue
		case Skip:
			continue
		}
		sf, err := b.state(f.Entry.File)
		if err != nil {
			return err
		}
		m := byItem[it]
		if _, err := sf.SetEnv(f.Entry.Path, it.Name, m.ref()); err != nil {
			return err
		}
		only := it.Hosts
		if it.Answer == Every {
			only = nil
			if b.partial(f) {
				only = f.Hosts
			}
		}
		if only != nil {
			if _, err := sf.OnlyEnv(f.Entry.Path, it.Name, only...); err != nil {
				return err
			}
			b.note(f.Entry.File, "%s: set %s only on %s (key <host>.%s%s)", f.Entry.Path, it.Name, strings.Join(only, ", "), m.level(), it.Name)
		} else {
			b.note(f.Entry.File, "%s: set %s on every host (key <host>.%s%s)", f.Entry.Path, it.Name, m.level(), it.Name)
		}
	}
	if len(ignore) == 0 {
		return nil
	}
	sf, err := b.state(f.Entry.File)
	if err != nil {
		return err
	}
	if _, err := sf.Ignore("env_files", f.Entry.Path, ignore...); err != nil {
		return err
	}
	b.note(f.Entry.File, "%s: ignore %s", f.Entry.Path, strings.Join(ignore, ", "))
	return nil
}

// memSecrets serves the new values, to render the new blocks.
type memSecrets map[string]string

func (m memSecrets) Secret(_ context.Context, key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", fmt.Errorf("%w: %s", ports.ErrSecretNotFound, key)
	}
	return v, nil
}
