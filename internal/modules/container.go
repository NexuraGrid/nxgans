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

const (
	containerEnvDir = "/etc/nxgans/containers"
	specLabel       = "nxgans.spec"
)

var (
	containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	imageRef      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$`)
	portMapping   = regexp.MustCompile(`^((\d{1,3}\.){3}\d{1,3}:)?\d{1,5}(-\d{1,5})?:\d{1,5}(-\d{1,5})?(/(tcp|udp|sctp))?$`)
	volumeName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	envKey        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	restartPolicy = regexp.MustCompile(`^(no|always|unless-stopped|on-failure(:\d{1,3})?)$`)
)

// Container manages one container, like a declarative "docker run", with the
// host's runtime CLI (docker, podman or nerdctl).
//
// The desired spec is hashed into the nxgans.spec label: when the hash differs
// the container is recreated, so nxgans never needs to read the current
// environment (which may hold secrets) to detect changes. Env values are
// written to a 0600 env file over stdin and passed with --env-file, so they
// never appear on a command line.
type Container struct {
	Name    string
	State   string
	Image   string
	Restart string
	Ports   []string          // "[ip:]host:container[/proto]"
	Volumes []string          // "/host/path:/container/path[:ro|rw]" or "volume:/path"
	Env     map[string]string // container environment variables
	Command []string          // optional command and arguments
	Runtime string            // docker (default), podman or nerdctl
	// User runs the container under this user's rootless Podman (podman
	// only); empty is root's Podman.
	User string
}

func (c Container) ID() string { return "container[" + c.Name + "]" }

func (c Container) PlansTogether() bool { return true }

func (c Container) envFile() string { return path.Join(containerEnvDir, c.Name+".env") }

// podmanUser is the rootless Podman user, or "" for root's runtime.
func (c Container) podmanUser() string {
	if runtimeCLI(c.Runtime) != RuntimePodman {
		return ""
	}
	return c.User
}

// cli is the command that runs the container's runtime.
func (c Container) cli() string { return runtimeCmd(c.Runtime, c.podmanUser()) }

// SpecHash identifies the desired spec; any change to it recreates the container.
func (c Container) SpecHash() string {
	b, _ := json.Marshal(struct {
		Image, Restart          string
		Ports, Volumes, Command []string
		Env                     map[string]string // json sorts map keys
	}{c.Image, c.Restart, c.Ports, c.Volumes, c.Command, c.Env})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (c Container) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := c.validate()
	if err != nil {
		return nil, err
	}
	if err := checkRootless(ctx, t, c.ID(), c.podmanUser()); err != nil {
		return nil, err
	}
	// The name filter is a regular expression: escape dots so "a.b" cannot match "axb".
	out, err := run(ctx, t, listContainer(c.Runtime, c.podmanUser(), c.Name))
	if err != nil {
		return nil, err
	}
	line := strings.TrimSpace(out.Stdout)
	exists := line != ""
	hash, status, _ := strings.Cut(line, "|")
	status = containerState(c.Runtime, status)
	cli := c.cli()

	rm := cli + " rm -f -- " + q(c.Name)
	rmEnv := "rm -f -- " + q(c.envFile())
	switch {
	case state == StateAbsent && exists:
		return []domain.Change{{Resource: c.ID(), Summary: "remove container", Commands: []string{rm, rmEnv}}}, nil
	case state == StateAbsent:
		return nil, nil
	case state == StateStopped && exists && hash == c.SpecHash():
		return c.planStop(status), nil
	case exists && hash == c.SpecHash() && status == "running":
		return nil, nil
	case exists && hash == c.SpecHash() && status == "paused":
		return []domain.Change{{Resource: c.ID(), Summary: "unpause container", Commands: []string{cli + " unpause -- " + q(c.Name)}}}, nil
	case exists && hash == c.SpecHash():
		return []domain.Change{{Resource: c.ID(), Summary: "start container (was " + status + ")", Commands: []string{cli + " start -- " + q(c.Name)}}}, nil
	}

	ch := domain.Change{Resource: c.ID(), Summary: "create container " + c.Image}
	if exists {
		ch.Summary = "recreate container (spec changed) " + c.Image
		ch.Commands = append(ch.Commands, rm)
	}
	verb := "run -d"
	if state == StateStopped {
		ch.Summary += ", stopped"
		verb = "create"
	}
	if len(c.Env) > 0 {
		ch.Uploads = []domain.Upload{{Path: c.envFile(), Content: renderEnv(c.Env), Mode: 0o600}}
		if g := grantRootless(c.podmanUser(), []string{path.Dir(containerEnvDir), containerEnvDir}, "", c.envFile()); g != "" {
			ch.Commands = append(ch.Commands, g)
		}
	} else {
		ch.Commands = append(ch.Commands, rmEnv)
	}
	ch.Commands = append(ch.Commands, c.runCommand(verb))
	return []domain.Change{ch}, nil
}

// planStop stops a container that should exist without running.
func (c Container) planStop(status string) []domain.Change {
	cli := c.cli()
	stop := cli + " stop -- " + q(c.Name)
	switch status {
	case "running", "restarting":
		return []domain.Change{{Resource: c.ID(), Summary: "stop container (was " + status + ")", Commands: []string{stop}}}
	case "paused":
		return []domain.Change{{Resource: c.ID(), Summary: "stop container (was paused)", Commands: []string{cli + " unpause -- " + q(c.Name), stop}}}
	}
	return nil // exited, created, dead: not running
}

// runCommand creates the container with verb "run -d" (started) or "create" (never started).
func (c Container) runCommand(verb string) string {
	cmd := c.cli() + " " + verb + " --name " + q(c.Name) + " --label " + q(specLabel+"="+c.SpecHash())
	if c.Restart != "" {
		cmd += " --restart " + q(c.Restart)
	}
	for _, p := range c.Ports {
		cmd += " -p " + q(p)
	}
	for _, v := range c.Volumes {
		cmd += " -v " + q(v)
	}
	if len(c.Env) > 0 {
		cmd += " --env-file " + q(c.envFile())
	}
	cmd += " -- " + q(c.Image)
	for _, a := range c.Command {
		cmd += " " + q(a)
	}
	return cmd
}

// renderEnv returns env file content (KEY=value lines) with sorted keys.
// docker run --env-file reads everything after the first '=' literally.
func renderEnv(env map[string]string) []byte {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + env[k] + "\n")
	}
	return []byte(b.String())
}

func validEnv(id string, env map[string]string) error {
	for k, v := range env {
		if !envKey.MatchString(k) {
			return fmt.Errorf("%s: invalid env variable name %q", id, k)
		}
		if strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("%s: env variable %s must be a single line", id, k)
		}
	}
	return nil
}

func (c Container) validate() (string, error) {
	if !containerName.MatchString(c.Name) {
		return "", fmt.Errorf("invalid container name %q", c.Name)
	}
	if c.User != "" && !ValidPodmanUser(c.User) {
		return "", fmt.Errorf("%s: invalid podman user %q", c.ID(), c.User)
	}
	state, err := validRunState(c.State)
	if err != nil || state == StateAbsent {
		return state, err
	}
	if state == StateStopped && c.Restart == "always" {
		// docker and podman-restart.service start "always" containers at boot.
		return "", fmt.Errorf("%s: state: stopped with restart: always is started again when the runtime restarts (use unless-stopped, on-failure or no)", c.ID())
	}
	if !imageRef.MatchString(c.Image) {
		return "", fmt.Errorf("%s: invalid or missing image %q", c.ID(), c.Image)
	}
	if c.Restart != "" && !restartPolicy.MatchString(c.Restart) {
		return "", fmt.Errorf("%s: invalid restart policy %q", c.ID(), c.Restart)
	}
	for _, p := range c.Ports {
		if !portMapping.MatchString(p) {
			return "", fmt.Errorf("%s: invalid port mapping %q (want [ip:]host:container[/proto])", c.ID(), p)
		}
	}
	for _, v := range c.Volumes {
		if err := validVolume(v); err != nil {
			return "", fmt.Errorf("%s: %w", c.ID(), err)
		}
	}
	if err := validEnv(c.ID(), c.Env); err != nil {
		return "", err
	}
	if err := validRuntimeEnv(c.Runtime, c.ID(), c.Env); err != nil {
		return "", err
	}
	for _, a := range c.Command {
		if strings.ContainsRune(a, 0) {
			return "", fmt.Errorf("%s: invalid command argument", c.ID())
		}
	}
	return state, nil
}

func validVolume(v string) error {
	parts := strings.Split(v, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("invalid volume %q (want source:/path[:ro|rw])", v)
	}
	src, dst := parts[0], parts[1]
	if !(path.IsAbs(src) && path.Clean(src) == src) && !volumeName.MatchString(src) {
		return fmt.Errorf("invalid volume source %q (absolute path or volume name)", src)
	}
	if !path.IsAbs(dst) || path.Clean(dst) != dst {
		return fmt.Errorf("invalid volume target %q (absolute path)", dst)
	}
	if len(parts) == 3 && parts[2] != "ro" && parts[2] != "rw" {
		return fmt.Errorf("invalid volume mode %q (ro or rw)", parts[2])
	}
	return nil
}
