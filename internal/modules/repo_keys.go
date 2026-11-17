package modules

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var keyDirName = regexp.MustCompile(`^[0-9a-f]{16}$`)

// RepoKeys removes the deploy key directories under /etc/nxgans/repos that
// belong to no repository in Keep (the paths of the repos in the state), so a
// changed path or a removed entry does not leave a readable key behind.
// Entries not named like a key directory are left alone.
type RepoKeys struct {
	Keep []string
}

func (RepoKeys) ID() string { return "repo-keys[" + repoKeyRoot + "]" }

func (k RepoKeys) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	root := q(repoKeyRoot)
	out, err := run(ctx, t, "if [ -d "+root+" ] && [ ! -L "+root+" ]; then ls -A -- "+root+"; fi")
	if err != nil {
		return nil, fmt.Errorf("%s: cannot list key directories: %w", k.ID(), err)
	}
	keep := map[string]bool{}
	for _, repo := range k.Keep {
		keep[path.Base(RepoKey{Repo: repo}.Dir())] = true
	}
	var changes []domain.Change
	for _, name := range strings.Fields(out.Stdout) {
		if !keyDirName.MatchString(name) || keep[name] {
			continue
		}
		dir := path.Join(repoKeyRoot, name)
		changes = append(changes, domain.Change{
			Resource: k.ID(),
			Summary:  "remove deploy key " + name + " (its repo is no longer in the state)",
			Commands: []string{"rm -rf -- " + q(dir)},
		})
	}
	if len(changes) > 0 {
		if err := checkExistingParentDirs(ctx, t, k.ID(), path.Join(repoKeyRoot, "x")); err != nil {
			return nil, err
		}
	}
	return changes, nil
}
