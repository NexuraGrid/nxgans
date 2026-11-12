// Package templating renders local templates with variables and secrets.
package templating

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"text/template"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Data is what a template sees: {{ .Vars.name }}.
type Data struct {
	Vars map[string]string
}

// Render executes src (Go text/template syntax). Available functions:
//
//	{{ secret "db.password" }}  value from the secrets store
//
// A missing variable or secret fails the render instead of producing an
// empty value.
func Render(ctx context.Context, name string, src []byte, vars map[string]string, secrets ports.Secrets) ([]byte, error) {
	funcs := template.FuncMap{
		"secret": func(key string) (string, error) {
			if secrets == nil {
				return "", errors.New("template uses secrets but no secrets file was given (use --secrets)")
			}
			return secrets.Secret(ctx, key)
		},
	}
	tpl, err := template.New(name).Option("missingkey=error").Funcs(funcs).Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	if vars == nil {
		vars = map[string]string{}
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, Data{Vars: vars}); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}
