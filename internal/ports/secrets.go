package ports

import (
	"context"
	"errors"
)

// ErrSecretNotFound is returned (wrapped) when a key does not exist.
var ErrSecretNotFound = errors.New("secret not found")

// Secrets resolves secret values by key (e.g. "db.password"). Today the only
// adapter reads local files; others (Vault, encrypted files) can be added
// without touching templates or modules.
type Secrets interface {
	Secret(ctx context.Context, key string) (string, error)
}
