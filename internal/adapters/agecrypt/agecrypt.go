// Package agecrypt encrypts and decrypts secrets files with age
// (https://age-encryption.org), using ASCII armor so encrypted files are
// friendly to git.
package agecrypt

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

const (
	armorHeader  = "-----BEGIN AGE ENCRYPTED FILE-----"
	binaryHeader = "age-encryption.org/v1"
)

var utf8BOM = []byte("\xEF\xBB\xBF")

// IsEncrypted reports whether data is an age file (armored or binary).
func IsEncrypted(data []byte) bool {
	return bytes.HasPrefix(armorPrefix(data), []byte(armorHeader)) || bytes.HasPrefix(data, []byte(binaryHeader))
}

// armorPrefix drops a UTF-8 BOM and leading whitespace that editors may add.
func armorPrefix(data []byte) []byte {
	return bytes.TrimLeft(bytes.TrimPrefix(data, utf8BOM), " \t\r\n")
}

// WriteNewIdentity creates a new private key file (mode 0600) and returns its
// public key (the recipient to encrypt for). It never overwrites a file.
func WriteNewIdentity(path string) (string, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create age key: %w", err)
	}
	defer f.Close()
	if _, err := fmt.Fprintf(f, "# public key: %s\n%s\n", id.Recipient(), id); err != nil {
		return "", err
	}
	return id.Recipient().String(), f.Close()
}

// LoadIdentities reads private keys from path. Like ssh, it refuses a key
// file that other users can access.
func LoadIdentities(path string) ([]age.Identity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("age key: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("age key %s is accessible by other users (mode %04o); run: chmod 600 %s", path, info.Mode().Perm(), path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("age key: %w", err)
	}
	defer f.Close()
	ids, err := age.ParseIdentities(f)
	if err != nil {
		return nil, fmt.Errorf("age key %s: %w", path, err)
	}
	return ids, nil
}

// Encrypt encrypts plaintext for every recipient ("age1..." public keys).
func Encrypt(plaintext []byte, recipients []string) ([]byte, error) {
	if len(recipients) == 0 {
		return nil, errors.New("at least one recipient (age1... public key) is required")
	}
	rs, err := age.ParseRecipients(strings.NewReader(strings.Join(recipients, "\n")))
	if err != nil {
		return nil, fmt.Errorf("invalid recipient: %w", err)
	}
	var buf bytes.Buffer
	aw := armor.NewWriter(&buf)
	w, err := age.Encrypt(aw, rs...)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(plaintext); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if err := aw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decrypt decrypts an armored or binary age file with any of ids.
func Decrypt(ciphertext []byte, ids []age.Identity) ([]byte, error) {
	var src io.Reader = bytes.NewReader(ciphertext)
	if trimmed := armorPrefix(ciphertext); bytes.HasPrefix(trimmed, []byte(armorHeader)) {
		src = armor.NewReader(bytes.NewReader(trimmed))
	}
	r, err := age.Decrypt(src, ids...)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}
