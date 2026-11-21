package modules

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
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

// runtimeCLI is the binary for r; an empty runtime is docker.
func runtimeCLI(r string) string {
	if r == "" {
		return RuntimeDocker
	}
	return r
}

// listContainer prints "<spec label>|<status>" for the container with exactly
// this name, or nothing. Docker matches the filter against "/name"; podman and
// nerdctl against the bare name, and "^/name$" silently matches nothing in
// nerdctl. nerdctl has no .State field, only .Status ("Up 3 minutes").
func listContainer(r, name string) string {
	cli := runtimeCLI(r)
	filter := "name=^" + regexp.QuoteMeta(name) + "$"
	if cli == RuntimeDocker {
		filter = "name=^/" + regexp.QuoteMeta(name) + "$"
	}
	state := "{{.State}}"
	if cli == RuntimeNerdctl {
		state = "{{.Status}}"
	}
	return cli + " container ls -a --filter " + q(filter) + ` --format '{{.Label "nxgans.spec"}}|` + state + `'`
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
