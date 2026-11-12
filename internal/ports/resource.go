package ports

import (
	"context"

	"github.com/NexuraGrid/nxgans/internal/domain"
)

// Resource is one unit of desired state (a user, a group, a file...).
// Plan inspects the host through the transport and returns the changes needed
// to reach the desired state. It must not modify the host. An empty result
// means the resource is already in the desired state.
type Resource interface {
	ID() string
	Plan(ctx context.Context, t Transport) ([]domain.Change, error)
}
