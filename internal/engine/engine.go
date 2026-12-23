// Package engine reconciles a list of resources against one host.
package engine

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Plan computes the pending changes of every resource without modifying the host.
func Plan(ctx context.Context, host string, t ports.Transport, resources []ports.Resource) domain.HostReport {
	return PlanNotify(ctx, host, t, resources, nil)
}

// PlanNotify is Plan that also passes each resource report to notify, when
// not nil, as soon as that resource is done.
func PlanNotify(ctx context.Context, host string, t ports.Transport, resources []ports.Resource, notify func(domain.ResourceReport)) domain.HostReport {
	rep := domain.HostReport{Host: host}
	changed := map[string]bool{}
	batches := newObserver(resources)
	var together map[int]domain.ResourceReport
	for i, r := range resources {
		if _, ok := r.(ports.Together); ok && together == nil {
			together = planTogether(ctx, t, resources)
		}
		rr, ok := together[i]
		if !ok {
			rr = planReport(ctx, t, fire(batches.at(ctx, t, i), changed))
		}
		changed[rr.Resource] = rr.Err == nil && len(rr.Changes) > 0
		rep.Resources = append(rep.Resources, rr)
		if notify != nil {
			notify(rr)
		}
	}
	return rep
}

// Apply plans and applies each resource in order. Each resource is planned
// right before it is applied, so it sees the effects of the previous ones
// (e.g. a group created earlier in the run); what ports.Batched resources read
// ahead is dropped after every change. A failing resource is reported
// and the run continues with the next one.
func Apply(ctx context.Context, host string, t ports.Transport, resources []ports.Resource) domain.HostReport {
	return ApplyNotify(ctx, host, t, resources, nil)
}

// ApplyNotify is Apply that also passes each resource report to notify, when
// not nil, as soon as that resource is done.
func ApplyNotify(ctx context.Context, host string, t ports.Transport, resources []ports.Resource, notify func(domain.ResourceReport)) domain.HostReport {
	rep := domain.HostReport{Host: host}
	changed := map[string]bool{}
	batches := newObserver(resources)
	for i := range resources {
		r := fire(batches.at(ctx, t, i), changed)
		rr := planReport(ctx, t, r)
		if rr.Err == nil && len(rr.Changes) > 0 {
			rr.Err = applyChanges(ctx, t, rr.Changes)
			rr.Applied = rr.Err == nil
			batches.forget() // also after a failure: part of it may have run
		}
		changed[r.ID()] = rr.Applied
		rep.Resources = append(rep.Resources, rr)
		if notify != nil {
			notify(rr)
		}
	}
	return rep
}

func planReport(ctx context.Context, t ports.Transport, r ports.Resource) domain.ResourceReport {
	rr := domain.ResourceReport{Resource: r.ID()}
	rr.Changes, rr.Notes, rr.Err = plan(ctx, t, r)
	return rr
}

// plan plans r, with its notes when it has them (see ports.Noted).
func plan(ctx context.Context, t ports.Transport, r ports.Resource) ([]domain.Change, []string, error) {
	if n, ok := r.(ports.Noted); ok {
		return n.PlanNotes(ctx, t)
	}
	changes, err := r.Plan(ctx, t)
	return changes, nil, err
}

// fire tells a Triggered resource which of its triggers changed earlier in
// the run; other resources are returned as they are.
func fire(r ports.Resource, changed map[string]bool) ports.Resource {
	tr, ok := r.(ports.Triggered)
	if !ok {
		return r
	}
	var ids []string
	for _, id := range tr.Triggers() {
		if changed[id] {
			ids = append(ids, id)
		}
	}
	return tr.Fired(ids)
}

// upload writes u atomically: a temporary file next to the target, created
// with a restrictive umask, then renamed into place. With u.User the whole
// write runs as that user, so a path it controls cannot redirect it.
func upload(ctx context.Context, t ports.Transport, u domain.Upload) error {
	if u.Command != "" {
		return runUpload(ctx, t, u.Command, u.Content)
	}
	tmp := q(u.Path + ".nxgans-tmp")
	cmd := fmt.Sprintf("umask 077 && mkdir -p -- %s && cat > %s && chmod %04o -- %s && mv -f -- %s %s",
		q(path.Dir(u.Path)), tmp, u.Mode, tmp, tmp, q(u.Path))
	if u.User != "" {
		// Directories the user creates get the usual 0755, so a group given
		// to the file can reach it; only the file itself is restricted.
		cmd = fmt.Sprintf("(umask 022 && mkdir -p -- %s) && umask 077 && cat > %s && chmod %04o -- %s && mv -f -- %s %s",
			q(path.Dir(u.Path)), tmp, u.Mode, tmp, tmp, q(u.Path))
		cmd = "runuser -u " + q(u.User) + " -- sh -c " + q(cmd)
	}
	return runUpload(ctx, t, cmd, u.Content)
}

// runUpload runs the write command with the content on stdin.
func runUpload(ctx context.Context, t ports.Transport, cmd string, content []byte) error {
	out, err := t.RunInput(ctx, cmd, content)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func applyChanges(ctx context.Context, t ports.Transport, changes []domain.Change) error {
	for _, c := range changes {
		for _, u := range c.Uploads {
			if err := upload(ctx, t, u); err != nil {
				return fmt.Errorf("%s: upload %s: %w", c.Summary, u.Path, err)
			}
		}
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
