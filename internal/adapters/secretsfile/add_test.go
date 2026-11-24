package secretsfile_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
)

func entry(value string, key ...string) secretsfile.Entry {
	return secretsfile.Entry{Key: key, Value: value}
}

// secretOf loads files with key (may be empty) and returns the value of k.
func secretOf(t *testing.T, ageKey, k string, files ...string) string {
	t.Helper()
	s, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: ageKey}, files...)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Secret(context.Background(), k)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddCreatesAPlainFileWithMode0600(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secrets.yaml")
	n, err := secretsfile.Add(p, []secretsfile.Entry{
		entry("0587", "shop-prod", "shop", "MAIL_PORT"),
		entry("produccion", "shop-staging", "APP_MODE"),
	}, secretsfile.AddOptions{})
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v err=%v", info.Mode().Perm(), err)
	}
	want := "shop-prod:\n  shop:\n    MAIL_PORT: \"0587\"\nshop-staging:\n  APP_MODE: \"produccion\"\n"
	if got := readFile(t, p); got != want {
		t.Fatalf("file =\n%s\nwant\n%s", got, want)
	}
	if v := secretOf(t, "", "shop-prod.shop.MAIL_PORT", p); v != "0587" {
		t.Fatalf("value = %q (kept exactly as written)", v)
	}
}

func TestAddKeepsCommentsAndExistingKeysAndReusesTheServerGroup(t *testing.T) {
	p := write(t, "secrets.yaml", "# team secrets\nshop-prod:\n  db_password: s3cret # rotated in May\n", 0o600)
	n, err := secretsfile.Add(p, []secretsfile.Entry{entry("587", "shop-prod", "MAIL_PORT")}, secretsfile.AddOptions{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	want := "# team secrets\nshop-prod:\n  db_password: s3cret # rotated in May\n  MAIL_PORT: \"587\"\n"
	if got := readFile(t, p); got != want {
		t.Fatalf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestAddWithTheSameValueAlreadyThereChangesNothing(t *testing.T) {
	body := "shop-prod:\n  MAIL_PORT: 587\n"
	p := write(t, "secrets.yaml", body, 0o600)
	n, err := secretsfile.Add(p, []secretsfile.Entry{entry("587", "shop-prod", "MAIL_PORT")}, secretsfile.AddOptions{})
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := readFile(t, p); got != body {
		t.Fatalf("file changed:\n%s", got)
	}
}

func TestAddRefusesAKeyThatHasAnotherValueAndChangesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		body    string
		entries []secretsfile.Entry
		want    string
	}{
		"already in the file": {"shop-prod:\n  MAIL_PORT: old-value-123\n",
			[]secretsfile.Entry{entry("new-value-456", "shop-prod", "MAIL_PORT")},
			`key "shop-prod.MAIL_PORT" already exists with another value; nothing was written`},
		"written with dots in the file": {"shop-prod.MAIL_PORT: old-value-123\n",
			[]secretsfile.Entry{entry("new-value-456", "shop-prod", "MAIL_PORT")},
			`key "shop-prod.MAIL_PORT" already exists with another value; nothing was written`},
		"twice in the entries": {"",
			[]secretsfile.Entry{entry("old-value-123", "shop-prod", "MAIL_PORT"), entry("new-value-456", "shop-prod", "MAIL_PORT")},
			`key "shop-prod.MAIL_PORT" is given twice with different values; nothing was written`},
		"a value where a group is needed": {"shop-prod: old-value-123\n",
			[]secretsfile.Entry{entry("new-value-456", "shop-prod", "MAIL_PORT")},
			`key "shop-prod" holds a value, so it cannot hold "shop-prod.MAIL_PORT"; nothing was written`},
	} {
		t.Run(name, func(t *testing.T) {
			p := write(t, "secrets.yaml", tc.body, 0o600)
			_, err := secretsfile.Add(p, tc.entries, secretsfile.AddOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "value-123") || strings.Contains(err.Error(), "value-456") {
				t.Fatalf("the error shows a value: %v", err)
			}
			if got := readFile(t, p); got != tc.body {
				t.Fatalf("file changed:\n%s", got)
			}
		})
	}
}

func TestAddRefusesAPlainFileReadableByOthers(t *testing.T) {
	p := write(t, "secrets.yaml", "a: b\n", 0o644)
	_, err := secretsfile.Add(p, []secretsfile.Entry{entry("1", "c")}, secretsfile.AddOptions{})
	if err == nil || !strings.Contains(err.Error(), "is accessible by other users") {
		t.Fatalf("err = %v", err)
	}
}

// ageKey creates a private key file and returns it with its public key.
func ageKey(t *testing.T, dir string) (key, recipient string) {
	t.Helper()
	key = filepath.Join(dir, "age.key")
	recipient, err := agecrypt.WriteNewIdentity(key)
	if err != nil {
		t.Fatal(err)
	}
	return key, recipient
}

func TestAddToAnEncryptedFileDecryptsAddsAndEncryptsAgain(t *testing.T) {
	dir := t.TempDir()
	key, recipient := ageKey(t, dir)
	enc, err := agecrypt.Encrypt([]byte("shop-prod:\n  db_password: s3cret\n"), []string{recipient})
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "prod.secrets.yaml.age")
	if err := os.WriteFile(p, enc, 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := secretsfile.Add(p, []secretsfile.Entry{entry("587", "shop-prod", "MAIL_PORT")},
		secretsfile.AddOptions{AgeKeyFile: key, Recipients: []string{recipient}})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	data := readFile(t, p)
	if !agecrypt.IsEncrypted([]byte(data)) || strings.Contains(data, "MAIL_PORT") {
		t.Fatalf("the file is not encrypted any more:\n%s", data)
	}
	if v := secretOf(t, key, "shop-prod.MAIL_PORT", p); v != "587" {
		t.Fatalf("MAIL_PORT = %q", v)
	}
	if v := secretOf(t, key, "shop-prod.db_password", p); v != "s3cret" {
		t.Fatalf("db_password = %q", v)
	}
}

func TestAddCreatesANewEncryptedFile(t *testing.T) {
	dir := t.TempDir()
	key, recipient := ageKey(t, dir)
	p := filepath.Join(dir, "prod.secrets.yaml.age")
	if _, err := secretsfile.Add(p, []secretsfile.Entry{entry("587", "shop-prod", "MAIL_PORT")},
		secretsfile.AddOptions{Recipients: []string{recipient}}); err != nil {
		t.Fatal(err)
	}
	if !agecrypt.IsEncrypted([]byte(readFile(t, p))) {
		t.Fatal("the new .age file is not encrypted")
	}
	if v := secretOf(t, key, "shop-prod.MAIL_PORT", p); v != "587" {
		t.Fatalf("MAIL_PORT = %q", v)
	}
}

func TestAddToAnEncryptedFileNeedsTheKeyAndRecipients(t *testing.T) {
	dir := t.TempDir()
	key, recipient := ageKey(t, dir)
	enc, _ := agecrypt.Encrypt([]byte("a: b\n"), []string{recipient})
	p := filepath.Join(dir, "prod.secrets.yaml.age")
	os.WriteFile(p, enc, 0o644)
	for name, tc := range map[string]struct {
		opts secretsfile.AddOptions
		want string
	}{
		"no key":        {secretsfile.AddOptions{Recipients: []string{recipient}}, "is age-encrypted but no age key was given"},
		"no recipients": {secretsfile.AddOptions{AgeKeyFile: key}, "no recipients to encrypt it again for (create .age-recipients next to it)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := secretsfile.Add(p, []secretsfile.Entry{entry("1", "c")}, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if got := readFile(t, p); got != string(enc) {
				t.Fatal("file changed")
			}
		})
	}
}
