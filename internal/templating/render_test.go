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
	out, err := templating.Render(context.Background(), "app.env.tmpl", []byte(src), map[string]string{"env": "prod"}, mapSecrets{"db.password": "pa$s #1"})
	if err != nil || string(out) != "APP_ENV=prod\nDB_PASSWORD=pa$s #1\n" {
		t.Fatalf("got %q err=%v", out, err)
	}
}

func TestRenderMissingVarFails(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte("{{ .Vars.nope }}"), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderMissingSecretFailsWithKey(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte(`{{ secret "db.password" }}`), nil, mapSecrets{})
	if err == nil || !strings.Contains(err.Error(), "db.password") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderSecretWithoutSecretsFilesExplainsFlag(t *testing.T) {
	_, err := templating.Render(context.Background(), "t", []byte(`{{ secret "k" }}`), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "--secrets") {
		t.Fatalf("got %v", err)
	}
}

func TestRenderSyntaxErrorNamesTemplate(t *testing.T) {
	_, err := templating.Render(context.Background(), "app.env.tmpl", []byte("{{ .Vars.x "), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "app.env.tmpl") {
		t.Fatalf("got %v", err)
	}
}
