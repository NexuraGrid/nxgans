package yaml

import (
	"fmt"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// AdoptEntry is an env_files or blocks entry of a state, as written in the
// file that holds it, with the resource one host gets from it (see nxgans
// adopt, which edits entries as written and reads files as rendered).
type AdoptEntry struct {
	Section string // "env_files" or "blocks"
	File    string // the state file that holds the entry: the root or a file it includes
	Path    string // path as written in File (it may use {{ }})
	Name    string // block name as written (blocks)
	// Resource is the modules.EnvFile or modules.Block the host gets, as
	// LoadState builds it (the reporting block carries the ignore lists of
	// its file); nil when the entry is for other hosts only.
	Resource ports.Resource
}

// AdoptEntries returns every env_files entry, then every blocks entry, of the
// state at path in state order (a file's own entries, then the files it
// includes), with the resources LoadState builds for host.
func AdoptEntries(path string, secrets ports.Secrets, host templating.Host) ([]AdoptEntry, error) {
	resources, err := LoadState(path, secrets, host)
	if err != nil {
		return nil, err
	}
	// Which entries host gets depends on set keys and only lists, which are
	// never rendered, so the state is decoded as written.
	var rendered stateFile
	if err := decodeState(path, &rendered); err != nil {
		return nil, err
	}
	var written []AdoptEntry
	if err := writtenEntries(path, map[string]bool{}, &written); err != nil {
		return nil, err
	}
	if len(written) != len(rendered.EnvFiles)+len(rendered.Blocks) {
		return nil, fmt.Errorf("%s: the state changed while it was read", path)
	}
	var envs, blocks []ports.Resource
	for _, r := range resources {
		switch r.(type) {
		case modules.EnvFile:
			envs = append(envs, r)
		case modules.Block:
			blocks = append(blocks, r)
		}
	}
	for i := range written {
		var gets bool
		var next *[]ports.Resource
		if i < len(rendered.EnvFiles) {
			e := rendered.EnvFiles[i]
			set, _, err := envOnly(path, e.Path, e.Set, e.Ignore, e.Only, host.Name)
			if err != nil {
				return nil, err
			}
			gets, next = len(set) > 0, &envs
		} else {
			b := rendered.Blocks[i-len(rendered.EnvFiles)]
			if gets, err = blockOnly(path, b.Path, b.Only, host.Name); err != nil {
				return nil, err
			}
			next = &blocks
		}
		if !gets {
			continue
		}
		if len(*next) == 0 {
			return nil, fmt.Errorf("%s: cannot match %s entry %s to what the host gets", path, written[i].Section, written[i].Path)
		}
		written[i].Resource, *next = (*next)[0], (*next)[1:]
	}
	if len(envs)+len(blocks) > 0 {
		return nil, fmt.Errorf("%s: cannot match every env_files and blocks entry to what the host gets", path)
	}
	return written, nil
}

// writtenEntries appends the env_files entries, then the blocks entries, of
// file and the files it includes, in the order decodeState merges them.
func writtenEntries(root string, seen map[string]bool, out *[]AdoptEntry) error {
	var envs, blocks []AdoptEntry
	var walk func(file string) error
	walk = func(file string) error {
		if seen[file] {
			return nil // decodeState already refused cycles and repeats
		}
		seen[file] = true
		var f stateFile
		if err := decode(file, &f); err != nil {
			return err
		}
		for _, e := range f.EnvFiles {
			envs = append(envs, AdoptEntry{Section: "env_files", File: file, Path: e.Path})
		}
		for _, b := range f.Blocks {
			blocks = append(blocks, AdoptEntry{Section: "blocks", File: file, Path: b.Path, Name: b.Name})
		}
		for _, p := range f.Include {
			if err := walk(relativeTo(file, p)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return err
	}
	*out = append(append(*out, envs...), blocks...)
	return nil
}

// RenderBlock renders the content of a blocks entry of the state file at
// file for host as LoadState does: a secret may only be the whole value of a
// SetEnv line. Errors name keys, never values.
func RenderBlock(file, content string, host templating.Host, secrets ports.Secrets) (string, error) {
	return valueRenderer{host: host.WithStateFile(file), secrets: secrets, render: true}.blockContent(content, "blocks[0].content")
}
