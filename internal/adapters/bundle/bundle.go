// Package bundle encodes what a detached job applies to one host: the
// resources apply would run there, already resolved and rendered (file
// contents and secrets included). A bundle is read only by the runner of the
// same nxgans version that wrote it, so its format is not a contract between
// versions.
package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Format is the layout version of the bundle file.
const Format = 1

// Bundle is the job of one host.
type Bundle struct {
	Version   string        // nxgans version that wrote it; the runner must match
	Host      string        // inventory name of the host
	OS        string        // "linux" or "windows"
	Timeout   time.Duration // the job's time limit; 0 for none
	Resources []ports.Resource
	// Hooks fire from the target when the job ends, already rendered: their
	// URLs may hold tokens, so they travel sealed like the resources.
	Hooks []hooks.Hook
}

// kinds lists every resource the engine can run, as the zero value of its
// type. A kind is named after its type in lower case.
//
// A kind is encoded with encoding/json, which carries exported fields only.
// The unexported fields of the modules are set while a run goes (fired by
// the engine, ownerPath by Plan) or by "nxgans run" (invoked), which a job
// never does; TestNoKindHasAFieldTheBundleDrops fails when a kind gets
// another one.
var kinds = []ports.Resource{
	modules.AppImage{},
	modules.Block{},
	modules.Command{},
	modules.ComposeStack{},
	modules.Container{},
	modules.EnvFile{},
	modules.File{},
	modules.Flatpak{},
	modules.Group{},
	modules.GroupMembership{},
	modules.Package{},
	modules.Repo{},
	modules.RepoKey{},
	modules.Sudoers{},
	modules.Template{},
	modules.User{},
	modules.WinFile{},
	modules.WinPackage{},
	modules.WinTemplate{},
}

// Kinds returns the zero value of every resource type a bundle can carry.
func Kinds() []ports.Resource { return append([]ports.Resource(nil), kinds...) }

func kindOf(t reflect.Type) string { return strings.ToLower(t.Name()) }

var byKind = func() map[string]reflect.Type {
	m := map[string]reflect.Type{}
	for _, r := range kinds {
		t := reflect.TypeOf(r)
		m[kindOf(t)] = t
	}
	return m
}()

type file struct {
	Format    int           `json:"format"`
	Version   string        `json:"version"`
	Host      string        `json:"host"`
	OS        string        `json:"os"`
	Timeout   time.Duration `json:"timeout,omitempty"`
	Resources []entry       `json:"resources"`
	Hooks     []hooks.Hook  `json:"hooks,omitempty"`
}

type entry struct {
	Kind string          `json:"kind"`
	Spec json.RawMessage `json:"spec"`
}

// Encode writes b as JSON. A resource whose type is not a known kind is an
// error: it could not be rebuilt by the runner.
func Encode(b Bundle) ([]byte, error) {
	f := file{Format: Format, Version: b.Version, Host: b.Host, OS: b.OS, Timeout: b.Timeout, Resources: []entry{}, Hooks: b.Hooks}
	for i, r := range b.Resources {
		if r == nil {
			return nil, fmt.Errorf("bundle: resource %d is empty", i+1)
		}
		t := reflect.TypeOf(r)
		if byKind[kindOf(t)] != t {
			return nil, fmt.Errorf("bundle: resource %d (%s): %s cannot be sent to a job", i+1, r.ID(), t)
		}
		spec, err := json.Marshal(r)
		if err != nil {
			return nil, fmt.Errorf("bundle: resource %d (%s): %w", i+1, r.ID(), err)
		}
		f.Resources = append(f.Resources, entry{Kind: kindOf(t), Spec: spec})
	}
	return json.Marshal(f)
}

// Decode reads a bundle written by Encode. It refuses a bundle of another
// nxgans version than version, an unknown kind and an unknown field.
func Decode(data []byte, version string) (Bundle, error) {
	var f file
	if err := strict(data, &f); err != nil {
		return Bundle{}, fmt.Errorf("bundle: %w", err)
	}
	if f.Format != Format {
		return Bundle{}, fmt.Errorf("bundle: format %d is not supported (want %d)", f.Format, Format)
	}
	if f.Version != version {
		return Bundle{}, fmt.Errorf("bundle was made by nxgans %s, this is nxgans %s", f.Version, version)
	}
	b := Bundle{Version: f.Version, Host: f.Host, OS: f.OS, Timeout: f.Timeout, Hooks: f.Hooks}
	for i, e := range f.Resources {
		t, ok := byKind[e.Kind]
		if !ok {
			return Bundle{}, fmt.Errorf("bundle: resource %d: unknown kind %q", i+1, e.Kind)
		}
		v := reflect.New(t)
		if err := strict(e.Spec, v.Interface()); err != nil {
			return Bundle{}, fmt.Errorf("bundle: resource %d (%s): %w", i+1, e.Kind, err)
		}
		b.Resources = append(b.Resources, v.Elem().Interface().(ports.Resource))
	}
	return b, nil
}

// strict decodes exactly one JSON value into v, refusing unknown fields and
// anything after the value.
func strict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}
