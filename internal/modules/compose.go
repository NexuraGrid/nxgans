package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const composeRoot = "/opt/nxgans/compose"

// Compose project names: lowercase alphanumerics, '_' and '-'.
var composeProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ComposeStack uploads one compose file (and an optional .env used for
// variable interpolation) to /opt/nxgans/compose/<name>/ and keeps it up with
// "docker compose up -d" (or podman's or nerdctl's compose). The hash of the desired files is stored in
// .nxgans-spec after a successful up, so a change to either file re-applies
// the stack. Both files travel over stdin with mode 0600.
//
// With Repo set, the stack runs from File inside that repo's working tree
// instead, so relative paths in it (build contexts, configs) resolve in the
// tree. Only the .env is uploaded, and passed with --env-file. .nxgans-spec
// also records the commit the stack was built from: when the repo's ref
// moves to another commit, the stack is rebuilt with "up -d --build".
// Without Env, the stack uses the .env already on the host next to File
// (compose's own lookup) and nxgans never writes it: .nxgans-spec records a
// hash of it, so an edit made on the host re-applies the stack.
type ComposeStack struct {
	Name    string
	State   string
	Compose []byte            // compose.yaml content (without Repo)
	Env     map[string]string // written to .env next to compose.yaml
	Runtime string            // docker (default), podman or nerdctl
	Repo    *Repo             // run from a repo's working tree instead of an uploaded file
	File    string            // compose file relative to Repo.Path
}

func (s ComposeStack) ID() string { return "compose[" + s.Name + "]" }

func (s ComposeStack) dir() string          { return path.Join(composeRoot, s.Name) }
func (s ComposeStack) file(n string) string { return path.Join(s.dir(), n) }
func (s ComposeStack) compose() string {
	cli := runtimeCLI(s.Runtime)
	if cli == RuntimePodman {
		// podman compose runs a provider (docker-compose or podman-compose) and
		// prints a banner on stderr unless told not to.
		cli = "env PODMAN_COMPOSE_WARNING_LOGS=false podman"
	}
	if s.Repo != nil {
		c := cli + " compose -p " + q(s.Name) + " -f " + q(path.Join(s.Repo.Path, s.File))
		if s.hostEnv() {
			return c
		}
		return c + " --env-file " + q(s.file(".env"))
	}
	return cli + " compose -p " + q(s.Name) + " -f " + q(s.file("compose.yaml"))
}

// hostEnv reports whether a repo stack reads the .env on the host.
func (s ComposeStack) hostEnv() bool { return s.Repo != nil && len(s.Env) == 0 }

// hostEnvFile is the .env compose reads next to the repo's compose file.
func (s ComposeStack) hostEnvFile() string {
	return path.Join(s.Repo.Path, path.Dir(s.File), ".env")
}

// hostEnvSum prints a short hash of the host .env, or "none". Only the hash
// leaves the host.
func (s ComposeStack) hostEnvSum() string {
	f := q(s.hostEnvFile())
	return "if [ -f " + f + " ]; then sha256sum < " + f + " | cut -c1-16; else echo none; fi"
}

// up brings the stack up. nerdctl compose logs every "nerdctl run" line,
// env values included, on stderr, and a failed command's stderr ends up in
// the error nxgans prints, so its output is dropped there.
func (s ComposeStack) up(build bool) string {
	up := s.compose() + " up -d --remove-orphans"
	if build {
		up = s.compose() + " up -d --build --remove-orphans"
	}
	if runtimeCLI(s.Runtime) == RuntimeNerdctl {
		up += " 2>/dev/null || { echo 'compose up failed; its output is hidden because nerdctl prints env values (run it on the host to see why)' >&2; exit 1; }"
	}
	return up
}

// runningServices lists the services with a running container. podman-compose
// has no "ps --services --status", but both podman providers set the compose
// labels.
func (s ComposeStack) runningServices() string {
	if runtimeCLI(s.Runtime) == RuntimePodman {
		return "podman ps -a --filter " + q("label=com.docker.compose.project="+s.Name) +
			` --filter status=running --format '{{.Label "com.docker.compose.service"}}'`
	}
	return s.compose() + " ps --services --status running"
}

// SpecHash identifies the desired compose file and env. For a repo stack it
// covers the repo path, the file and the env; the commit is stored next to it.
func (s ComposeStack) SpecHash() string {
	if s.Repo != nil {
		env := s.Env
		if len(env) == 0 {
			env = nil // env: {} is the same stack as no env
		}
		b, _ := json.Marshal(struct {
			Repo, File string
			Env        map[string]string
		}{s.Repo.Path, s.File, env})
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:8])
	}
	b, _ := json.Marshal(struct {
		Compose []byte
		Env     map[string]string
	}{s.Compose, s.Env})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (s ComposeStack) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := s.validate()
	if err != nil {
		return nil, err
	}
	d := q(s.dir())
	out, err := run(ctx, t, "if [ -d "+d+" ]; then cat -- "+q(s.file(".nxgans-spec"))+" 2>/dev/null; exit 0; else exit 3; fi", 3)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0
	if s.Repo != nil {
		return s.planRepo(ctx, t, state, exists, strings.TrimSpace(out.Stdout))
	}
	up := s.up(false)

	switch {
	case state == StateAbsent && exists:
		return []domain.Change{{Resource: s.ID(), Summary: "bring down and remove stack", Commands: []string{s.compose() + " down --remove-orphans", "rm -rf -- " + d}}}, nil
	case state == StateAbsent:
		return nil, nil
	case exists && strings.TrimSpace(out.Stdout) == s.SpecHash():
		return s.planStopped(ctx, t, up)
	}

	ch := domain.Change{Resource: s.ID(), Summary: "create stack"}
	if exists {
		ch.Summary = "update stack (compose file or env changed)"
	}
	ch.Uploads = []domain.Upload{{Path: s.file("compose.yaml"), Content: s.Compose, Mode: 0o600}}
	if len(s.Env) > 0 {
		ch.Uploads = append(ch.Uploads, domain.Upload{Path: s.file(".env"), Content: renderComposeEnv(s.Env), Mode: 0o600})
	} else {
		ch.Commands = append(ch.Commands, "rm -f -- "+q(s.file(".env")))
	}
	ch.Commands = append(ch.Commands, up, "printf '%s' "+q(s.SpecHash())+" > "+q(s.file(".nxgans-spec")))
	return []domain.Change{ch}, nil
}

// planRepo plans a stack that runs from a repo's working tree. The desired
// commit is resolved like the repo resolves it; when it cannot be known yet
// (git or the deploy key is installed later in the run), the stack is rebuilt
// after the repo is updated.
func (s ComposeStack) planRepo(ctx context.Context, t ports.Transport, state string, exists bool, stored string) ([]domain.Change, error) {
	d := q(s.dir())
	if state == StateAbsent {
		if !exists {
			return nil, nil
		}
		return []domain.Change{{Resource: s.ID(), Summary: "bring down and remove stack", Commands: []string{s.compose() + " down --remove-orphans", "rm -rf -- " + d}}}, nil
	}
	_, sha, err := s.Repo.resolve(ctx, t)
	unknown := err == errKeyPending || err == errGitMissing
	if err != nil && !unknown {
		return nil, err
	}
	fields := strings.Fields(stored)
	hash, commit, storedSum := "", "", ""
	if len(fields) > 0 {
		hash = fields[0]
	}
	if len(fields) > 1 {
		commit = fields[1]
	}
	if len(fields) > 2 {
		storedSum = fields[2]
	}
	sum := ""
	if s.hostEnv() {
		out, err := run(ctx, t, s.hostEnvSum())
		if err != nil {
			return nil, fmt.Errorf("%s: cannot read %s: %w", s.ID(), s.hostEnvFile(), err)
		}
		sum = strings.TrimSpace(out.Stdout)
	}
	var summary string
	switch {
	case !exists && unknown:
		summary = "create stack (after the repo " + s.Repo.Path + " is updated)"
	case !exists:
		summary = "create stack from repo " + s.Repo.Path + " at " + short(sha)
	case hash != s.SpecHash() || (len(fields) != 2 && !s.hostEnv()) || (len(fields) != 3 && s.hostEnv()):
		summary = "update stack (compose file or env changed)"
	case s.hostEnv() && storedSum != sum:
		summary = "update stack (" + s.hostEnvFile() + " changed on the host)"
	case unknown:
		summary = "rebuild stack (after the repo " + s.Repo.Path + " is updated)"
	case commit != sha:
		summary = "rebuild stack: repo " + s.Repo.Path + " " + short(commit) + " -> " + short(sha)
	default:
		return s.planStopped(ctx, t, s.up(false))
	}
	// The commit is read after the build, as the repo owner (git refuses a
	// tree owned by another user).
	head := "c=$(" + s.Repo.inTree("rev-parse --verify -q 'HEAD^{commit}'") + ")"
	if s.hostEnv() {
		// The host .env stays where it is; a stale uploaded one is removed.
		record := head + " && e=$(" + s.hostEnvSum() + ") && printf '%s %s %s' " + q(s.SpecHash()) + ` "$c" "$e" > ` + q(s.file(".nxgans-spec"))
		return []domain.Change{{
			Resource: s.ID(),
			Summary:  summary,
			// Nothing is uploaded, so the stack directory may not exist yet.
			Commands: []string{"mkdir -p -m 0700 -- " + q(s.dir()), "rm -f -- " + q(s.file(".env")), s.up(true), record},
		}}, nil
	}
	record := head + " && printf '%s %s' " + q(s.SpecHash()) + ` "$c" > ` + q(s.file(".nxgans-spec"))
	return []domain.Change{{
		Resource: s.ID(),
		Summary:  summary,
		Uploads:  []domain.Upload{{Path: s.file(".env"), Content: renderComposeEnv(s.Env), Mode: 0o600}},
		Commands: []string{s.up(true), record},
	}}, nil
}

// planStopped returns an "up" change when a service of the stack is not running.
func (s ComposeStack) planStopped(ctx context.Context, t ports.Transport, up string) ([]domain.Change, error) {
	all, err := run(ctx, t, s.compose()+" config --services")
	if err != nil {
		return nil, err
	}
	running, err := run(ctx, t, s.runningServices())
	if err != nil {
		return nil, err
	}
	isRunning := toSet(strings.Fields(running.Stdout))
	var stopped []string
	for _, svc := range strings.Fields(all.Stdout) {
		if !isRunning[svc] {
			stopped = append(stopped, svc)
		}
	}
	if len(stopped) == 0 {
		return nil, nil
	}
	sort.Strings(stopped)
	return []domain.Change{{Resource: s.ID(), Summary: "start stopped services " + strings.Join(stopped, ","), Commands: []string{up}}}, nil
}

func (s ComposeStack) validate() (string, error) {
	if !composeProject.MatchString(s.Name) {
		return "", fmt.Errorf("invalid compose stack name %q (lowercase letters, digits, _ and -)", s.Name)
	}
	// A repo stack needs its file to come down too.
	if s.Repo != nil && (s.File == "" || path.IsAbs(s.File) || path.Clean(s.File) != s.File || s.File == "." ||
		s.File == ".." || strings.HasPrefix(s.File, "../") || strings.ContainsAny(s.File, "\n\x00")) {
		return "", fmt.Errorf("%s: file must be a canonical path inside the repo %s (got %q)", s.ID(), s.Repo.Path, s.File)
	}
	state, err := validState(s.State)
	if err != nil || state == StateAbsent {
		return state, err
	}
	if s.Repo == nil && len(s.Compose) == 0 {
		return "", fmt.Errorf("%s: compose file is empty or missing", s.ID())
	}
	if err := validEnv(s.ID(), s.Env); err != nil {
		return "", err
	}
	for k, v := range s.Env {
		if strings.HasSuffix(v, `\`) || strings.Contains(v, `\'`) {
			return "", fmt.Errorf("%s: env variable %s cannot be written to a compose .env (it ends with \\ or contains \\')", s.ID(), k)
		}
	}
	return state, nil
}

// renderComposeEnv writes single-quoted values. Compose's dotenv parser
// otherwise expands $VAR, cuts at " #", strips quotes and trims spaces, which
// would silently change generated passwords. Inside single quotes only \' is
// special; values that end with \ or contain \' are rejected by validate.
func renderComposeEnv(env map[string]string) []byte {
	quoted := make(map[string]string, len(env))
	for k, v := range env {
		quoted[k] = "'" + strings.ReplaceAll(v, "'", `\'`) + "'"
	}
	return renderEnv(quoted)
}
