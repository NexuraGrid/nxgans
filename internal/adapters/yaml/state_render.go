package yaml

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// errSecretOutsideEnv explains why {{ secret }} is refused in most fields:
// env values travel to the host as a 0600 file, every other value can end up
// in a command line, in plan output or in a resource ID.
var errSecretOutsideEnv = errors.New("secrets are only allowed in env values (other fields are shown in plan and commands)")

type deniedSecrets struct{}

func (deniedSecrets) Secret(context.Context, string) (string, error) { return "", errSecretOutsideEnv }

// renderStateValues renders, in place, every string value of the state that
// contains "{{" with the inventory host (Go text/template, like templates).
// Map keys are never rendered. Secrets are only available in env values.
// Without render (CheckState) the values are only parsed, so a syntax error
// is still reported before any host is known.
func renderStateValues(path string, f *stateFile, host templating.Host, secrets ports.Secrets, render bool) error {
	r := valueRenderer{host: host.WithStateFile(path), secrets: secrets, render: render, origins: f.origins}
	if err := r.walk(reflect.ValueOf(f).Elem(), "", false); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

type valueRenderer struct {
	host    templating.Host // with the state file that holds the value
	secrets ports.Secrets
	render  bool
	origins map[string][]string // see stateFile.origins
}

func (r valueRenderer) walk(v reflect.Value, field string, env bool) error {
	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			name := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			child := name
			if field != "" {
				child = field + "." + name
			}
			if err := r.walk(v.Field(i), child, secretField(field, name)); err != nil {
				return err
			}
		}
	case reflect.Slice:
		origins := r.origins[field] // only sections have origins
		for i := 0; i < v.Len(); i++ {
			entry := r
			if i < len(origins) {
				entry.host = r.host.WithStateFile(origins[i])
			}
			if err := entry.walk(v.Index(i), fmt.Sprintf("%s[%d]", field, i), false); err != nil {
				return err
			}
		}
	case reflect.Map:
		if v.Type().Elem().Kind() != reflect.String {
			return nil
		}
		keys := make([]string, 0, v.Len())
		for _, k := range v.MapKeys() {
			keys = append(keys, k.String())
		}
		sort.Strings(keys) // deterministic first error
		for _, k := range keys {
			key := reflect.ValueOf(k)
			out, err := r.value(v.MapIndex(key).String(), field+"."+k, env)
			if err != nil {
				return err
			}
			v.SetMapIndex(key, reflect.ValueOf(out))
		}
	case reflect.String:
		render := r.value
		if blockContentField(field) {
			render = func(s, field string, _ bool) (string, error) { return r.blockContent(s, field) }
		}
		out, err := render(v.String(), field, false)
		if err != nil {
			return err
		}
		v.SetString(out)
	}
	return nil
}

// secretField reports whether the map field name of the entry at field may
// use secrets: container and compose env, and the values env_files sets
// (never shown; written to a file that already holds such values).
func secretField(field, name string) bool {
	return name == "env" && envWithSecrets(field) || name == "set" && strings.HasPrefix(field, "env_files[")
}

// envWithSecrets reports whether the env of the entry at field (for example
// "containers[0]") may use secrets: only container and compose env values
// reach the host as a 0600 file.
func envWithSecrets(field string) bool {
	return strings.HasPrefix(field, "containers[") || strings.HasPrefix(field, "compose[")
}

func (r valueRenderer) value(s, field string, env bool) (string, error) {
	if !strings.Contains(s, "{{") {
		return s, nil
	}
	if !r.render {
		return s, templating.Check(field, []byte(s))
	}
	secrets := r.secrets
	if !env {
		secrets = deniedSecrets{}
	}
	out, err := templating.Render(context.Background(), field, []byte(s), nil, r.host, secrets)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
