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

// Noted is a resource whose plan also gives notes: things worth knowing that
// are not changes, like variables of a file that nxgans does not manage. The
// engine calls PlanNotes instead of Plan when a resource has it.
type Noted interface {
	PlanNotes(ctx context.Context, t Transport) ([]domain.Change, []string, error)
}

// Triggered is a resource that reacts to other resources of the same run
// (commands with on_change). Before planning it, the engine passes the IDs
// of its Triggers that changed: with pending changes in plan, applied in
// apply.
type Triggered interface {
	Resource
	Triggers() []string
	Fired(ids []string) Resource
}
