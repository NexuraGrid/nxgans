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
type ComposeStack struct {
	Name    string
	State   string
	Compose []byte            // compose.yaml content
	Env     map[string]string // written to .env next to compose.yaml
	Runtime string            // docker (default), podman or nerdctl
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
	return cli + " compose -p " + q(s.Name) + " -f " + q(s.file("compose.yaml"))
}

// up brings the stack up. nerdctl compose logs every "nerdctl run" line,
// env values included, on stderr, and a failed command's stderr ends up in
// the error nxgans prints, so its output is dropped there.
func (s ComposeStack) up() string {
	up := s.compose() + " up -d --remove-orphans"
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

// SpecHash identifies the desired compose file and env.
func (s ComposeStack) SpecHash() string {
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
	up := s.up()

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
	state, err := validState(s.State)
	if err != nil || state == StateAbsent {
		return state, err
	}
	if len(s.Compose) == 0 {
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
