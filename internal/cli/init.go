package cli

import (
	"bytes"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed starter
var starter embed.FS

// starterFiles are what init writes, in the order it reports them.
var starterFiles = []struct {
	name string
	mode os.FileMode
}{
	{"inventory.yaml", 0o644},
	{"state.yaml", 0o644},
	{"templates/app.env.tmpl", 0o644},
	{"secrets.yaml", 0o600}, // nxgans refuses a plain secrets file others can read
}

// runInit writes an example project. A file that already exists is kept.
func runInit(args []string, stdout, stderr io.Writer) int {
	set := flag.NewFlagSet("nxgans init", flag.ContinueOnError)
	set.SetOutput(stderr)
	set.Usage = func() { fmt.Fprint(stderr, usage) }
	if err := set.Parse(args); err != nil {
		return ExitUsage
	}
	if set.NArg() > 1 {
		fmt.Fprintln(stderr, "error: nxgans init takes at most one directory")
		return ExitUsage
	}
	dir := "."
	if set.NArg() == 1 {
		dir = set.Arg(0)
	}
	// Ignored first, so the secrets file is never there unprotected.
	err := ignoreSecrets(filepath.Join(dir, ".gitignore"), "secrets.yaml")
	for _, f := range starterFiles {
		if err != nil {
			break
		}
		path := filepath.Join(dir, filepath.FromSlash(f.name))
		var data []byte
		if data, err = fs.ReadFile(starter, "starter/"+f.name); err != nil {
			break
		}
		var created bool
		if created, err = createFile(path, data, f.mode); err != nil {
			break
		}
		status := "kept   "
		if created {
			status = "created"
		}
		fmt.Fprintln(stdout, status, path)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	fmt.Fprintf(stdout, `
Next:
  1. Put your server in inventory.yaml and your values in secrets.yaml.
  2. nxgans validate -i inventory.yaml -s state.yaml --secrets secrets.yaml
  3. nxgans doctor   -i inventory.yaml
  4. nxgans plan     -i inventory.yaml -s state.yaml --secrets secrets.yaml
`)
	return ExitOK
}

// createFile writes a new file and reports false when something is already at
// path (a link included), which stays as it is.
func createFile(path string, data []byte, mode os.FileMode) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.Write(data)
	return true, errors.Join(err, f.Close())
}

// ignoreSecrets adds name to the .gitignore at path unless it is listed.
func ignoreSecrets(path, name string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (git does not follow links): add %q to it yourself", path, name)
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line == name || line == "/"+name {
			return nil
		}
	}
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		data = append(data, '\n')
	}
	return os.WriteFile(path, append(data, name+"\n"...), 0o644)
}
