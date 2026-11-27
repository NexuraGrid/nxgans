package bundle

import (
	"errors"
	"fmt"

	"filippo.io/age"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
)

// SealedFile is the name of the sealed bundle inside a job directory. Only
// the sealed bundle is ever written to the target's disk; its key is kept
// apart (see the jobkey adapter).
const SealedFile = "bundle.age"

// Seal encodes b and encrypts it to a new age key made for this bundle
// only. It returns the sealed bundle and that key ("AGE-SECRET-KEY-1...").
func Seal(b Bundle) (sealed []byte, key string, err error) {
	plain, err := Encode(b)
	if err != nil {
		return nil, "", err
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, "", fmt.Errorf("bundle: create the job key: %w", err)
	}
	sealed, err = agecrypt.Encrypt(plain, []string{id.Recipient().String()})
	if err != nil {
		return nil, "", fmt.Errorf("bundle: encrypt: %w", err)
	}
	return sealed, id.String(), nil
}

// Open decrypts a bundle sealed by Seal with its key and decodes it, with
// the checks of Decode.
func Open(sealed []byte, key string, version string) (Bundle, error) {
	id, err := age.ParseX25519Identity(key)
	if err != nil {
		return Bundle{}, errors.New("bundle: invalid key")
	}
	plain, err := agecrypt.Decrypt(sealed, []age.Identity{id})
	if err != nil {
		return Bundle{}, fmt.Errorf("bundle: cannot decrypt: %w", err)
	}
	return Decode(plain, version)
}
