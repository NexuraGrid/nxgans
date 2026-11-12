// Package secretsfile implements ports.Secrets from local YAML files.
package secretsfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Store holds flattened secrets: nested keys are joined with dots.
type Store struct {
	values map[string]string
}

var _ ports.Secrets = (*Store)(nil)

// Load reads the files in order; a key in a later file overrides the same key
// in an earlier one (e.g. base.secrets.yaml then prod.secrets.yaml). Files
// readable by group or others are refused, like ssh does with private keys.
func Load(paths ...string) (*Store, error) {
	s := &Store{values: map[string]string{}}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("secrets file: %w", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("secrets file %s is accessible by other users (mode %04o); run: chmod 600 %s", p, info.Mode().Perm(), p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("secrets file: %w", err)
		}
		var tree map[string]any
		if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&tree); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("secrets file %s: %w", p, err)
		}
		if err := flatten("", tree, s.values); err != nil {
			return nil, fmt.Errorf("secrets file %s: %w", p, err)
		}
	}
	return s, nil
}

func (s *Store) Secret(_ context.Context, key string) (string, error) {
	v, ok := s.values[key]
	if !ok {
		return "", fmt.Errorf("%w: %q", ports.ErrSecretNotFound, key)
	}
	return v, nil
}

func flatten(prefix string, tree map[string]any, out map[string]string) error {
	for k, v := range tree {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch val := v.(type) {
		case map[string]any:
			if err := flatten(key, val, out); err != nil {
				return err
			}
		case []any:
			return fmt.Errorf("key %q: lists are not supported, use a string or nested keys", key)
		case nil:
			out[key] = ""
		default:
			out[key] = fmt.Sprint(val)
		}
	}
	return nil
}
