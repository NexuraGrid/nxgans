package bundle_test

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// fill sets every exported field of v to a non-zero value, so a field the
// bundle loses in a round trip shows up.
func fill(v reflect.Value, seed int) {
	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i), seed+i+1)
			}
		}
	case reflect.String:
		v.SetString("v" + strings.Repeat("x", seed%5+1))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(seed) + 0.5)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			fill(v.Index(i), seed+i+1)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(seed + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(seed + 1))
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 2, 2)
		fill(s.Index(0), seed+1)
		fill(s.Index(1), seed+2)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k, seed+1)
		fill(e, seed+2)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), seed+1)
		v.Set(p)
	}
}

func TestEveryResourceKindSurvivesARoundTrip(t *testing.T) {
	var resources []ports.Resource
	for _, r := range bundle.Kinds() {
		v := reflect.New(reflect.TypeOf(r)).Elem()
		fill(v, 0)
		resources = append(resources, v.Interface().(ports.Resource))
	}
	b := bundle.Bundle{Version: "v1.6.0", Host: "web1", OS: "linux", Resources: resources}

	data, err := bundle.Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := bundle.Decode(data, "v1.6.0")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, b) {
		for i := range b.Resources {
			if i >= len(got.Resources) || !reflect.DeepEqual(got.Resources[i], b.Resources[i]) {
				t.Fatalf("resource %T lost data:\n got %#v\nwant %#v", b.Resources[i], got.Resources[i], b.Resources[i])
			}
		}
		t.Fatalf("got %#v, want %#v", got, b)
	}
}

func TestDurationFieldsKeepTheirValue(t *testing.T) {
	b := bundle.Bundle{Version: "v1", Host: "h", OS: "linux", Resources: []ports.Resource{modules.ComposeStack{Name: "app", Timeout: 90 * time.Second}}}
	data, err := bundle.Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := bundle.Decode(data, "v1")
	if err != nil || got.Resources[0].(modules.ComposeStack).Timeout != 90*time.Second {
		t.Fatalf("got %#v, %v", got, err)
	}
}

// Every type of the modules package that is a resource (it has an ID method)
// must be known to the bundle, or a state using it could not be detached.
func TestEveryModuleResourceIsAKind(t *testing.T) {
	paths, err := filepath.Glob("../../modules/*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var want []string
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != "ID" {
				continue
			}
			if id, ok := fn.Recv.List[0].Type.(*ast.Ident); ok && ast.IsExported(id.Name) {
				want = append(want, id.Name)
			}
		}
	}
	var have []string
	for _, r := range bundle.Kinds() {
		have = append(have, reflect.TypeOf(r).Name())
	}
	slices.Sort(want)
	slices.Sort(have)
	if !slices.Equal(want, have) {
		t.Fatalf("kinds %v, modules resources %v", have, want)
	}
}

func TestDecodeRefusesAnotherVersion(t *testing.T) {
	data, err := bundle.Encode(bundle.Bundle{Version: "v1.5.0", Host: "web1", OS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = bundle.Decode(data, "v1.6.0")
	if err == nil || err.Error() != "bundle was made by nxgans v1.5.0, this is nxgans v1.6.0" {
		t.Fatalf("err = %v", err)
	}
}

func TestDecodeRefusesAnUnknownKind(t *testing.T) {
	data := []byte(`{"format":1,"version":"v1","host":"h","os":"linux","resources":[{"kind":"teleport","spec":{}}]}`)
	_, err := bundle.Decode(data, "v1")
	if err == nil || err.Error() != `bundle: resource 1: unknown kind "teleport"` {
		t.Fatalf("err = %v", err)
	}
}

func TestDecodeRefusesAnUnknownField(t *testing.T) {
	data := []byte(`{"format":1,"version":"v1","host":"h","os":"linux","resources":[{"kind":"group","spec":{"Name":"g","Colour":"red"}}]}`)
	_, err := bundle.Decode(data, "v1")
	if err == nil || !strings.Contains(err.Error(), "bundle: resource 1 (group):") || !strings.Contains(err.Error(), "Colour") {
		t.Fatalf("err = %v", err)
	}
}

func TestEncodeRefusesAnEmptyResource(t *testing.T) {
	_, err := bundle.Encode(bundle.Bundle{Version: "v1", Resources: []ports.Resource{modules.Group{Name: "g"}, nil}})
	if err == nil || err.Error() != "bundle: resource 2 is empty" {
		t.Fatalf("err = %v", err)
	}
}

func TestDecodeRefusesDataAfterTheBundle(t *testing.T) {
	data, err := bundle.Encode(bundle.Bundle{Version: "v1", Host: "h", OS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = bundle.Decode(append(data, []byte(` {"format":1}`)...), "v1")
	if err == nil || err.Error() != "bundle: unexpected data after the JSON value" {
		t.Fatalf("err = %v", err)
	}
}

func TestDecodeRefusesDataAfterAResourceSpec(t *testing.T) {
	data := []byte(`{"format":1,"version":"v1","host":"h","os":"linux","resources":[{"kind":"group","spec":{"Name":"g"} }]}`)
	if _, err := bundle.Decode(data, "v1"); err != nil {
		t.Fatalf("spaces after a spec are fine: %v", err)
	}
	spec := []byte(`{"Name":"g"}{"Name":"h"}`)
	_, err := bundle.Decode([]byte(`{"format":1,"version":"v1","host":"h","os":"linux","resources":[{"kind":"group","spec":`+string(spec)+`}]}`), "v1")
	if err == nil {
		t.Fatal("two specs in one entry were accepted")
	}
}

// encoding/json drops unexported fields and fields tagged "-": every one of
// them must be a field only a run sets, never part of the desired state.
func TestNoKindHasAFieldTheBundleDrops(t *testing.T) {
	runtimeOnly := map[string]bool{"Command.fired": true, "Command.invoked": true, "Repo.ownerPath": true}
	var check func(owner string, t reflect.Type)
	check = func(owner string, t reflect.Type) {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			check(owner, t.Elem())
			return
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.Complex64, reflect.Complex128:
			panic(owner + ": field of kind " + t.Kind().String() + " cannot be encoded")
		case reflect.Struct:
		default:
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name := t.Name() + "." + f.Name
			if !f.IsExported() || f.Tag.Get("json") == "-" {
				if !runtimeOnly[name] {
					panic(name + " would be lost by the bundle")
				}
				continue
			}
			check(name, f.Type)
		}
	}
	for _, r := range bundle.Kinds() {
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Error(p)
				}
			}()
			check(reflect.TypeOf(r).Name(), reflect.TypeOf(r))
		}()
	}
}

func TestDecodeRefusesAnotherFormat(t *testing.T) {
	_, err := bundle.Decode([]byte(`{"format":2,"version":"v1"}`), "v1")
	if err == nil || err.Error() != "bundle: format 2 is not supported (want 1)" {
		t.Fatalf("err = %v", err)
	}
}

type fakeResource struct{}

func (fakeResource) ID() string { return "fake[x]" }
func (fakeResource) Plan(context.Context, ports.Transport) ([]domain.Change, error) {
	return nil, nil
}

func TestEncodeRefusesAResourceItDoesNotKnow(t *testing.T) {
	_, err := bundle.Encode(bundle.Bundle{Version: "v1", Resources: []ports.Resource{fakeResource{}}})
	if err == nil || err.Error() != "bundle: resource 1 (fake[x]): bundle_test.fakeResource cannot be sent to a job" {
		t.Fatalf("err = %v", err)
	}
}

func TestEncodeKeepsResourceOrder(t *testing.T) {
	b := bundle.Bundle{Version: "v1", Host: "h", OS: "linux", Resources: []ports.Resource{
		modules.Group{Name: "b"}, modules.User{Name: "a"}, modules.Group{Name: "a"},
	}}
	data, err := bundle.Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"kind":"group"`)) {
		t.Fatalf("kinds are not named: %s", data)
	}
	got, err := bundle.Decode(data, "v1")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range got.Resources {
		ids = append(ids, r.ID())
	}
	if strings.Join(ids, " ") != "group[b] user[a] group[a]" {
		t.Fatalf("order %v", ids)
	}
}

func TestSealedBundleOpensOnlyWithItsKey(t *testing.T) {
	b := bundle.Bundle{Version: "v1", Host: "web1", OS: "linux", Resources: []ports.Resource{
		modules.EnvFile{Path: "/srv/app/.env", Set: map[string]string{"DB_PASSWORD": "hunter2-secret"}},
	}}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hunter2-secret")) || bytes.Contains(sealed, []byte("DB_PASSWORD")) {
		t.Fatal("the sealed bundle shows its content")
	}
	if !strings.HasPrefix(key, "AGE-SECRET-KEY-1") {
		t.Fatalf("key %q", key)
	}
	got, err := bundle.Open(sealed, key, "v1")
	if err != nil || !reflect.DeepEqual(got, b) {
		t.Fatalf("got %#v, %v", got, err)
	}
	_, other, err := bundle.Seal(b)
	if err != nil {
		t.Fatal(err)
	}
	if other == key {
		t.Fatal("two jobs got the same key")
	}
	if _, err := bundle.Open(sealed, other, "v1"); err == nil || !strings.HasPrefix(err.Error(), "bundle: cannot decrypt: ") {
		t.Fatalf("opened with another key: %v", err)
	}
}

func TestOpenRefusesAnInvalidKey(t *testing.T) {
	sealed, _, err := bundle.Seal(bundle.Bundle{Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = bundle.Open(sealed, "not-a-key", "v1")
	if err == nil || err.Error() != "bundle: invalid key" {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenRefusesAPlainBundle(t *testing.T) {
	plain, err := bundle.Encode(bundle.Bundle{Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := bundle.Seal(bundle.Bundle{Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Open(plain, key, "v1"); err == nil || !strings.HasPrefix(err.Error(), "bundle: cannot decrypt: ") {
		t.Fatalf("a plain bundle was accepted: %v", err)
	}
}

func TestOpenChecksTheVersionInsideTheSeal(t *testing.T) {
	sealed, key, err := bundle.Seal(bundle.Bundle{Version: "v1.5.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Open(sealed, key, "v1.6.0"); err == nil || err.Error() != "bundle was made by nxgans v1.5.0, this is nxgans v1.6.0" {
		t.Fatalf("err = %v", err)
	}
}
