// Package templating renders local templates with variables and secrets.
package templating

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Host is the inventory host a template is rendered for.
type Host struct {
	Name    string
	Address string
	Vars    map[string]string // inventory vars (defaults, then groups, then the host's own)
	Groups  []string          // inventory groups of the host
	OS      string            // "linux" or "windows"
	// ContainerRuntime is the CLI that runs containers: docker, podman or nerdctl.
	ContainerRuntime string
	// ComposeProvider is the compose tool podman compose runs (podman hosts
	// only). Templates cannot see it; it goes to the compose stacks.
	ComposeProvider string
	// PodmanUser runs containers and compose stacks under this user's
	// rootless Podman (podman hosts only). Templates cannot see it.
	PodmanUser string
	// stateFile is the state file that holds what is rendered, for
	// projectSecret. Templates cannot see it.
	stateFile string
}

// WithStateFile returns h for rendering something held by the state file at
// path: projectSecret takes the project from its name.
func (h Host) WithStateFile(path string) Host {
	h.stateFile = path
	return h
}

var projectName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// project is the base name, without extension, of the state file.
func (h Host) project() (string, error) {
	if h.stateFile == "" {
		return "", errors.New("projectSecret can only be used in a state file and its templates")
	}
	base := filepath.Base(h.stateFile)
	p := strings.TrimSuffix(base, filepath.Ext(base))
	if !projectName.MatchString(p) {
		return "", fmt.Errorf("projectSecret: the name of %s cannot be a project (letters, digits, _ and - only, plus the extension)", h.stateFile)
	}
	return p, nil
}

// Data is what a template sees: {{ .Vars.name }} (template vars) and
// {{ .Host.Name }}, {{ .Host.Address }}, {{ .Host.Vars.name }} (inventory).
type Data struct {
	Vars map[string]string
	Host hostView
}

// hostView is the Host a template sees: the inventory fields only, so
// printing {{ .Host }} gives what it always gave.
type hostView struct {
	Name             string
	Address          string
	Vars             hostVars // every variable, plus the dotted ones as nested maps
	Groups           []string
	OS               string
	ContainerRuntime string
}

// hostVars holds the host variables a template sees: strings, and the
// nested maps of the dotted names. A missing name read with index is "", as
// it was when the variables were a map of strings.
type hostVars map[string]any

// viewVars returns vars with each dotted name (hola.como.si) also stored as
// nested maps, so {{ .Host.Vars.hola.como.si }} reads it. The dotted name
// stays too, for {{ index .Host.Vars "hola.como.si" }}. A plain value is
// never replaced by a map: with db and db.host, .Host.Vars.db stays the value.
func viewVars(vars map[string]string) hostVars {
	out := make(hostVars, len(vars))
	for k, v := range vars {
		out[k] = v
	}
	// Shorter names first, so a value always wins over a deeper name below it
	// (a.b over a.b.c), whatever the map order.
	keys := slices.SortedFunc(maps.Keys(vars), func(a, b string) int {
		if d := strings.Count(a, ".") - strings.Count(b, "."); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for _, k := range keys {
		v := vars[k]
		parts := strings.Split(k, ".")
		if len(parts) < 2 || slices.Contains(parts, "") {
			continue
		}
		m := out
		for _, p := range parts[:len(parts)-1] {
			child, ok := m[p].(hostVars)
			if !ok {
				if _, taken := m[p]; taken {
					m = nil // a plain value is in the way
					break
				}
				child = hostVars{}
				m[p] = child
			}
			m = child
		}
		if m == nil {
			continue
		}
		if _, taken := m[parts[len(parts)-1]]; !taken {
			m[parts[len(parts)-1]] = v
		}
	}
	return out
}

// Render executes src (Go text/template syntax). Available functions:
//
//	{{ secret "db.password" }}  value from the secrets store
//	{{ hostSecret "KEY" }}  same as secret "<host name>.KEY"
//	{{ projectSecret "KEY" }}  same as secret "<host name>.<project>.KEY",
//	                           the project being the name of the state file
//	                           (see Host.WithStateFile) without extension
//	{{ has .Host.Groups "web" }}  whether a list contains a value
//
// A missing variable or secret fails the render instead of producing an
// empty value.
func Render(ctx context.Context, name string, src []byte, vars map[string]string, host Host, secrets ports.Secrets) ([]byte, error) {
	tpl, err := parse(ctx, name, src, host, secrets)
	if err != nil {
		return nil, err
	}
	if vars == nil {
		vars = map[string]string{}
	}
	if host.Vars == nil {
		host.Vars = map[string]string{}
	}
	view := hostView{Name: host.Name, Address: host.Address, Vars: viewVars(host.Vars), Groups: host.Groups, OS: host.OS, ContainerRuntime: host.ContainerRuntime}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, Data{Vars: vars, Host: view}); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// index is the builtin index, except that a name missing from the host
// variables gives "" instead of no value, so {{ index .Host.Vars "x" }} and
// eq (index .Host.Vars "x") "" keep working now that the variables are not
// all strings.
func index(item reflect.Value, indexes ...reflect.Value) (reflect.Value, error) {
	item = indirect(item)
	if !item.IsValid() {
		return reflect.Value{}, errors.New("index of untyped nil")
	}
	for _, i := range indexes {
		i = indirect(i)
		if item.Kind() == reflect.Pointer && item.IsNil() {
			return reflect.Value{}, errors.New("index of nil pointer")
		}
		item = reflect.Indirect(item)
		switch item.Kind() {
		case reflect.Array, reflect.Slice, reflect.String:
			var x int64
			switch {
			case i.CanInt():
				x = i.Int()
			case i.CanUint() && i.Uint() <= math.MaxInt64:
				x = int64(i.Uint())
			case !i.IsValid():
				return reflect.Value{}, errors.New("cannot index slice/array with nil")
			default:
				return reflect.Value{}, fmt.Errorf("cannot index slice/array with type %s", i.Type())
			}
			if x < 0 || x >= int64(item.Len()) {
				return reflect.Value{}, fmt.Errorf("index out of range: %d", x)
			}
			item = item.Index(int(x))
		case reflect.Map:
			key := item.Type().Key()
			if i.IsValid() && (i.CanInt() || i.CanUint()) && (reflect.Zero(key).CanInt() || reflect.Zero(key).CanUint()) {
				i = i.Convert(key) // like the builtin, 1 indexes a map[int64]
			}
			if !i.IsValid() || !i.Type().AssignableTo(key) {
				return reflect.Value{}, fmt.Errorf("value has type %v; should be %s", typeOf(i), key)
			}
			switch x := item.MapIndex(i); {
			case x.IsValid():
				item = indirect(x)
			case item.Type() == reflect.TypeFor[hostVars]():
				item = reflect.ValueOf("")
			default:
				item = reflect.Zero(item.Type().Elem())
			}
		default:
			return reflect.Value{}, fmt.Errorf("can't index item of type %s", item.Type())
		}
	}
	return item, nil
}

// indirect returns the value inside an interface, or no value for a nil one.
func indirect(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Interface {
		if v.IsNil() {
			return reflect.Value{}
		}
		return v.Elem()
	}
	return v
}

func typeOf(v reflect.Value) any {
	if !v.IsValid() {
		return "nil"
	}
	return v.Type()
}

// Check parses src without rendering it, so a syntax error is reported
// before any host is known.
func Check(name string, src []byte) error {
	_, err := parse(context.Background(), name, src, Host{}, nil)
	return err
}

func parse(ctx context.Context, name string, src []byte, host Host, secrets ports.Secrets) (*template.Template, error) {
	secret := func(key string) (string, error) {
		if secrets == nil {
			return "", errors.New("template uses secrets but no secrets file was given (use --secrets)")
		}
		return secrets.Secret(ctx, key)
	}
	funcs := template.FuncMap{
		"secret": secret,
		"hostSecret": func(key string) (string, error) {
			return secret(host.Name + "." + key)
		},
		"projectSecret": func(key string) (string, error) {
			p, err := host.project()
			if err != nil {
				return "", err
			}
			return secret(host.Name + "." + p + "." + key)
		},
		"index": index,
		"has": func(list []string, v string) bool {
			for _, x := range list {
				if x == v {
					return true
				}
			}
			return false
		},
	}
	tpl, err := template.New(name).Option("missingkey=error").Funcs(funcs).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return tpl, nil
}
