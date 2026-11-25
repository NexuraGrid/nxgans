// Package templating renders local templates with variables and secrets.
package templating

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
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
	Vars             map[string]string
	Groups           []string
	OS               string
	ContainerRuntime string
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
	view := hostView{Name: host.Name, Address: host.Address, Vars: host.Vars, Groups: host.Groups, OS: host.OS, ContainerRuntime: host.ContainerRuntime}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, Data{Vars: vars, Host: view}); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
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
