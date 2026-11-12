package secretsfile_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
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

func TestValuesAreKeptExactlyAsWritten(t *testing.T) {
	p := write(t, "s.yaml", "pin: 0123\noct: 0640\nhex: 0x1F\nexp: 1e6\nbig: 123456789012345678901234\nf: 0.10\nund: 1_000\nts: 2024-01-01\nyes: yes\nempty:\n", 0o600)
	s, err := secretsfile.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"pin": "0123", "oct": "0640", "hex": "0x1F", "exp": "1e6", "big": "123456789012345678901234",
		"f": "0.10", "und": "1_000", "ts": "2024-01-01", "yes": "yes", "empty": ""}
	for k, v := range want {
		if got, err := s.Secret(context.Background(), k); err != nil || got != v {
			t.Fatalf("%s: got %q err=%v, want %q", k, got, err, v)
		}
	}
}

func TestNonStringKeysAndDottedCollisionsAreRejected(t *testing.T) {
	for name, body := range map[string]string{
		"int key":   "nested:\n  1: a\n",
		"collision": "db.password: a\ndb:\n  password: b\n",
	} {
		if _, err := secretsfile.Load(write(t, "s.yaml", body, 0o600)); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

func TestMalformedFileDoesNotEchoValues(t *testing.T) {
	_, err := secretsfile.Load(write(t, "s.yaml", "hunter2-very-secret\n", 0o600))
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("got %v", err)
	}
}

func encryptedFile(t *testing.T, body string) (file, key string) {
	t.Helper()
	dir := t.TempDir()
	key = filepath.Join(dir, "age.key")
	recipient, err := agecrypt.WriteNewIdentity(key)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := agecrypt.Encrypt([]byte(body), []string{recipient})
	if err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(dir, "prod.secrets.yaml.age")
	os.WriteFile(file, enc, 0o644) // encrypted files are committed: no permission rule
	return file, key
}

func TestEncryptedFileIsDecryptedAndLayeredWithPlainFiles(t *testing.T) {
	enc, key := encryptedFile(t, "db:\n  password: \"0123 #enc\"\n")
	plain := write(t, "local.secrets.yaml", "db:\n  password: local\n  user: app\n", 0o600)

	s, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: key}, plain, enc)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := s.Secret(context.Background(), "db.password")
	user, _ := s.Secret(context.Background(), "db.user")
	if pw != "0123 #enc" || user != "app" {
		t.Fatalf("password=%q user=%q", pw, user)
	}
}

func TestEncryptedFileWithoutKeyExplainsWhereToPutIt(t *testing.T) {
	enc, _ := encryptedFile(t, "a: b\n")
	_, err := secretsfile.LoadWith(secretsfile.Options{}, enc)
	if err == nil || !strings.Contains(err.Error(), "--age-key") || !strings.Contains(err.Error(), "NXGANS_AGE_KEY_FILE") {
		t.Fatalf("got %v", err)
	}
}

func TestEncryptedFileWithWrongKeyFails(t *testing.T) {
	enc, _ := encryptedFile(t, "a: b\n")
	_, otherKey := encryptedFile(t, "x: y\n")
	_, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: otherKey}, enc)
	if err == nil || !strings.Contains(err.Error(), "decrypt") {
		t.Fatalf("got %v", err)
	}
}

func TestPlainFilesDoNotNeedAKey(t *testing.T) {
	plain := write(t, "s.yaml", "a: b\n", 0o600)
	if _, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: "/does/not/exist"}, plain); err != nil {
		t.Fatalf("key must only be loaded for encrypted files: %v", err)
	}
}
