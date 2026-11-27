package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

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
	// Provider is the compose tool podman compose runs (podman only): auto
	// (or empty) lets podman pick, docker-compose or podman-compose forces one.
	Provider string
	Repo     *Repo  // run from a repo's working tree instead of an uploaded file
	File     string // compose file relative to Repo.Path
	// User runs the stack under this user's rootless Podman (podman only);
	// empty is root's Podman.
	User string
	// Timeout bounds every "compose up" of the stack on the host (a
	// healthcheck that never passes would make it wait forever); zero is
	// DefaultComposeTimeout. It is not part of SpecHash: changing it does not
	// re-apply the stack.
	Timeout time.Duration
}

// DefaultComposeTimeout is how long "compose up" may run when a stack sets no
// timeout.
const DefaultComposeTimeout = 10 * time.Minute

func (s ComposeStack) timeout() time.Duration {
	if s.Timeout == 0 {
		return DefaultComposeTimeout
	}
	return s.Timeout
}

// timed runs cmd on the host with the timeout command (coreutils and BusyBox
// alike), which sends SIGTERM after d. No -k: BusyBox before 1.35 lacks it.
// Their exit codes for a timeout differ (124, 143; compose itself exits 130),
// so a failure after the whole time is what names the timeout on stderr; any
// other result keeps cmd's exit code.
func timed(cmd string, d time.Duration) string {
	secs := strconv.Itoa(int(math.Ceil(d.Seconds())))
	return "nxg_start=$(date +%s); timeout " + secs + " sh -c " + q(cmd) + "; nxg_rc=$?; " +
		"if [ $nxg_rc -ne 0 ] && [ $(( $(date +%s) - nxg_start )) -ge " + secs + " ]; then " +
		"echo " + q("compose up did not finish within "+shortDuration(d)+" and was stopped (set timeout: on this compose entry to wait longer)") +
		" >&2; fi; exit $nxg_rc"
}

// shortDuration is d without zero units: 10m, 1h30m, 1m30s.
func shortDuration(d time.Duration) string {
	out := d.String()
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

func (s ComposeStack) ID() string { return "compose[" + s.Name + "]" }

func (s ComposeStack) dir() string          { return path.Join(composeRoot, s.Name) }
func (s ComposeStack) file(n string) string { return path.Join(s.dir(), n) }
func (s ComposeStack) compose() string {
	cli := s.cli()
	if s.Repo != nil {
		c := cli + " compose -p " + q(s.Name) + " -f " + q(path.Join(s.Repo.Path, s.File))
		if s.hostEnv() {
			return c
		}
		return c + " --env-file " + q(s.file(".env"))
	}
	return cli + " compose -p " + q(s.Name) + " -f " + q(s.file("compose.yaml"))
}

// cli is the command that runs "compose" for the stack's runtime.
func (s ComposeStack) cli() string {
	cli := runtimeCLI(s.Runtime)
	if cli != RuntimePodman {
		return cli
	}
	// podman compose runs a provider (docker-compose or podman-compose) and
	// prints a banner on stderr unless told not to.
	env := "env"
	if u := s.podmanUser(); u != "" {
		env = rootlessEnv(u)
	}
	p := s.provider()
	if p == "" {
		return env + " PODMAN_COMPOSE_WARNING_LOGS=false podman"
	}
	return "p=$(" + providerLookup(p) + ") || { echo " + q("compose provider "+p+" not found on the host") + " >&2; exit " +
		strconv.Itoa(providerMissing) + "; }; " + env + " PODMAN_COMPOSE_WARNING_LOGS=false PODMAN_COMPOSE_PROVIDER=\"$p\" podman"
}

// podmanUser is the rootless Podman user, or "" for root's runtime.
func (s ComposeStack) podmanUser() string {
	if runtimeCLI(s.Runtime) != RuntimePodman {
		return ""
	}
	return s.User
}

// private keeps .nxgans-spec, written by record, readable by root only on a
// rootless stack, whose directory other users can enter: its hash covers the
// env. A file left by a rootful run is narrowed too.
func (s ComposeStack) private(record string) string {
	if s.podmanUser() == "" {
		return record
	}
	return "umask 077 && " + record + " && chmod 0600 -- " + q(s.file(".nxgans-spec"))
}

// grant lets the rootless Podman user read the stack directory and files.
func (s ComposeStack) grant(files ...string) []string {
	g := grantRootless(s.podmanUser(), []string{path.Dir(composeRoot), composeRoot}, s.dir(), files...)
	if g == "" {
		return nil
	}
	return []string{g}
}

// provider is the forced compose provider, or "" when podman picks it.
func (s ComposeStack) provider() string {
	if runtimeCLI(s.Runtime) != RuntimePodman || s.Provider == ProviderAuto {
		return ""
	}
	return s.Provider
}

// checkProvider fails when podman compose cannot run the stack: no provider,
// a provider that does not start, or docker-compose without the Podman API
// socket. Without podman nothing is checked: packages may install podman and
// the provider later in the same run.
func (s ComposeStack) checkProvider(ctx context.Context, t ports.Transport) error {
	if runtimeCLI(s.Runtime) != RuntimePodman {
		return nil
	}
	if err := checkRootless(ctx, t, s.ID(), s.podmanUser()); err != nil {
		return err
	}
	has, err := run(ctx, t, "command -v podman >/dev/null", 1)
	if err != nil || has.ExitCode == 1 {
		return err
	}
	p := s.provider()
	v, err := t.Run(ctx, s.cli()+" compose version")
	switch {
	case err != nil:
		return err
	case v.ExitCode == providerMissing && p != "":
		return fmt.Errorf("%s: compose provider %s not found on the host (install it, or change compose_provider in the inventory)", s.ID(), p)
	case v.ExitCode != 0 && p == "":
		return fmt.Errorf("%s: podman compose found no compose provider (install docker-compose or podman-compose): %s", s.ID(), errorLine(v))
	case v.ExitCode != 0:
		return fmt.Errorf("%s: compose provider %s does not work on this host: %s", s.ID(), p, errorLine(v))
	}
	if p == ProviderDockerCompose || (p == "" && strings.Contains(v.Stdout, "Docker Compose")) {
		ls, err := t.Run(ctx, s.cli()+" compose ls -q")
		if err != nil {
			return err
		}
		if ls.ExitCode != 0 && s.podmanUser() != "" {
			u := s.podmanUser()
			return fmt.Errorf("%s: docker-compose cannot reach the Podman API of %s (systemctl --user -M %s@ enable --now podman.socket): %s", s.ID(), u, u, errorLine(ls))
		}
		if ls.ExitCode != 0 {
			return fmt.Errorf("%s: docker-compose cannot reach the Podman API (systemctl enable --now podman.socket): %s", s.ID(), errorLine(ls))
		}
	}
	return nil
}

// errorLine is the line of a failed podman compose command that says why: the
// last non-empty line of stderr (or stdout), skipping the "Error: executing
// <provider> ..." line podman adds after the provider's own error.
func errorLine(out ports.Output) string {
	text := strings.TrimSpace(out.Stderr)
	if text == "" {
		text = strings.TrimSpace(out.Stdout)
	}
	lines := strings.Split(text, "\n")
	for len(lines) > 1 && strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "Error: executing ") {
		lines = lines[:len(lines)-1]
	}
	return strings.TrimSpace(lines[len(lines)-1])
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
	return timed(s.hideNerdctl(up, "up"), s.timeout())
}

// create creates (or recreates) the stack's containers without starting
// them. nerdctl compose up has no --no-start, but has create (without
// --remove-orphans).
func (s ComposeStack) create(build bool) string {
	b := ""
	if build {
		b = " --build"
	}
	if runtimeCLI(s.Runtime) == RuntimeNerdctl {
		return s.hideNerdctl(s.compose()+" create"+b, "create")
	}
	return s.compose() + " up --no-start" + b + " --remove-orphans"
}

// hideNerdctl drops the output of a nerdctl compose verb that logs env values.
func (s ComposeStack) hideNerdctl(cmd, verb string) string {
	if runtimeCLI(s.Runtime) != RuntimeNerdctl {
		return cmd
	}
	return cmd + " 2>/dev/null || { echo 'compose " + verb + " failed; its output is hidden because nerdctl prints env values (run it on the host to see why)' >&2; exit 1; }"
}

// bring brings the stack to state: started with up, or created and stopped
// (stop also stops services that up --no-start left running unchanged).
func (s ComposeStack) bring(state string, build bool) []string {
	if state == StateStopped {
		return []string{s.create(build), s.compose() + " stop"}
	}
	return []string{s.up(build)}
}

// planRunning returns a "stop" change when a service of a stopped stack runs.
func (s ComposeStack) planRunning(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	running, err := run(ctx, t, s.runningServices())
	if err != nil {
		return nil, err
	}
	names := strings.Fields(running.Stdout)
	if len(names) == 0 {
		return nil, nil
	}
	sort.Strings(names)
	return []domain.Change{{Resource: s.ID(), Summary: "stop running services " + strings.Join(names, ","), Commands: []string{s.compose() + " stop"}}}, nil
}

// stoppedSuffix marks the summary of a change that leaves the stack stopped.
func stoppedSuffix(state string) string {
	if state == StateStopped {
		return ", stopped"
	}
	return ""
}

// runningServices lists the services with a running container. podman-compose
// has no "ps --services --status", but both podman providers set the compose
// labels.
func (s ComposeStack) runningServices() string {
	if runtimeCLI(s.Runtime) == RuntimePodman {
		return runtimeCmd(s.Runtime, s.podmanUser()) + " ps -a --filter " + q("label=com.docker.compose.project="+s.Name) +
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
			User       string `json:",omitempty"` // omitted when rootful: earlier hashes stay valid
		}{s.Repo.Path, s.File, env, s.podmanUser()})
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:8])
	}
	b, _ := json.Marshal(struct {
		Compose []byte
		Env     map[string]string
		User    string `json:",omitempty"` // omitted when rootful: earlier hashes stay valid
	}{s.Compose, s.Env, s.podmanUser()})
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
	if state != StateAbsent || exists {
		if err := s.checkProvider(ctx, t); err != nil {
			return nil, err
		}
	}
	if s.Repo != nil {
		return s.planRepo(ctx, t, state, exists, strings.TrimSpace(out.Stdout))
	}
	switch {
	case state == StateAbsent && exists:
		return []domain.Change{{Resource: s.ID(), Summary: "bring down and remove stack", Commands: []string{s.compose() + " down --remove-orphans", "rm -rf -- " + d}}}, nil
	case state == StateAbsent:
		return nil, nil
	case exists && strings.TrimSpace(out.Stdout) == s.SpecHash() && state == StateStopped:
		return s.planRunning(ctx, t)
	case exists && strings.TrimSpace(out.Stdout) == s.SpecHash():
		return s.planStopped(ctx, t, s.up(false))
	}

	ch := domain.Change{Resource: s.ID(), Summary: "create stack" + stoppedSuffix(state)}
	if exists {
		ch.Summary = "update stack (compose file or env changed)" + stoppedSuffix(state)
	}
	ch.Uploads = []domain.Upload{{Path: s.file("compose.yaml"), Content: s.Compose, Mode: 0o600}}
	if len(s.Env) > 0 {
		ch.Uploads = append(ch.Uploads, domain.Upload{Path: s.file(".env"), Content: renderComposeEnv(s.Env), Mode: 0o600})
		ch.Commands = append(ch.Commands, s.grant(s.file("compose.yaml"), s.file(".env"))...)
	} else {
		ch.Commands = append(ch.Commands, "rm -f -- "+q(s.file(".env")))
		ch.Commands = append(ch.Commands, s.grant(s.file("compose.yaml"))...)
	}
	ch.Commands = append(ch.Commands, s.bring(state, false)...)
	ch.Commands = append(ch.Commands, s.private("printf '%s' "+q(s.SpecHash())+" > "+q(s.file(".nxgans-spec"))))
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
	case state == StateStopped:
		return s.planRunning(ctx, t)
	default:
		return s.planStopped(ctx, t, s.up(false))
	}
	summary += stoppedSuffix(state)
	// The commit is read after the build, as the repo owner (git refuses a
	// tree owned by another user).
	head := "c=$(" + s.Repo.inTree("rev-parse --verify -q 'HEAD^{commit}'") + ")"
	if s.hostEnv() {
		// The host .env stays where it is; a stale uploaded one is removed.
		record := s.private(head + " && e=$(" + s.hostEnvSum() + ") && printf '%s %s %s' " + q(s.SpecHash()) + ` "$c" "$e" > ` + q(s.file(".nxgans-spec")))
		return []domain.Change{{
			Resource: s.ID(),
			Summary:  summary,
			// Nothing is uploaded, so the stack directory may not exist yet.
			Commands: append(append(append(append([]string{"mkdir -p -m 0700 -- " + q(s.dir())}, s.grant()...), "rm -f -- "+q(s.file(".env"))), s.bring(state, true)...), record),
		}}, nil
	}
	record := s.private(head + " && printf '%s %s' " + q(s.SpecHash()) + ` "$c" > ` + q(s.file(".nxgans-spec")))
	return []domain.Change{{
		Resource: s.ID(),
		Summary:  summary,
		Uploads:  []domain.Upload{{Path: s.file(".env"), Content: renderComposeEnv(s.Env), Mode: 0o600}},
		Commands: append(append(s.grant(s.file(".env")), s.bring(state, true)...), record),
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
	if s.User != "" && !ValidPodmanUser(s.User) {
		return "", fmt.Errorf("%s: invalid podman user %q", s.ID(), s.User)
	}
	if s.Timeout < 0 {
		return "", fmt.Errorf("%s: timeout must be more than 0", s.ID())
	}
	state, err := validRunState(s.State)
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
