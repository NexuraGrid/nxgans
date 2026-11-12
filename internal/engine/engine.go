// Package engine reconciles a list of resources against one host.
package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Plan computes the pending changes of every resource without modifying the host.
func Plan(ctx context.Context, host string, t ports.Transport, resources []ports.Resource) domain.HostReport {
	rep := domain.HostReport{Host: host}
	for _, r := range resources {
		changes, err := r.Plan(ctx, t)
		rep.Resources = append(rep.Resources, domain.ResourceReport{Resource: r.ID(), Changes: changes, Err: err})
	}
	return rep
}

// Apply plans and applies each resource in order. Each resource is planned
// right before it is applied, so it sees the effects of the previous ones
// (e.g. a group created earlier in the run). A failing resource is reported
// and the run continues with the next one.
func Apply(ctx context.Context, host string, t ports.Transport, resources []ports.Resource) domain.HostReport {
	rep := domain.HostReport{Host: host}
	for _, r := range resources {
		rr := domain.ResourceReport{Resource: r.ID()}
		rr.Changes, rr.Err = r.Plan(ctx, t)
		if rr.Err == nil && len(rr.Changes) > 0 {
			rr.Err = applyChanges(ctx, t, rr.Changes)
			rr.Applied = rr.Err == nil
		}
		rep.Resources = append(rep.Resources, rr)
	}
	return rep
}

func applyChanges(ctx context.Context, t ports.Transport, changes []domain.Change) error {
	for _, c := range changes {
		for _, cmd := range c.Commands {
			out, err := t.Run(ctx, cmd)
			if err != nil {
				return fmt.Errorf("%s: %w", c.Summary, err)
			}
			if out.ExitCode != 0 {
				return fmt.Errorf("%s: command exited %d: %s", c.Summary, out.ExitCode, strings.TrimSpace(out.Stderr))
			}
		}
	}
	return nil
}
