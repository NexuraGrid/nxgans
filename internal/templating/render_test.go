package templating_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

type mapSecrets map[string]string

func (m mapSecrets) Secret(_ context.Context, k string) (string, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return "", ports.ErrSecretNotFound
}

func TestRenderVarsAndSecrets(t *testing.T) {
	src := "APP_ENV={{ .Vars.env }}\nDB_PASSWORD={{ secret \"db.password\" }}\n"
	out, err := templating.Render(context.Background(), "app.env.tmpl", []byte(src), map[string]string{"env": "prod"}, templating.Host{}, mapSecrets{"db.password": "pa$s #1"})
	if err != nil || string(out) != "APP_ENV=prod\nDB_PASSWORD=pa$s #1\n" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderMissingVarFails(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte("{{ .Vars.nope }}"), nil, templating.Host{}, nil)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderMissingSecretFailsWithKey(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte(`{{ secret "db.password" }}`), nil, templating.Host{}, mapSecrets{})
	if err == nil || !strings.Contains(err.Error(), "db.password") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderSecretWithoutSecretsFilesExplainsFlag(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte(`{{ secret "k" }}`), nil, templating.Host{}, nil)
	if err == nil || !strings.Contains(err.Error(), "--secrets") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderSyntaxErrorNamesTemplate(t *testing.T) {
	_, err := templating.Render(context.Background(), "app.env.tmpl", []byte("{{ .Vars.x "), nil, templating.Host{}, nil)
	if err == nil || !strings.Contains(err.Error(), "app.env.tmpl") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderHostFields(t *testing.T) {
	host := templating.Host{Name: "web1", Address: "10.0.0.5", Vars: map[string]string{"server_name": "web1.example.com"}}
	src := "{{ .Host.Name }} {{ .Host.Address }} {{ .Host.Vars.server_name }} {{ .Vars.env }}"
	out, err := templating.Render(context.Background(), "t", []byte(src), map[string]string{"env": "prod"}, host, nil)
	if err != nil || string(out) != "web1 10.0.0.5 web1.example.com prod" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderMissingHostVarFailsNamingIt(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte("{{ .Host.Vars.server_name }}"), nil, templating.Host{Name: "web2"}, nil)
	if err == nil || !strings.Contains(err.Error(), "server_name") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderHostGroups(t *testing.T) {
	host := templating.Host{Name: "web1", Groups: []string{"web", "us"}}
	src := `{{ range .Host.Groups }}{{ . }};{{ end }}{{ if has .Host.Groups "web" }}is-web{{ end }}`
	out, err := templating.Render(context.Background(), "t", []byte(src), nil, host, nil)
	if err != nil || string(out) != "web;us;is-web" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderHostOS(t *testing.T) {
	out, err := templating.Render(context.Background(), "t", []byte("{{ .Host.OS }}"), nil, templating.Host{Name: "web1", OS: "linux"}, nil)
	if err != nil || string(out) != "linux" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderReadsDottedHostVarsAsPaths(t *testing.T) {
	host := templating.Host{Vars: map[string]string{"hola.como.estas.si": "Aqui hay un valor", "db.host": "db1", "domain": "d"}}
	for src, want := range map[string]string{
		"{{ .Host.Vars.hola.como.estas.si }}":              "Aqui hay un valor",
		`{{ index .Host.Vars "hola.como.estas.si" }}`:      "Aqui hay un valor",
		"{{ .Host.Vars.db.host }}:{{ .Host.Vars.domain }}": "db1:d",
		`{{ if eq .Host.Vars.domain "d" }}yes{{ end }}`:    "yes",
	} {
		out, err := templating.Render(context.Background(), "t", []byte(src), nil, host, nil)
		if err != nil || string(out) != want {
			t.Fatalf("%s: got %q err=%v, want %q", src, out, err, want)
		}
	}
	if _, err := templating.Render(context.Background(), "t", []byte("{{ .Host.Vars.hola.nope }}"), nil, host, nil); err == nil {
		t.Fatal("a missing nested variable must fail")
	}
}

func TestRenderKeepsValueWhenDottedVarClashes(t *testing.T) {
	host := templating.Host{Vars: map[string]string{"db": "x", "db.host": "db1"}}
	out, err := templating.Render(context.Background(), "t", []byte(`{{ .Host.Vars.db }} {{ index .Host.Vars "db.host" }}`), nil, host, nil)
	if err != nil || string(out) != "x db1" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderShorterDottedVarWinsWhateverTheOrder(t *testing.T) {
	host := templating.Host{Vars: map[string]string{"a.b": "short", "a.b.c": "deep", "a.x": "y"}}
	for range 20 { // map order is random: the result must not depend on it
		out, err := templating.Render(context.Background(), "t", []byte(`{{ .Host.Vars.a.b }} {{ .Host.Vars.a.x }} {{ index .Host.Vars "a.b.c" }}`), nil, host, nil)
		if err != nil || string(out) != "short y deep" {
			t.Fatalf("got %q err=%v", out, err)
		}
	}
}

func TestRenderIndexOfMissingHostVarIsEmpty(t *testing.T) {
	host := templating.Host{Vars: map[string]string{"db.host": "db1"}, Groups: []string{"web", "eu"}}
	for src, want := range map[string]string{
		`[{{ index .Host.Vars "optional" }}]`:                                 "[]",
		`{{ if eq (index .Host.Vars "optional") "" }}empty{{ end }}`:          "empty",
		`[{{ index .Host.Vars.db "nope" }}]`:                                  "[]",
		`{{ index .Host.Vars.db "host" }} {{ index .Host.Vars "db" "host" }}`: "db1 db1",
		`[{{ index .Vars "optional" }}] {{ index .Host.Groups 1 }}`:           "[] eu",
	} {
		out, err := templating.Render(context.Background(), "t", []byte(src), nil, host, nil)
		if err != nil || string(out) != want {
			t.Fatalf("%s: got %q err=%v, want %q", src, out, err, want)
		}
	}
	for _, src := range []string{`{{ index .Host.Groups 5 }}`, `{{ index .Host.Vars.db.host "x" }}`} {
		if _, err := templating.Render(context.Background(), "t", []byte(src), nil, host, nil); err == nil {
			t.Fatalf("%s: want an error", src)
		}
	}
}
