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

// Host is the inventory host a template is rendered for.
type Host struct {
	Name    string
	Address string
	Vars    map[string]string // inventory vars (defaults, then groups, then the host's own)
	Groups  []string          // inventory groups of the host
	OS      string            // "linux" or "windows"
	// ContainerRuntime is the CLI that runs containers: docker, podman or nerdctl.
	ContainerRuntime string
}

// Data is what a template sees: {{ .Vars.name }} (template vars) and
// {{ .Host.Name }}, {{ .Host.Address }}, {{ .Host.Vars.name }} (inventory).
type Data struct {
	Vars map[string]string
	Host Host
}

// Render executes src (Go text/template syntax). Available functions:
//
//	{{ secret "db.password" }}  value from the secrets store
//	{{ has .Host.Groups "web" }}  whether a list contains a value
//
// A missing variable or secret fails the render instead of producing an
// empty value.
func Render(ctx context.Context, name string, src []byte, vars map[string]string, host Host, secrets ports.Secrets) ([]byte, error) {
	tpl, err := parse(ctx, name, src, secrets)
	if err != nil {
		return nil, err
	}
	if vars == nil {
		vars = map[string]string{}
	}
	if host.Vars == nil {
		host.Vars = map[string]string{}
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, Data{Vars: vars, Host: host}); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// Check parses src without rendering it, so a syntax error is reported
// before any host is known.
func Check(name string, src []byte) error {
	_, err := parse(context.Background(), name, src, nil)
	return err
}

func parse(ctx context.Context, name string, src []byte, secrets ports.Secrets) (*template.Template, error) {
	funcs := template.FuncMap{
		"secret": func(key string) (string, error) {
			if secrets == nil {
				return "", errors.New("template uses secrets but no secrets file was given (use --secrets)")
			}
			return secrets.Secret(ctx, key)
		},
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
