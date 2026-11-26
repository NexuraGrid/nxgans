package modules

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Container runtimes: the CLI that runs containers and compose stacks.
const (
	RuntimeDocker  = "docker"
	RuntimePodman  = "podman"
	RuntimeNerdctl = "nerdctl" // containerd
)

// ValidRuntime reports whether r is a supported container runtime.
func ValidRuntime(r string) bool {
	return r == RuntimeDocker || r == RuntimePodman || r == RuntimeNerdctl
}

// Compose providers "podman compose" can run (compose_provider in the inventory).
const (
	ProviderAuto          = "auto" // podman picks one: docker-compose, then podman-compose
	ProviderDockerCompose = "docker-compose"
	ProviderPodmanCompose = "podman-compose"
)

// ValidComposeProvider reports whether p is a supported compose provider.
func ValidComposeProvider(p string) bool {
	return p == ProviderAuto || p == ProviderDockerCompose || p == ProviderPodmanCompose
}

// providerLookup prints the absolute path of a compose provider. The
// docker-compose plugin is often only in a cli-plugins directory (docker-ce
// packages), which PODMAN_COMPOSE_PROVIDER does not search: it only looks in
// PATH. These are the directories podman itself searches.
func providerLookup(p string) string {
	if p == ProviderDockerCompose {
		return `command -v docker-compose || { for d in /usr/local/libexec/docker/cli-plugins /usr/local/lib/docker/cli-plugins /usr/libexec/docker/cli-plugins /usr/lib/docker/cli-plugins; do if [ -x "$d/docker-compose" ]; then echo "$d/docker-compose"; exit 0; fi; done; exit 1; }`
	}
	return "command -v " + p
}

// providerMissing is the exit code of a podman compose command whose provider
// is not on the host.
const providerMissing = 127

// runtimeCLI is the binary for r; an empty runtime is docker.
func runtimeCLI(r string) string {
	if r == "" {
		return RuntimeDocker
	}
	return r
}

// runtimeCmd is the command that runs r's CLI: with a podman user, podman runs
// as that user (rootless Podman).
func runtimeCmd(r, user string) string {
	cli := runtimeCLI(r)
	if cli == RuntimePodman && user != "" {
		return rootlessEnv(user) + " " + cli
	}
	return cli
}

// ValidPodmanUser reports whether u can be a podman_user.
func ValidPodmanUser(u string) bool { return posixName.MatchString(u) }

// rootlessEnv starts a command as user, under that user's rootless Podman:
// runuser drops root, and env sets what runuser does not: the user's HOME
// (where its Podman keeps images and containers), its runtime directory (its
// Podman socket) and its session bus (systemd cgroups). More VAR=value
// arguments of env may follow. It first leaves the working directory, often
// root's home under sudo, which the user cannot enter.
func rootlessEnv(user string) string {
	u := q(user)
	runDir := "/run/user/$(id -u " + u + ")"
	return "cd / && runuser -u " + u + " -- env HOME=\"$(getent passwd " + u + " | cut -d: -f6)\" XDG_RUNTIME_DIR=\"" + runDir +
		"\" DBUS_SESSION_BUS_ADDRESS=\"unix:path=" + runDir + "/bus\""
}

// checkRootless fails when user's rootless Podman cannot run: the user does
// not exist, or has no runtime directory (it exists while the user is logged
// in, or always with lingering).
func checkRootless(ctx context.Context, t ports.Transport, id, user string) error {
	if user == "" {
		return nil
	}
	u := q(user)
	out, err := run(ctx, t, "u=$(id -u "+u+" 2>/dev/null) || exit 3; echo \"$u\"; [ -d \"/run/user/$u\" ] || exit 4", 3, 4)
	switch {
	case err != nil:
		return err
	case out.ExitCode == 3:
		return fmt.Errorf("%s: podman_user %s does not exist on the host", id, user)
	case out.ExitCode == 4:
		return fmt.Errorf("%s: rootless Podman of %s needs /run/user/%s, which exists only while %s is logged in (run: loginctl enable-linger %s)",
			id, user, strings.TrimSpace(out.Stdout), user, user)
	}
	return nil
}

// grantRootless lets user's Podman read files nxgans wrote as root: the
// directories stay root's, parents only traversable (0711) and dir readable
// (0755, when set), and only the files become the user's, so the user can
// never redirect a later write of root's.
func grantRootless(user string, parents []string, dir string, files ...string) string {
	if user == "" {
		return ""
	}
	cmd := "chmod 0711 --"
	for _, p := range parents {
		cmd += " " + q(p)
	}
	if dir != "" {
		cmd += " && chmod 0755 -- " + q(dir)
	}
	if len(files) > 0 {
		cmd += " && chown -- " + q(user+":")
		for _, f := range files {
			cmd += " " + q(f)
		}
	}
	return cmd
}

// listContainer prints "<spec label>|<status>" for the container with exactly
// this name, or nothing. Docker matches the filter against "/name"; podman and
// nerdctl against the bare name, and "^/name$" silently matches nothing in
// nerdctl. nerdctl has no .State field, only .Status ("Up 3 minutes").
func listContainer(r, user, name string) string {
	cli := runtimeCLI(r)
	filter := "name=^" + regexp.QuoteMeta(name) + "$"
	if cli == RuntimeDocker {
		filter = "name=^/" + regexp.QuoteMeta(name) + "$"
	}
	state := "{{.State}}"
	if cli == RuntimeNerdctl {
		state = "{{.Status}}"
	}
	return runtimeCmd(r, user) + " container ls -a --filter " + q(filter) + ` --format '{{.Label "nxgans.spec"}}|` + state + `'`
}

// containerState turns the listed status into a state word (running, paused,
// exited, created...). nerdctl prints "Up ...", "Paused", "Exited (0) ...".
func containerState(r, status string) string {
	if runtimeCLI(r) != RuntimeNerdctl {
		return status
	}
	word, _, _ := strings.Cut(strings.TrimSpace(status), " ")
	word = strings.ToLower(word)
	if word == "up" {
		return "running"
	}
	return word
}

// validRuntimeEnv rejects env values the runtime's --env-file would change:
// nerdctl trims trailing whitespace, docker and podman keep it.
func validRuntimeEnv(r, id string, env map[string]string) error {
	if runtimeCLI(r) != RuntimeNerdctl {
		return nil
	}
	for k, v := range env {
		if strings.TrimRightFunc(v, unicode.IsSpace) != v {
			return fmt.Errorf("%s: env variable %s ends with whitespace, which nerdctl's --env-file trims", id, k)
		}
	}
	return nil
}
