package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const repoKeyRoot = "/etc/nxgans/repos"

// GitHubKnownHosts holds github.com's published SSH host keys
// (https://api.github.com/meta, "ssh_keys"), used when a private repo on
// github.com gives no known_hosts of its own.
const GitHubKnownHosts = `github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=
github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=
`

// RepoKey keeps the deploy key of one private repository on the host:
// <dir>/deploy_key owned by Owner with mode 0600 (git runs as Owner) and
// <dir>/known_hosts owned by root with mode 0644, in directories owned by
// root with mode 0711 (traversable, not listable). The key travels over stdin
// and is compared by its sha256 on the host, so it never appears on a command
// line or in plan output. With no Key the repository is public and a leftover
// key directory is removed.
type RepoKey struct {
	Repo       string // working tree path of the repository
	Owner      string
	Key        []byte // OpenSSH private key; nil for a public repository
	KnownHosts []byte
}

func (k RepoKey) ID() string { return "repo-key[" + k.Repo + "]" }

// Dir is the key directory of the repository.
func (k RepoKey) Dir() string {
	sum := sha256.Sum256([]byte(k.Repo))
	return path.Join(repoKeyRoot, hex.EncodeToString(sum[:8]))
}

func (k RepoKey) keyFile() string        { return path.Join(k.Dir(), "deploy_key") }
func (k RepoKey) knownHostsFile() string { return path.Join(k.Dir(), "known_hosts") }

// sshCommand is the GIT_SSH_COMMAND that uses only this key and these host
// keys: no user or system ssh config, no agent, no prompts, and an unknown
// or changed host key fails.
func (k RepoKey) sshCommand() string {
	return "ssh -F /dev/null -i " + k.keyFile() + " -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes" +
		" -o StrictHostKeyChecking=yes -o UserKnownHostsFile=" + k.knownHostsFile() + " -o GlobalKnownHostsFile=/dev/null"
}

func (k RepoKey) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if err := k.validate(); err != nil {
		return nil, err
	}
	if k.Key == nil {
		out, err := run(ctx, t, "if [ -e "+q(k.Dir())+" ] || [ -L "+q(k.Dir())+" ]; then exit 3; fi", 3)
		if err != nil {
			return nil, fmt.Errorf("%s: cannot inspect key directory: %w", k.ID(), err)
		}
		if out.ExitCode != 3 {
			return nil, nil
		}
		return []domain.Change{{Resource: k.ID(), Summary: "remove deploy key (the repo has no deploy_key)", Commands: []string{"rm -rf -- " + q(k.Dir())}}}, nil
	}
	current, err := k.current(ctx, t)
	if err != nil {
		return nil, err
	}
	if current {
		return nil, nil
	}
	if err := checkExistingParentDirs(ctx, t, k.ID(), k.keyFile()); err != nil {
		return nil, err
	}
	dirs := []string{path.Dir(repoKeyRoot), repoKeyRoot, k.Dir()}
	cmds := make([]string, 0, len(dirs)+1)
	for _, d := range dirs {
		cmds = append(cmds, "chown -h root:root -- "+q(d)+" && chmod 0711 -- "+q(d))
	}
	cmds = append(cmds, "chown -h "+q(k.Owner)+" -- "+q(k.keyFile()))
	return []domain.Change{{
		Resource: k.ID(),
		Summary:  "install deploy key for " + k.Owner,
		Uploads: []domain.Upload{
			{Path: k.keyFile(), Content: k.Key, Mode: 0o600},
			{Path: k.knownHostsFile(), Content: k.KnownHosts, Mode: 0o644},
		},
		Commands: cmds,
	}}, nil
}

// current reports whether the key, the host keys and their directories are
// on the host exactly as wanted.
func (k RepoKey) current(ctx context.Context, t ports.Transport) (bool, error) {
	out, err := run(ctx, t, k.inspect())
	if err != nil {
		return false, fmt.Errorf("%s: cannot inspect deploy key: %w", k.ID(), err)
	}
	return out.Stdout == k.wantInspect(), nil
}

func (k RepoKey) inspect() string {
	return "for d in " + q(path.Dir(repoKeyRoot)) + " " + q(repoKeyRoot) + " " + q(k.Dir()) +
		`; do if [ -d "$d" ] && [ ! -L "$d" ]; then stat -c '%U %a' -- "$d"; else echo missing; fi; done; ` +
		"for f in " + q(k.keyFile()) + " " + q(k.knownHostsFile()) +
		`; do if [ -f "$f" ] && [ ! -L "$f" ]; then printf '%s ' "$(stat -c '%U %a' -- "$f")"; sha256sum < "$f" | cut -d' ' -f1; else echo missing; fi; done`
}

func (k RepoKey) wantInspect() string {
	return "root 711\nroot 711\nroot 711\n" +
		k.Owner + " 600 " + sha256Sum(k.Key) + "\n" +
		"root 644 " + sha256Sum(k.KnownHosts) + "\n"
}

func sha256Sum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (k RepoKey) validate() error {
	if err := validName("user", k.Owner); err != nil {
		return fmt.Errorf("%s: %w", k.ID(), err)
	}
	if k.Key == nil {
		return nil
	}
	// Never quote the key in an error: it is a secret.
	s := string(k.Key)
	if !strings.HasPrefix(s, "-----BEGIN ") || !strings.Contains(s, "PRIVATE KEY-----") || !strings.HasSuffix(s, "\n") {
		return fmt.Errorf("%s: deploy_key is not a private key in OpenSSH or PEM format", k.ID())
	}
	if strings.TrimSpace(string(k.KnownHosts)) == "" {
		return fmt.Errorf("%s: known_hosts is empty", k.ID())
	}
	return nil
}
