package secretsfile_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

func write(t *testing.T, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNestedKeysAreFlattenedWithDots(t *testing.T) {
	p := write(t, "s.yaml", "db:\n  password: s3cret\n  port: 5432\napp_key: abc\n", 0o600)
	s, err := secretsfile.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"db.password": "s3cret", "db.port": "5432", "app_key": "abc"} {
		if got, err := s.Secret(context.Background(), key); err != nil || got != want {
			t.Fatalf("%s: got %q err=%v", key, got, err)
		}
	}
}

func TestLaterFilesOverrideEarlierOnes(t *testing.T) {
	base := write(t, "base.yaml", "db:\n  password: base\n  user: app\n", 0o600)
	prod := write(t, "prod.yaml", "db:\n  password: prod\n", 0o600)
	s, err := secretsfile.Load(base, prod)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := s.Secret(context.Background(), "db.password")
	user, _ := s.Secret(context.Background(), "db.user")
	if pw != "prod" || user != "app" {
		t.Fatalf("got password=%q user=%q", pw, user)
	}
}

func TestMissingKeyReturnsErrSecretNotFound(t *testing.T) {
	s, _ := secretsfile.Load(write(t, "s.yaml", "a: b\n", 0o600))
	_, err := s.Secret(context.Background(), "nope")
	if !errors.Is(err, ports.ErrSecretNotFound) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("got %v", err)
	}
}

func TestFileReadableByOthersIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604} {
		_, err := secretsfile.Load(write(t, "s.yaml", "a: b\n", mode))
		if err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("mode %o: expected refusal, got %v", mode, err)
		}
	}
}

func TestListsAreRejected(t *testing.T) {
	_, err := secretsfile.Load(write(t, "s.yaml", "keys: [a, b]\n", 0o600))
	if err == nil || !strings.Contains(err.Error(), "keys") {
		t.Fatalf("expected list rejection, got %v", err)
	}
}

func TestNoFilesGivesEmptyStore(t *testing.T) {
	s, err := secretsfile.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Secret(context.Background(), "x"); !errors.Is(err, ports.ErrSecretNotFound) {
		t.Fatalf("got %v", err)
	}
}
