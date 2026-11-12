package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func runSecrets(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), append([]string{"secrets"}, args...), &out, &errOut, nil)
	return code, out.String(), errOut.String()
}

func TestSecretsKeygenEncryptDecryptRoundTrip(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "keys", "age.key")
	plain := filepath.Join(dir, "prod.secrets.yaml")
	enc := filepath.Join(dir, "prod.secrets.yaml.age")
	os.WriteFile(plain, []byte("db:\n  password: \"0123 #x\"\n"), 0o600)

	code, recipient, _ := runSecrets(t, "keygen", "-o", key)
	recipient = strings.TrimSpace(recipient)
	if code != 0 || !strings.HasPrefix(recipient, "age1") {
		t.Fatalf("keygen code=%d out=%q", code, recipient)
	}
	if info, _ := os.Stat(key); info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %o", info.Mode().Perm())
	}

	if code, _, errOut := runSecrets(t, "encrypt", "-r", recipient, "-o", enc, plain); code != 0 {
		t.Fatalf("encrypt code=%d err=%s", code, errOut)
	}
	data, _ := os.ReadFile(enc)
	if !strings.HasPrefix(string(data), "-----BEGIN AGE ENCRYPTED FILE-----") || strings.Contains(string(data), "0123") {
		t.Fatalf("not encrypted: %s", data)
	}

	code, out, errOut := runSecrets(t, "decrypt", "--age-key", key, enc)
	if code != 0 || out != "db:\n  password: \"0123 #x\"\n" {
		t.Fatalf("decrypt code=%d out=%q err=%s", code, out, errOut)
	}
}

func TestSecretsEncryptWithRecipientsFile(t *testing.T) {
	dir := t.TempDir()
	k1, k2 := filepath.Join(dir, "a.key"), filepath.Join(dir, "b.key")
	_, r1, _ := runSecrets(t, "keygen", "-o", k1)
	_, r2, _ := runSecrets(t, "keygen", "-o", k2)
	recipients := filepath.Join(dir, ".age-recipients")
	os.WriteFile(recipients, []byte("# team\n"+r1+r2), 0o644)
	plain := filepath.Join(dir, "s.yaml")
	os.WriteFile(plain, []byte("a: b\n"), 0o600)
	enc := filepath.Join(dir, "s.yaml.age")

	if code, _, errOut := runSecrets(t, "encrypt", "-R", recipients, "-o", enc, plain); code != 0 {
		t.Fatalf("encrypt err=%s", errOut)
	}
	for _, k := range []string{k1, k2} {
		if code, out, _ := runSecrets(t, "decrypt", "--age-key", k, enc); code != 0 || out != "a: b\n" {
			t.Fatalf("%s: code=%d out=%q", k, code, out)
		}
	}
}

func TestSecretsEncryptRejectsInvalidSecretsYAML(t *testing.T) {
	dir := t.TempDir()
	_, r, _ := runSecrets(t, "keygen", "-o", filepath.Join(dir, "k"))
	plain := filepath.Join(dir, "s.yaml")
	os.WriteFile(plain, []byte("keys: [a, b]\n"), 0o600)
	enc := filepath.Join(dir, "s.yaml.age")

	code, _, errOut := runSecrets(t, "encrypt", "-r", strings.TrimSpace(r), "-o", enc, plain)

	if code != 1 || !strings.Contains(errOut, "keys") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
	if _, err := os.Stat(enc); err == nil {
		t.Fatal("no output must be written for invalid input")
	}
}

func TestSecretsKeygenRefusesToOverwrite(t *testing.T) {
	key := filepath.Join(t.TempDir(), "age.key")
	runSecrets(t, "keygen", "-o", key)
	if code, _, _ := runSecrets(t, "keygen", "-o", key); code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
}

func TestSecretsDecryptWithWrongKeyFails(t *testing.T) {
	dir := t.TempDir()
	_, r, _ := runSecrets(t, "keygen", "-o", filepath.Join(dir, "a"))
	runSecrets(t, "keygen", "-o", filepath.Join(dir, "b"))
	plain := filepath.Join(dir, "s.yaml")
	os.WriteFile(plain, []byte("a: b\n"), 0o600)
	runSecrets(t, "encrypt", "-r", strings.TrimSpace(r), "-o", filepath.Join(dir, "s.age"), plain)

	if code, out, _ := runSecrets(t, "decrypt", "--age-key", filepath.Join(dir, "b"), filepath.Join(dir, "s.age")); code != 1 || out != "" {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestSecretsUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"rotate"}, {"encrypt", "x"}, {"decrypt"}} {
		if code, _, _ := runSecrets(t, args...); code != 2 {
			t.Fatalf("%v: want exit 2, got %d", args, code)
		}
	}
	_ = porttest.NewFake
}

func TestSecretsDecryptPlainFileDoesNotEchoIt(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "k")
	runSecrets(t, "keygen", "-o", key)
	plain := filepath.Join(dir, "s.yaml")
	os.WriteFile(plain, []byte("password: hunter2\n"), 0o600)

	code, _, errOut := runSecrets(t, "decrypt", "--age-key", key, plain)

	if code != 1 || strings.Contains(errOut, "hunter2") || !strings.Contains(errOut, "not an age-encrypted file") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestSecretsEncryptRefusesToOverwriteItsInput(t *testing.T) {
	dir := t.TempDir()
	_, r, _ := runSecrets(t, "keygen", "-o", filepath.Join(dir, "k"))
	plain := filepath.Join(dir, "s.yaml")
	os.WriteFile(plain, []byte("a: b\n"), 0o600)

	code, _, _ := runSecrets(t, "encrypt", "-r", strings.TrimSpace(r), "-o", plain, plain)

	data, _ := os.ReadFile(plain)
	if code != 2 || string(data) != "a: b\n" {
		t.Fatalf("code=%d content=%q", code, data)
	}
}
