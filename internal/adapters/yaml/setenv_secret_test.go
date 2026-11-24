package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func blockState(content string) string {
	return "blocks:\n  - path: /var/www/site/.htaccess\n    name: app\n    content: |\n" + indent(content)
}

func winBlockState(content string) string {
	return "blocks:\n  - path: 'C:\\app\\.htaccess'\n    name: app\n    content: |\n" + indent(content)
}

func indent(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		b.WriteString("      " + l + "\n")
	}
	return b.String()
}

func loadBlock(t *testing.T, body string, secrets mapSecrets, host templating.Host) (modules.Block, error) {
	t.Helper()
	res, err := nxyaml.LoadState(write(t, body), secrets, host)
	if err != nil {
		return modules.Block{}, err
	}
	for _, r := range res {
		if b, ok := r.(modules.Block); ok {
			return b, nil
		}
	}
	t.Fatal("no block loaded")
	return modules.Block{}, nil
}

func TestBlockSecretInSetEnvValue(t *testing.T) {
	content := "RewriteEngine On\n" +
		"RewriteRule ^api/(.*)$ index.php [L]\n" +
		"SetEnv APP_MODE {{ secret (printf \"%s.APP_MODE\" .Host.Name) }}\n" +
		"  SetEnv DB_PASSWORD   {{ secret \"prod.db.password\" }}  \n"
	secrets := mapSecrets{"prod.APP_MODE": "produccion", "prod.db.password": "s3cr3t!"}
	b, err := loadBlock(t, blockState(content), secrets, templating.Host{Name: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	want := "RewriteEngine On\n" +
		"RewriteRule ^api/(.*)$ index.php [L]\n" +
		"SetEnv APP_MODE produccion\n" +
		"  SetEnv DB_PASSWORD   s3cr3t!  \n"
	if b.Content != want {
		t.Fatalf("content:\n%q\nwant:\n%q", b.Content, want)
	}
}

func TestBlockSecretInSetEnvValueOnWindows(t *testing.T) {
	content := "SetEnv APP_MODE {{ secret \"k\" }}\n"
	b, err := loadBlock(t, winBlockState(content), mapSecrets{"k": "pruebas"}, templating.Host{OS: nxyaml.OSWindows})
	if err != nil {
		t.Fatal(err)
	}
	if b.Content != "SetEnv APP_MODE pruebas\n" {
		t.Fatalf("content: %q", b.Content)
	}
}

func TestBlockSecretValueIsQuotedWhenNeeded(t *testing.T) {
	cases := map[string]string{
		"two words":        `SetEnv X "two words"`,
		"":                 `SetEnv X ""`,
		`'quoted'`:         `SetEnv X "'quoted'"`,
		`a"b`:              `SetEnv X a"b`,
		"{{ .Host.Name }}": `SetEnv X "{{ .Host.Name }}"`, // a value is never rendered again
	}
	for value, want := range cases {
		b, err := loadBlock(t, blockState("SetEnv X {{ secret \"k\" }}\n"), mapSecrets{"k": value}, templating.Host{Name: "h"})
		if err != nil {
			t.Errorf("%q: %v", value, err)
			continue
		}
		if b.Content != want+"\n" {
			t.Errorf("%q: content %q, want %q", value, b.Content, want+"\n")
		}
	}
}

func TestBlockSecretOutsideSetEnvValueIsRefused(t *testing.T) {
	const value = "VALUE-THAT-MUST-NOT-LEAK"
	cases := []string{
		"{{ secret \"k\" }}\n",
		"RewriteRule ^{{ secret \"k\" }}$ index.php [L]\n",
		"SetEnv {{ secret \"k\" }} produccion\n",
		"SetEnv X pre{{ secret \"k\" }}\n",
		"SetEnv X {{ secret \"k\" }}post\n",
		"SetEnv X {{ secret \"k\" }} {{ secret \"k\" }}\n",
		"SetEnv X {{ secret \"k\" | printf \"%q\" }}\n",
		"SetEnv X {{ printf \"%.3s\" (secret \"k\") }}\n",
		"SetEnv X {{ if eq (secret \"k\") \"x\" }}y{{ end }}\n",
		"SetEnv X {{ secret \"k\" }} # comment\n",
		"SetEnvIf X {{ secret \"k\" }}\n",
		"# SetEnv X {{ secret \"k\" }}\n",
		"{{ $x := secret \"k\" }}SetEnv A {{ $x }}\nSetEnv B {{ slice $x 1 }}\n",
		"{{ $x := secret \"k\" }}SetEnv A {{ $x }}\nSetEnv B {{ $x }}\n",
		"SetEnv A {{ html (secret \"k\") }}\n",
		"SetEnv A {{- secret \"k\" -}}\n",
		"SetEnv A {{ secret \"k\" }}{{ secret \"j\" }}\n",
	}
	for _, content := range cases {
		_, err := loadBlock(t, blockState(content), mapSecrets{"k": value}, templating.Host{})
		if err == nil || !strings.Contains(err.Error(), "blocks[0].content: a secret can only be the whole value of a SetEnv line") {
			t.Errorf("%q: got err=%v", content, err)
			continue
		}
		if strings.Contains(err.Error(), value) {
			t.Errorf("%q: the error shows the value: %v", content, err)
		}
	}
}

func TestBlockSecretValueThatCannotBeWrittenIsRefused(t *testing.T) {
	cases := map[string]string{
		"line\nbreak": "the value of secret k has a line break or a control character",
		"tab\there":   "the value of secret k has a line break or a control character",
		"nul\x00":     "the value of secret k has a line break or a control character",
		`two "words"`: `the value of secret k needs quotes (it has a space or starts with a quote) and has "`,
		`"starts`:     `the value of secret k needs quotes (it has a space or starts with a quote) and has "`,
		`abc\`:        `the value of secret k has \, which Apache reads as an escape or as a line continuation`,
		`a\\b`:        `the value of secret k has \, which Apache reads as an escape or as a line continuation`,
		`two words\`:  `the value of secret k has \, which Apache reads as an escape or as a line continuation`,
	}
	for value, want := range cases {
		_, err := loadBlock(t, blockState("SetEnv X {{ secret \"k\" }}\n"), mapSecrets{"k": value}, templating.Host{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got err=%v", value, err)
			continue
		}
		if strings.Contains(err.Error(), value) {
			t.Errorf("%q: the error shows the value: %v", value, err)
		}
	}
}

func TestBlockSecretsStayRefusedInOtherBlockFields(t *testing.T) {
	body := "blocks:\n  - {path: '/a/{{ secret \"k\" }}', name: n, content: \"SetEnv X 1\\n\"}\n"
	_, err := nxyaml.LoadState(write(t, body), mapSecrets{"k": "v"}, templating.Host{})
	if err == nil || !strings.Contains(err.Error(), "secrets are only allowed in env values") {
		t.Fatalf("got err=%v", err)
	}
}

func TestBlockWithoutSecretsIsRenderedAsBefore(t *testing.T) {
	content := "# {{ .Host.Name }}\n{{ if eq .Host.Name \"prod\" }}SetEnv APP_MODE produccion\n{{ end }}RewriteEngine On\n"
	b, err := loadBlock(t, blockState(content), nil, templating.Host{Name: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Content != "# prod\nSetEnv APP_MODE produccion\nRewriteEngine On\n" {
		t.Fatalf("content: %q", b.Content)
	}
}

func TestCheckStateAcceptsSecretInSetEnvValue(t *testing.T) {
	if err := nxyaml.CheckState(write(t, blockState("SetEnv X {{ secret \"k\" }}\n"))); err != nil {
		t.Fatal(err)
	}
}

func TestBlockSecretWithoutSecretsFile(t *testing.T) {
	_, err := nxyaml.LoadState(write(t, blockState("SetEnv X {{ secret \"k\" }}\n")), nil, templating.Host{})
	if err == nil || !strings.Contains(err.Error(), "no secrets file was given (use --secrets)") {
		t.Fatalf("got err=%v", err)
	}
}
