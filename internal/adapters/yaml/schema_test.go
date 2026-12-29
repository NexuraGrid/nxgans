package yaml

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

type jsonSchema struct {
	Properties map[string]*jsonSchema `json:"properties"`
	Items      *jsonSchema            `json:"items"`
	Additional json.RawMessage        `json:"additionalProperties"`
	AnyOf      []*jsonSchema          `json:"anyOf"`
}

// The schemas editors use must list exactly the fields the loader accepts.
func TestSchemasMatchTheLoader(t *testing.T) {
	for file, typ := range map[string]reflect.Type{
		"inventory.schema.json": reflect.TypeOf(inventoryFile{}),
		"state.schema.json":     reflect.TypeOf(stateFile{}),
	} {
		data, err := os.ReadFile("../../../schema/" + file)
		if err != nil {
			t.Fatal(err)
		}
		var s jsonSchema
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		matchSchema(t, file, typ, &s)
	}
}

func matchSchema(t *testing.T, at string, typ reflect.Type, s *jsonSchema) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if len(s.AnyOf) > 0 {
		s = s.AnyOf[0]
	}
	switch typ.Kind() {
	case reflect.Slice:
		if s.Items == nil {
			t.Errorf("%s: want an array", at)
			return
		}
		matchSchema(t, at+"[]", typ.Elem(), s.Items)
	case reflect.Map:
		var value jsonSchema
		if err := json.Unmarshal(s.Additional, &value); err != nil {
			t.Errorf("%s: want a map", at)
			return
		}
		matchSchema(t, at+".*", typ.Elem(), &value)
	case reflect.Struct:
		fields := map[string]reflect.Type{}
		yamlFields(typ, fields)
		var want, got []string
		for name := range fields {
			want = append(want, name)
		}
		for name := range s.Properties {
			got = append(got, name)
		}
		sort.Strings(want)
		sort.Strings(got)
		if !slices.Equal(want, got) {
			t.Errorf("%s: loader has %v, schema has %v", at, want, got)
			return
		}
		for name, ft := range fields {
			matchSchema(t, at+"."+name, ft, s.Properties[name])
		}
	}
}

func yamlFields(typ reflect.Type, out map[string]reflect.Type) {
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		switch {
		case opts == "inline":
			yamlFields(f.Type, out)
		case name != "" && name != "-":
			out[name] = f.Type
		}
	}
}
