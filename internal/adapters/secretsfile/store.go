// Package secretsfile implements ports.Secrets from local YAML files.
package secretsfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"gopkg.in/yaml.v3"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Store holds flattened secrets: nested keys are joined with dots.
type Store struct {
	values map[string]string
}

var _ ports.Secrets = (*Store)(nil)

// Options configures LoadWith.
type Options struct {
	// AgeKeyFile holds the private key used for age-encrypted files. It is
	// only read when an encrypted file is given.
	AgeKeyFile string
}

// Load reads plain files only; see LoadWith.
func Load(paths ...string) (*Store, error) { return LoadWith(Options{}, paths...) }

// LoadWith reads the files in order; a key in a later file overrides the same
// key in an earlier one (e.g. base.secrets.yaml then prod.secrets.yaml).
//
// Age-encrypted files (detected by content, armored or binary) are decrypted
// in memory and may be committed to git. Plain files readable by group or
// others are refused, like ssh does with private keys.
func LoadWith(opts Options, paths ...string) (*Store, error) {
	s := &Store{values: map[string]string{}}
	var ids []age.Identity
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("secrets file: %w", err)
		}
		if agecrypt.IsEncrypted(data) {
			if ids == nil {
				if ids, err = loadKey(opts, p); err != nil {
					return nil, err
				}
			}
			if data, err = agecrypt.Decrypt(data, ids); err != nil {
				return nil, fmt.Errorf("secrets file %s: cannot decrypt with the given age key: %w", p, err)
			}
		} else {
			info, err := os.Stat(p)
			if err != nil {
				return nil, fmt.Errorf("secrets file: %w", err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				return nil, fmt.Errorf("secrets file %s is accessible by other users (mode %04o); run: chmod 600 %s (or encrypt it with: nxgans secrets encrypt)", p, info.Mode().Perm(), p)
			}
		}
		file, err := parse(data)
		if err != nil {
			return nil, fmt.Errorf("secrets file %s: %w", p, err)
		}
		for k, v := range file {
			s.values[k] = v
		}
	}
	return s, nil
}

// Validate checks that data is a valid plain secrets file.
func Validate(data []byte) error {
	_, err := parse(data)
	return err
}

// parse reads a secrets document into flattened keys.
func parse(data []byte) (map[string]string, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		// yaml errors may quote file content; report only the position.
		return nil, fmt.Errorf("invalid YAML%s", yamlLine(err))
	}
	out := map[string]string{}
	if len(doc.Content) == 0 {
		return out, nil // empty file
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("top level must be a map of keys")
	}
	if err := flatten("", root, out); err != nil {
		return nil, err
	}
	return out, nil
}

func loadKey(opts Options, file string) ([]age.Identity, error) {
	if opts.AgeKeyFile == "" {
		return nil, fmt.Errorf("secrets file %s is age-encrypted but no age key was given (use --age-key, NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)", file)
	}
	return agecrypt.LoadIdentities(opts.AgeKeyFile)
}

func (s *Store) Secret(_ context.Context, key string) (string, error) {
	v, ok := s.values[key]
	if !ok {
		return "", fmt.Errorf("%w: %q", ports.ErrSecretNotFound, key)
	}
	return v, nil
}

// flatten walks a mapping node and keeps every scalar exactly as written
// (yaml would otherwise turn 0123 into 83 or 0x1F into 31).
func flatten(prefix string, node *yaml.Node, out map[string]string) error {
	for i := 0; i+1 < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
			return fmt.Errorf("line %d: keys must be strings", k.Line)
		}
		key := k.Value
		if prefix != "" {
			key = prefix + "." + k.Value
		}
		switch v.Kind {
		case yaml.MappingNode:
			if err := flatten(key, v, out); err != nil {
				return err
			}
			continue
		case yaml.ScalarNode:
		default:
			return fmt.Errorf("key %q (line %d): only strings and nested keys are supported", key, v.Line)
		}
		if _, dup := out[key]; dup {
			return fmt.Errorf("key %q (line %d) is defined twice", key, k.Line)
		}
		if v.Tag == "!!null" {
			out[key] = ""
		} else {
			out[key] = v.Value
		}
	}
	return nil
}

// yamlLine extracts " (line N)" from a yaml error without its quoted content.
func yamlLine(err error) string {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		return ""
	}
	msg := err.Error()
	if i := strings.Index(msg, "line "); i >= 0 {
		j := i + 5
		for j < len(msg) && msg[j] >= '0' && msg[j] <= '9' {
			j++
		}
		return " (" + msg[i:j] + ")"
	}
	return ""
}
