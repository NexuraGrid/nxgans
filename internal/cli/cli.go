// Package cli implements the nxgans command line: argument parsing, wiring of
// adapters and report printing. Hosts are reached through the injected Dialer.
package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
)

// Dialer opens a transport to a host.
type Dialer func(ctx context.Context, h nxyaml.Host) (ports.Transport, error)

const usage = `Usage: nxgans <plan|apply> -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [-v]
       nxgans secrets <keygen|encrypt|decrypt|edit|rekey> ...

Commands:
  plan     show what would change on each host, without modifying anything
  apply    apply the changes needed to reach the desired state
  secrets  manage age-encrypted secrets files (run "nxgans secrets" for help)
`

// Run executes the CLI and returns the process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) int {
	if len(args) > 0 && args[0] == "secrets" {
		return runSecrets(args[1:], stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "plan" && args[0] != "apply") {
		fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	cmd := args[0]
	fs := flag.NewFlagSet("nxgans "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	statePath := fs.String("s", "", "desired state file (required)")
	only := fs.String("host", "", "only run against this inventory host")
	group := fs.String("group", "", "only run against the hosts of this inventory group")
	askSSHPass := fs.Bool("ask-ssh-pass", false, "prompt once for the SSH login password used for every host, for hosts without an installed key yet (or set NXGANS_SSH_PASS)")
	askBecomePass := fs.Bool("ask-become-pass", false, "prompt once for the sudo password used by hosts with become (or set NXGANS_BECOME_PASS)")
	verbose := fs.Bool("v", false, "print the commands of each change")
	var secretFiles stringList
	fs.Var(&secretFiles, "secrets", "secrets file: plain YAML (mode 0600) or age-encrypted; repeat to layer files, later ones win")
	ageKey := fs.String("age-key", "", "age private key for encrypted secrets (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if *inv == "" || *statePath == "" {
		fmt.Fprintln(stderr, "error: -i and -s are required")
		fs.Usage()
		return ExitUsage
	}

	hosts, err := nxyaml.LoadInventory(*inv)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	var secrets ports.Secrets
	if len(secretFiles) > 0 {
		store, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: resolveAgeKey(*ageKey)}, secretFiles...)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitUsage
		}
		secrets = store
	}
	// Host-independent problems are reported once, before host selection.
	if err := nxyaml.CheckState(*statePath); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	hosts, err = selectHosts(hosts, *only, *group)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	if code := setSSHPassword(hosts, *askSSHPass, stderr); code != ExitOK {
		return code
	}
	if code := setBecomePassword(hosts, *askBecomePass, stderr); code != ExitOK {
		return code
	}
	// Render templates for every host before connecting to any, so a variable
	// missing on one host leaves all hosts untouched.
	states := make([][]ports.Resource, len(hosts))
	for i, h := range hosts {
		states[i], err = nxyaml.LoadState(*statePath, secrets, templating.Host{Name: h.Name, Address: h.Address, Vars: h.Vars, Groups: h.Groups})
		if err != nil {
			fmt.Fprintf(stderr, "error: host %s: %v\n", h.Name, err)
			return ExitUsage
		}
	}

	code := ExitOK
	for i, h := range hosts {
		resources := states[i]
		fmt.Fprintf(stdout, "== %s (%s)\n", h.Name, h.Address)
		t, err := dial(ctx, h)
		if err != nil {
			fmt.Fprintf(stdout, "  ! connection failed: %v\n", err)
			code = ExitFailed
			continue
		}
		var rep domain.HostReport
		if cmd == "apply" {
			rep = engine.Apply(ctx, h.Name, t, resources)
		} else {
			rep = engine.Plan(ctx, h.Name, t, resources)
		}
		t.Close()
		printReport(stdout, rep, cmd, *verbose)
		if rep.Failed() {
			code = ExitFailed
		}
	}
	return code
}

// stdinReader is shared by every prompt: a new bufio.Reader per prompt would
// read ahead and swallow the lines meant for the next prompt.
var stdinReader struct {
	file *os.File
	r    *bufio.Reader
}

func pipedStdin() *bufio.Reader {
	if stdinReader.file != os.Stdin {
		stdinReader.file, stdinReader.r = os.Stdin, bufio.NewReader(os.Stdin)
	}
	return stdinReader.r
}

// promptPassword reads a password without echo; replaced in tests.
var promptPassword = func(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	defer fmt.Fprintln(os.Stderr)
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		return string(b), err
	}
	line, err := pipedStdin().ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// setSSHPassword gives every host the SSH login password from
// NXGANS_SSH_PASS or, with --ask-ssh-pass, from a single prompt. It is asked
// before the sudo password. Without either, hosts log in with their key only.
func setSSHPassword(hosts []nxyaml.Host, ask bool, stderr io.Writer) int {
	password := os.Getenv("NXGANS_SSH_PASS")
	if password == "" && ask {
		var err error
		if password, err = promptPassword("SSH password: "); err != nil {
			fmt.Fprintln(stderr, "error: reading password:", err)
			return ExitUsage
		}
		if password == "" {
			fmt.Fprintln(stderr, "error: empty SSH password")
			return ExitUsage
		}
	}
	for i := range hosts {
		hosts[i].SSHPassword = password
	}
	return ExitOK
}

// setBecomePassword gives hosts with become the sudo password from
// NXGANS_BECOME_PASS or, with --ask-become-pass, from a single prompt.
func setBecomePassword(hosts []nxyaml.Host, ask bool, stderr io.Writer) int {
	needs := false
	for _, h := range hosts {
		needs = needs || h.Become
	}
	if !needs {
		return ExitOK
	}
	password := os.Getenv("NXGANS_BECOME_PASS")
	if password == "" && ask {
		var err error
		if password, err = promptPassword("BECOME password (sudo): "); err != nil {
			fmt.Fprintln(stderr, "error: reading password:", err)
			return ExitUsage
		}
		if password == "" {
			fmt.Fprintln(stderr, "error: empty sudo password")
			return ExitUsage
		}
	}
	for i := range hosts {
		if hosts[i].Become {
			hosts[i].BecomePassword = password
		}
	}
	return ExitOK
}

// resolveAgeKey picks the age key: the flag, then NXGANS_AGE_KEY_FILE, then
// ~/.config/nxgans/age.key when it exists. Empty means no key.
func resolveAgeKey(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if env := os.Getenv("NXGANS_AGE_KEY_FILE"); env != "" {
		return env
	}
	if p := defaultAgeKey(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func defaultAgeKey() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "nxgans", "age.key")
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func selectHosts(hosts []nxyaml.Host, only, group string) ([]nxyaml.Host, error) {
	if only != "" && group != "" {
		return nil, fmt.Errorf("--host and --group cannot be combined")
	}
	if group != "" {
		var selected []nxyaml.Host
		for _, h := range hosts {
			for _, g := range h.Groups {
				if g == group {
					selected = append(selected, h)
					break
				}
			}
		}
		if len(selected) == 0 {
			return nil, fmt.Errorf("no host in group %q", group)
		}
		return selected, nil
	}
	if only == "" {
		return hosts, nil
	}
	for _, h := range hosts {
		if h.Name == only {
			return []nxyaml.Host{h}, nil
		}
	}
	return nil, fmt.Errorf("host %q not found in inventory", only)
}

func printReport(w io.Writer, rep domain.HostReport, cmd string, verbose bool) {
	n, failed := 0, 0
	for _, r := range rep.Resources {
		if r.Err != nil {
			failed++
			fmt.Fprintf(w, "  ! %s: %s\n", r.Resource, strings.TrimPrefix(r.Err.Error(), r.Resource+": "))
		}
		for _, c := range r.Changes {
			if r.Err != nil && cmd == "apply" {
				continue // already reported as failed
			}
			n++
			fmt.Fprintf(w, "  ~ %s: %s\n", r.Resource, c.Summary)
			if verbose {
				for _, u := range c.Uploads {
					fmt.Fprintf(w, "      upload %s (%d bytes, mode %04o)\n", u.Path, len(u.Content), u.Mode)
				}
				for _, line := range c.Commands {
					fmt.Fprintf(w, "      $ %s\n", line)
				}
			}
		}
	}
	verb := "pending"
	if cmd == "apply" {
		verb = "applied"
	}
	switch {
	case n == 0 && failed == 0:
		fmt.Fprintf(w, "%s: no changes\n", rep.Host)
	case failed > 0:
		fmt.Fprintf(w, "%s: %d change(s) %s, %d resource(s) failed\n", rep.Host, n, verb, failed)
	default:
		fmt.Fprintf(w, "%s: %d change(s) %s\n", rep.Host, n, verb)
	}
}
