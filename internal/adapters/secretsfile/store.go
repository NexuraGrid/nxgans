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
		var doc yaml.Node
		if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
			// yaml errors may quote file content; report only the position.
			return nil, fmt.Errorf("secrets file %s: invalid YAML%s", p, yamlLine(err))
		}
		if len(doc.Content) == 0 {
			continue // empty file
		}
		root := doc.Content[0]
		if root.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("secrets file %s: top level must be a map of keys", p)
		}
		file := map[string]string{}
		if err := flatten("", root, file); err != nil {
			return nil, fmt.Errorf("secrets file %s: %w", p, err)
		}
		for k, v := range file {
			s.values[k] = v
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
