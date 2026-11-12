package agecrypt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
)

func keyFile(t *testing.T, mode os.FileMode) (path, recipient string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "age.key")
	recipient, err := agecrypt.WriteNewIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(path, mode)
	return path, recipient
}

func TestEncryptDecryptRoundTripIsArmored(t *testing.T) {
	key, recipient := keyFile(t, 0o600)
	ids, err := agecrypt.LoadIdentities(key)
	if err != nil {
		t.Fatal(err)
	}

	enc, err := agecrypt.Encrypt([]byte("db:\n  password: s3cret\n"), []string{recipient})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(enc), "-----BEGIN AGE ENCRYPTED FILE-----") || strings.Contains(string(enc), "s3cret") {
		t.Fatalf("expected armored ciphertext, got %q", enc)
	}
	if !agecrypt.IsEncrypted(enc) || agecrypt.IsEncrypted([]byte("db: x\n")) {
		t.Fatal("IsEncrypted misdetects")
	}
	plain, err := agecrypt.Decrypt(enc, ids)
	if err != nil || string(plain) != "db:\n  password: s3cret\n" {
		t.Fatalf("got %q err=%v", plain, err)
	}
}

func TestDecryptWithWrongKeyFails(t *testing.T) {
	_, recipient := keyFile(t, 0o600)
	other, _ := keyFile(t, 0o600)
	ids, _ := agecrypt.LoadIdentities(other)
	enc, _ := agecrypt.Encrypt([]byte("x"), []string{recipient})
	if _, err := agecrypt.Decrypt(enc, ids); err == nil {
		t.Fatal("expected decryption failure with another key")
	}
}

func TestMultipleRecipientsCanEachDecrypt(t *testing.T) {
	k1, r1 := keyFile(t, 0o600)
	k2, r2 := keyFile(t, 0o600)
	enc, _ := agecrypt.Encrypt([]byte("shared"), []string{r1, r2})
	for _, k := range []string{k1, k2} {
		ids, _ := agecrypt.LoadIdentities(k)
		if plain, err := agecrypt.Decrypt(enc, ids); err != nil || string(plain) != "shared" {
			t.Fatalf("%s: got %q err=%v", k, plain, err)
		}
	}
}

func TestIdentityReadableByOthersIsRefused(t *testing.T) {
	key, _ := keyFile(t, 0o644)
	if _, err := agecrypt.LoadIdentities(key); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("got %v", err)
	}
}

func TestNewIdentityFileIsPrivateAndNotOverwritten(t *testing.T) {
	key, recipient := keyFile(t, 0o600)
	info, _ := os.Stat(key)
	if info.Mode().Perm() != 0o600 || !strings.HasPrefix(recipient, "age1") {
		t.Fatalf("mode=%o recipient=%q", info.Mode().Perm(), recipient)
	}
	if _, err := agecrypt.WriteNewIdentity(key); err == nil {
		t.Fatal("must not overwrite an existing key")
	}
}

func TestInvalidRecipientIsRejected(t *testing.T) {
	if _, err := agecrypt.Encrypt([]byte("x"), []string{"not-a-key"}); err == nil {
		t.Fatal("expected invalid recipient error")
	}
	if _, err := agecrypt.Encrypt([]byte("x"), nil); err == nil {
		t.Fatal("expected error with no recipients")
	}
}

func TestArmoredFileWithBOMIsDetected(t *testing.T) {
	_, recipient := keyFile(t, 0o600)
	enc, _ := agecrypt.Encrypt([]byte("x"), []string{recipient})
	if !agecrypt.IsEncrypted(append([]byte("\xEF\xBB\xBF"), enc...)) {
		t.Fatal("BOM-prefixed armored file must be detected as encrypted")
	}
}
