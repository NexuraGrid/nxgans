// Package engine reconciles a list of resources against one host.
package engine

import (
	"context"
	"fmt"
	"path"
	"reflect"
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
	report := func(rr domain.ResourceReport) {
		changed[rr.Resource] = rr.Applied
		rep.Resources = append(rep.Resources, rr)
		if notify != nil {
			notify(rr)
		}
	}
	// After a joined command failed, its resources are applied one by one, up
	// to alone; tried keeps the changes it was meant to make.
	alone, tried := 0, map[int][]domain.Change{}
	for i := 0; i < len(resources); i++ {
		rr := planReport(ctx, t, fire(batches.at(ctx, t, i), changed))
		if i >= alone && mergeable(rr) {
			group := mergeGroup(ctx, t, resources, batches, changed, i, rr)
			if len(group) > 1 {
				err := applyMerged(ctx, t, group)
				batches.forget()
				if err != nil {
					alone = i + len(group)
					for n, g := range group {
						tried[i+n] = g.Changes
					}
					i-- // plan it again: part of the command may have run
					continue
				}
				for _, g := range group {
					g.Applied = true
					report(g)
				}
				i += len(group) - 1
				continue
			}
		}
		switch {
		case rr.Err == nil && len(rr.Changes) > 0:
			rr.Err = applyChanges(ctx, t, rr.Changes)
			rr.Applied = rr.Err == nil
			batches.forget() // also after a failure: part of it may have run
		case rr.Err == nil && len(tried[i]) > 0:
			// Installed by the failed command or as a dependency of a later
			// one; only managers that never count a half-installed package
			// as installed join (see domain.Merge).
			rr.Changes, rr.Applied = tried[i], true
		}
		report(rr)
	}
	return rep
}

// maxMergedItems limits the items of one joined command, in bytes (see the
// limit on one command argument in package modules).
const maxMergedItems = 8 << 10

// mergeable reports whether rr is one change that can be joined with others.
func mergeable(rr domain.ResourceReport) bool {
	return rr.Err == nil && len(rr.Changes) == 1 && len(rr.Changes[0].Uploads) == 0 && rr.Changes[0].Merge.Command != ""
}

// mergeGroup plans the resources after first that join its command. It stops
// at any other one, which is planned again once the group was applied, so a
// package that needs one of the group still finds it installed.
func mergeGroup(ctx context.Context, t ports.Transport, resources []ports.Resource, batches *observer, changed map[string]bool, i int, first domain.ResourceReport) []domain.ResourceReport {
	group := []domain.ResourceReport{first}
	m := first.Changes[0].Merge
	size := len(m.Item)
	for j := i + 1; j < len(resources) && reflect.TypeOf(resources[j]) == reflect.TypeOf(resources[i]); j++ {
		rr := planReport(ctx, t, fire(batches.at(ctx, t, j), changed))
		if !mergeable(rr) || rr.Changes[0].Merge.Command != m.Command {
			break
		}
		if size += len(rr.Changes[0].Merge.Item) + 1; size > maxMergedItems {
			break
		}
		group = append(group, rr)
	}
	return group
}

func applyMerged(ctx context.Context, t ports.Transport, group []domain.ResourceReport) error {
	items := make([]string, len(group))
	for i, g := range group {
		items[i] = g.Changes[0].Merge.Item
	}
	m := group[0].Changes[0].Merge
	cmd := strings.ReplaceAll(m.Command, domain.MergeItems, strings.Join(items, " "))
	return applyChanges(ctx, t, []domain.Change{{Summary: "joined install", Commands: []string{cmd}}})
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
