package yaml

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// decodeState reads the state file at root and every file it includes,
// appending the entries of each section in this order: the file's own entries,
// then each included file in the order listed (depth first). Relative files
// referenced by an included file are made relative to root, so readLocal
// resolves them against the included file.
func decodeState(root string, out *stateFile) error {
	return includeFile(root, root, out, nil, map[string]bool{})
}

func includeFile(root, file string, out *stateFile, chain []string, seen map[string]bool) error {
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	for i, c := range chain {
		if c == abs {
			names := make([]string, 0, len(chain)-i+1)
			for _, p := range chain[i:] {
				names = append(names, displayPath(root, p))
			}
			names = append(names, displayPath(root, abs))
			return fmt.Errorf("%s: include cycle: %s", root, strings.Join(names, " -> "))
		}
	}
	if seen[abs] {
		return fmt.Errorf("%s: %s is included more than once", root, displayPath(root, abs))
	}
	seen[abs] = true

	var f stateFile
	if err := decode(file, &f); err != nil {
		return err
	}
	includes := f.Include
	f.Include = nil
	if file != root {
		if err := rebase(root, file, &f); err != nil {
			return err
		}
	}
	appendState(out, &f, file)
	for _, p := range includes {
		if strings.Contains(p, "{{") {
			return fmt.Errorf("%s: include %q: include paths cannot use {{ }}", file, p)
		}
		child := relativeTo(file, p)
		if _, err := os.Stat(child); err != nil {
			return fmt.Errorf("%s: include %s: %w", file, p, err)
		}
		if err := includeFile(root, child, out, append(chain, abs), seen); err != nil {
			return err
		}
	}
	return nil
}

// rebase makes the relative files of an included file relative to root.
func rebase(root, file string, f *stateFile) error {
	dir, err := filepath.Rel(filepath.Dir(root), filepath.Dir(file))
	if err != nil {
		return err
	}
	move := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	for i := range f.Templates {
		f.Templates[i].Src = move(f.Templates[i].Src)
	}
	for i := range f.Compose {
		if f.Compose[i].Repo == "" { // with repo, file is relative to the repo
			f.Compose[i].File = move(f.Compose[i].File)
		}
	}
	for i := range f.Repos {
		f.Repos[i].KnownHosts = move(f.Repos[i].KnownHosts)
	}
	return nil
}

// appendState appends every section of src, read from file, to dst, and
// records file as the origin of each appended entry.
func appendState(dst, src *stateFile, file string) {
	d, s := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem()
	if dst.origins == nil {
		dst.origins = map[string][]string{}
	}
	for i := 0; i < d.NumField(); i++ {
		if d.Field(i).Kind() != reflect.Slice {
			continue
		}
		d.Field(i).Set(reflect.AppendSlice(d.Field(i), s.Field(i)))
		section := strings.Split(d.Type().Field(i).Tag.Get("yaml"), ",")[0]
		for j := 0; j < s.Field(i).Len(); j++ {
			dst.origins[section] = append(dst.origins[section], file)
		}
	}
}

// displayPath names p relative to the directory of root when it can.
func displayPath(root, p string) string {
	if rel, err := filepath.Rel(filepath.Dir(root), p); err == nil {
		return rel
	}
	return p
}
