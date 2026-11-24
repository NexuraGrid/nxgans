package secretsfile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
)

// Entry is one secret to add. Key holds its segments ("shop-prod", "shop",
// "MAIL_PORT"); they are nested in the file and read back joined with dots
// (shop-prod.shop.MAIL_PORT). Segments may contain dots, like host names.
type Entry struct {
	Key   []string
	Value string
}

func (e Entry) flat() string { return strings.Join(e.Key, ".") }

// AddOptions configures Add.
type AddOptions struct {
	// AgeKeyFile decrypts an existing age-encrypted file.
	AgeKeyFile string
	// Recipients encrypt an age file again ("age1..." public keys); usually
	// the .age-recipients file next to it.
	Recipients []string
}

// Add adds entries to the secrets file at path and returns how many it added.
// A missing file is created: age-encrypted when path ends with .age, else
// plain with mode 0600. An existing file keeps its keys, order and comments;
// an encrypted one is decrypted in memory and encrypted again for
// opts.Recipients. A key already there with the same value is skipped; with
// another value nothing is written. Errors never show values.
func Add(path string, entries []Entry, opts AddOptions) (int, error) {
	fail := func(err error) (int, error) { return 0, fmt.Errorf("secrets file %s: %w", path, err) }
	encrypted := strings.HasSuffix(path, ".age")
	var plain []byte
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fail(err)
	case agecrypt.IsEncrypted(data):
		encrypted = true
		ids, err := loadKey(Options{AgeKeyFile: opts.AgeKeyFile}, path)
		if err != nil {
			return 0, err // already names the file
		}
		if plain, err = agecrypt.Decrypt(data, ids); err != nil {
			return fail(fmt.Errorf("cannot decrypt with the given age key: %w", err))
		}
	default:
		if err := checkPlainMode(path); err != nil {
			return 0, err // already names the file
		}
		plain = data
	}
	if encrypted && len(opts.Recipients) == 0 {
		return fail(errors.New("no recipients to encrypt it again for (create .age-recipients next to it)"))
	}

	todo, err := newEntries(plain, entries)
	if err != nil {
		return fail(err)
	}
	if len(todo) == 0 {
		return 0, nil
	}
	out, err := insert(plain, todo)
	if err != nil {
		return fail(err)
	}
	mode := os.FileMode(0o600)
	if encrypted {
		if out, err = agecrypt.Encrypt(out, opts.Recipients); err != nil {
			return fail(err)
		}
		mode = 0o644 // encrypted files are committed
	}
	if err := WriteAtomic(path, out, mode); err != nil {
		return fail(err)
	}
	return len(todo), nil
}

// newEntries returns the entries that are not in the file yet, refusing a key
// given twice with different values or already there with another value.
func newEntries(plain []byte, entries []Entry) ([]Entry, error) {
	have, err := parse(plain)
	if err != nil {
		return nil, err
	}
	given := map[string]string{}
	var todo []Entry
	for _, e := range entries {
		k := e.flat()
		if len(e.Key) == 0 || strings.Contains(k, "..") || strings.HasPrefix(k, ".") || strings.HasSuffix(k, ".") {
			return nil, fmt.Errorf("invalid key %q", k)
		}
		if v, ok := given[k]; ok {
			if v != e.Value {
				return nil, fmt.Errorf("key %q is given twice with different values; nothing was written", k)
			}
			continue
		}
		given[k] = e.Value
		if v, ok := have[k]; ok {
			if v != e.Value {
				return nil, fmt.Errorf("key %q already exists with another value; nothing was written", k)
			}
			continue
		}
		todo = append(todo, e)
	}
	return todo, nil
}

// insert adds entries to the YAML document plain, nesting each key under the
// groups it names (reusing the ones that exist), and checks the result.
func insert(plain []byte, entries []Entry) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(plain)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("invalid YAML%s", yamlLine(err))
	}
	if len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	for _, e := range entries {
		node := doc.Content[0]
		for i, seg := range e.Key {
			last := i == len(e.Key)-1
			child := lookup(node, seg)
			switch {
			case child == nil && last:
				node.Content = append(node.Content, str(seg, 0), str(e.Value, yaml.DoubleQuotedStyle))
			case child == nil:
				child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				node.Content = append(node.Content, str(seg, 0), child)
			case last:
				return nil, fmt.Errorf("key %q holds a group, so it cannot hold a value; nothing was written", e.flat())
			case child.Kind != yaml.MappingNode:
				return nil, fmt.Errorf("key %q holds a value, so it cannot hold %q; nothing was written", strings.Join(e.Key[:i+1], "."), e.flat())
			}
			node = child
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	got, err := parse(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("the result would not be a valid secrets file: %w", err)
	}
	for _, e := range entries {
		if got[e.flat()] != e.Value {
			return nil, fmt.Errorf("key %q would not read back as written; nothing was written", e.flat())
		}
	}
	return buf.Bytes(), nil
}

// lookup returns the value node of key in the mapping node, or nil.
func lookup(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func str(v string, style yaml.Style) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: style}
}

// checkPlainMode refuses a plain secrets file readable by group or others,
// like ssh does with private keys.
func checkPlainMode(p string) error {
	info, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("secrets file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("secrets file %s is accessible by other users (mode %04o); run: chmod 600 %s (or encrypt it with: nxgans secrets encrypt)", p, info.Mode().Perm(), p)
	}
	return nil
}

// WriteAtomic writes data to a temporary file next to path with mode, then
// renames it over path, so a reader never sees half a file.
func WriteAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".nxgans-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
