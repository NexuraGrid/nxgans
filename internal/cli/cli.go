// Package cli implements the nxgans command line: argument parsing, wiring of
// adapters and report printing. Hosts are reached through the injected Dialer.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/tui"
)

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
	// ExitChanges is plan --detailed-exitcode with changes pending; with that
	// flag every error exits ExitFailed.
	ExitChanges = 2
)

// Dialer opens a transport to a host.
type Dialer = app.Dialer

const usage = `Usage: nxgans <plan|apply> -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>] [--detailed-exitcode] [-v]
       nxgans apply --detach -i <inventory.yaml> -s <state.yaml> [--timeout <duration>] [--runner-binary <file>] [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>]
       nxgans run <command>... -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [--parallel <n>] [-v]
       nxgans tui -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--ask-ssh-pass] [--ask-become-pass]
       nxgans adopt -i <inventory.yaml> -s <state.yaml> [--host <name> | --group <name>] [--secrets <file>]... [--age-key <file>] [--secrets-out <file>] [--project <name> | --project-per-file] [--ask-ssh-pass] [--ask-become-pass]
       nxgans jobs <list|status|wait|logs|cancel> -i <inventory.yaml> [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass] [<job-id>]
       nxgans init [<directory>]
       nxgans validate -i <inventory.yaml> -s <state.yaml> [--secrets <file>]... [--age-key <file>] [--host <name> | --group <name>]
       nxgans doctor -i <inventory.yaml> [--host <name> | --group <name>] [--ask-ssh-pass] [--ask-become-pass]
       nxgans secrets <keygen|encrypt|decrypt|edit|rekey> ...
       nxgans -V | -version | --version | version

Commands:
  init     write example inventory, state and secrets files to start a project; never overwrites
  validate check the inventory, state and secrets files without connecting to any host
  doctor   check SSH, host key, login and sudo on every host and say how to fix what fails
  plan     show what would change on each host, without modifying anything; with --detailed-exitcode
           (plan only) exit 0 when nothing would change, 2 when changes are pending, 1 on any error
  apply    apply the changes needed to reach the desired state; with --detach, each host runs its
           apply as a job of its own (a transient systemd unit; a Scheduled Task on Windows) that
           finishes even if the connection or this PC goes away, and nxgans exits once every job is
           launched
  run      run the named manual commands of the state (manual: true) now, on the selected hosts
  tui      optional terminal UI: pick hosts, review the plan and apply it
  adopt    pick, in the terminal, which variables and lines added by hand on the hosts
           the state manages (names to the state, values to a secrets file) or ignores
  jobs     read, wait for or cancel the detached jobs of apply --detach on the hosts
           (run "nxgans jobs" for help)
  secrets  manage age-encrypted secrets files (run "nxgans secrets" for help)
  version  print the version, git commit and commit date of this build (also -V, -version, --version)
`

// Run executes the CLI and returns the process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) int {
	if len(args) > 0 && (args[0] == "-V" || args[0] == "-version" || args[0] == "--version" || args[0] == "version") {
		fmt.Fprintln(stdout, versionString())
		return ExitOK
	}
	if len(args) > 0 && args[0] == "init" {
		return runInit(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "validate" {
		return runValidate(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "doctor" {
		return runDoctor(ctx, args[1:], stdout, stderr, dial)
	}
	if len(args) > 0 && args[0] == "secrets" {
		return runSecrets(args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "tui" {
		return runTUI(ctx, args[1:], stderr, dial)
	}
	if len(args) > 0 && args[0] == "runner" {
		return runRunner(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "jobs" {
		return runJobs(ctx, args[1:], stdout, stderr, dial)
	}
	if len(args) > 0 && args[0] == "adopt" {
		return runAdopt(ctx, args[1:], stdout, stderr, dial)
	}
	if len(args) == 0 || (args[0] != "plan" && args[0] != "apply" && args[0] != "run") {
		fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	code, detailed, pending := runHosts(ctx, args, stdout, stderr, dial)
	if !detailed {
		return code
	}
	// --detailed-exitcode (plan only), like Terraform: 0 no changes, 2 changes
	// pending, 1 any error (usage and file errors included).
	switch {
	case code != ExitOK:
		return ExitFailed
	case pending:
		return ExitChanges
	}
	return ExitOK
}

// runHosts runs plan, apply or run. It also reports whether plan was asked
// for --detailed-exitcode (also when the arguments are invalid) and whether a
// host has changes pending.
func runHosts(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) (code int, detailed, pending bool) {
	cmd := args[0]
	// "nxgans run" takes command names before or after the flags.
	var names []string
	rest := args[1:]
	if cmd == "run" {
		for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			names, rest = append(names, rest[0]), rest[1:]
		}
	}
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
	parallel := fs.Int("parallel", 1, "run up to `n` hosts at once; each host is printed whole when it finishes, then a summary in inventory order")
	var secretFiles stringList
	fs.Var(&secretFiles, "secrets", "secrets file: plain YAML (mode 0600) or age-encrypted; repeat to layer files, later ones win")
	ageKey := fs.String("age-key", "", "age private key for encrypted secrets (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	detailedFlag := fs.Bool("detailed-exitcode", false, "plan only: exit 0 when no host has changes, 2 when changes are pending, 1 on any error")
	detach := fs.Bool("detach", false, "apply only: launch each host's apply as a job that runs on the host to the end, whatever happens to this connection")
	timeout := fs.Duration("timeout", defaultTimeout, "with --detach: the time limit of each job (45m, 3h); when it runs out the job stops as timeout")
	runnerBinary := fs.String("runner-binary", "", "with --detach: the nxgans binary for the hosts to run their job with (for offline use or another platform)")
	// Known before parsing, so invalid arguments also exit 1 with the flag.
	detailed = cmd == "plan" && askedDetailed(rest)
	if err := fs.Parse(rest); err != nil {
		return ExitUsage, detailed, false
	}
	detailed = cmd == "plan" && *detailedFlag
	if *detailedFlag && cmd != "plan" {
		fmt.Fprintln(stderr, "error: --detailed-exitcode is only for plan")
		return ExitUsage, false, false
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *detach && cmd != "apply" {
		fmt.Fprintln(stderr, "error: --detach is only for apply")
		return ExitUsage, detailed, false
	}
	if *detach && *verbose {
		fmt.Fprintln(stderr, "error: -v does not apply to --detach: the job prints on the host (its log)")
		return ExitUsage, detailed, false
	}
	if !*detach && (set["timeout"] || set["runner-binary"]) {
		fmt.Fprintln(stderr, "error: --timeout and --runner-binary need --detach")
		return ExitUsage, detailed, false
	}
	if *runnerBinary != "" {
		if info, err := os.Stat(*runnerBinary); err != nil || !info.Mode().IsRegular() {
			fmt.Fprintf(stderr, "error: --runner-binary %s is not a file\n", *runnerBinary)
			return ExitUsage, detailed, false
		}
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "error: --timeout must be more than zero")
		return ExitUsage, detailed, false
	}
	if *parallel < 1 {
		fmt.Fprintln(stderr, "error: --parallel must be at least 1")
		return ExitUsage, detailed, false
	}
	if cmd == "run" {
		names = append(names, fs.Args()...)
		if len(names) == 0 {
			fmt.Fprintln(stderr, "error: nxgans run needs the name of a manual command")
			fs.Usage()
			return ExitUsage, detailed, false
		}
	}
	if *inv == "" || *statePath == "" {
		fmt.Fprintln(stderr, "error: -i and -s are required")
		fs.Usage()
		return ExitUsage, detailed, false
	}

	session, err := app.Open(app.Options{Inventory: *inv, State: *statePath, SecretFiles: secretFiles, AgeKeyFile: resolveAgeKeyIf(secretFiles, *ageKey)})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage, detailed, false
	}
	hosts, err := app.SelectHosts(session.Hosts, *only, *group)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage, detailed, false
	}
	if code := setSSHPassword(hosts, *askSSHPass, stderr); code != ExitOK {
		return code, detailed, pending
	}
	if code := setBecomePassword(hosts, *askBecomePass, stderr); code != ExitOK {
		return code, detailed, pending
	}
	states, err := session.Render(hosts)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage, detailed, false
	}
	// Hooks fire for apply (plain and detached), never for plan or run.
	var hookLists [][]hooks.Hook
	if cmd == "apply" {
		if hookLists, err = session.Hooks(hosts); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitUsage, detailed, false
		}
	}
	if cmd == "run" {
		if states, err = app.SelectManual(states, names); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitUsage, detailed, false
		}
	}

	if *detach {
		return runDetach(ctx, hosts, states, hookLists, dial, detachOptions{inventory: *inv, timeout: *timeout, runnerBinary: *runnerBinary, parallel: *parallel}, stdout), false, false
	}

	mode := app.Plan
	report := cmd
	if cmd == "apply" || cmd == "run" {
		mode, report = app.Apply, "apply"
	}
	code = ExitOK
	var guard func(context.Context, nxyaml.Host, ports.Transport) error
	if mode == app.Apply {
		guard = jobGuard // a host whose detached job runs is left to it
	}
	started, ended := now(), map[string]time.Time{}
	printHost := func(w io.Writer, r app.HostResult) {
		ended[r.Host.Name] = now()
		if r.DialErr != nil {
			fmt.Fprintf(w, "  ! connection failed: %v\n", r.DialErr)
		} else if r.Refused != nil {
			fmt.Fprintf(w, "  ! %v\n", r.Refused)
		} else {
			printReport(w, r.Report, report, *verbose)
			if n, _ := changeCount(r.Report, report); n > 0 {
				pending = true
			}
		}
		if r.Failed() {
			code = ExitFailed
		}
	}
	if *parallel == 1 {
		results := app.Execute(ctx, mode, hosts, states, dial, app.Events{
			HostStart: func(h nxyaml.Host) { fmt.Fprintf(stdout, "== %s (%s)\n", h.Name, h.Address) },
			HostDone:  func(r app.HostResult) { printHost(stdout, r) },
			Guard:     guard,
		})
		applyHooks(ctx, results, hookLists, started, ended, stderr)
		return code, detailed, pending
	}
	// Several hosts at once: each host is printed whole when it finishes
	// (HostDone calls never overlap), then a summary in inventory order.
	results := app.ExecuteParallel(ctx, mode, hosts, states, dial, app.Events{
		HostDone: func(r app.HostResult) {
			var b bytes.Buffer
			fmt.Fprintf(&b, "== %s (%s)\n", r.Host.Name, r.Host.Address)
			printHost(&b, r)
			stdout.Write(b.Bytes())
		},
		Guard: guard,
	}, *parallel)
	fmt.Fprintln(stdout, "== summary")
	for _, r := range results {
		if r.DialErr != nil {
			fmt.Fprintf(stdout, "%s: connection failed\n", r.Host.Name)
		} else if r.Refused != nil {
			fmt.Fprintf(stdout, "%v\n", r.Refused)
		} else {
			fmt.Fprintln(stdout, reportSummary(r.Report, report))
		}
	}
	applyHooks(ctx, results, hookLists, started, ended, stderr)
	return code, detailed, pending
}

// becomePassword reads NXGANS_BECOME_PASS or, with ask, prompts once.
func becomePassword(ask bool, stderr io.Writer) (string, int) {
	password := os.Getenv("NXGANS_BECOME_PASS")
	if password == "" && ask {
		var err error
		if password, err = promptPassword("BECOME password (sudo): "); err != nil {
			fmt.Fprintln(stderr, "error: reading password:", err)
			return "", ExitUsage
		}
		if password == "" {
			fmt.Fprintln(stderr, "error: empty sudo password")
			return "", ExitUsage
		}
	}
	return password, ExitOK
}

// resolveAgeKeyIf only looks for an age key when secrets files are given.
func resolveAgeKeyIf(secretFiles []string, flagValue string) string {
	if len(secretFiles) == 0 {
		return ""
	}
	return app.ResolveAgeKey(flagValue)
}

// startTUI runs the terminal UI; replaced in tests.
var startTUI = tui.Run

// runTUI loads the files like plan and apply, asks for passwords before the
// interface takes the terminal, and hands every inventory host to the TUI.
func runTUI(ctx context.Context, args []string, stderr io.Writer, dial Dialer) int {
	fs := flag.NewFlagSet("nxgans tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	statePath := fs.String("s", "", "desired state file (required)")
	askSSHPass := fs.Bool("ask-ssh-pass", false, "prompt once for the SSH login password used for every host (or set NXGANS_SSH_PASS)")
	askBecomePass := fs.Bool("ask-become-pass", false, "prompt once for the sudo password used by hosts with become (or set NXGANS_BECOME_PASS)")
	var secretFiles stringList
	fs.Var(&secretFiles, "secrets", "secrets file: plain YAML (mode 0600) or age-encrypted; repeat to layer files, later ones win")
	ageKey := fs.String("age-key", "", "age private key for encrypted secrets (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *inv == "" || *statePath == "" {
		fmt.Fprintln(stderr, "error: -i and -s are required")
		fs.Usage()
		return ExitUsage
	}
	opts := app.Options{Inventory: *inv, State: *statePath, SecretFiles: secretFiles, AgeKeyFile: resolveAgeKeyIf(secretFiles, *ageKey)}
	session, err := app.Open(opts)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	if code := setSSHPassword(session.Hosts, *askSSHPass, stderr); code != ExitOK {
		return code
	}
	sshPass := os.Getenv("NXGANS_SSH_PASS")
	if len(session.Hosts) > 0 {
		sshPass = session.Hosts[0].SSHPassword
	}
	// An inventory edit may add hosts with become, so the sudo password is
	// read (and, with --ask-become-pass, asked) even when no host uses it yet.
	becomePass, code := becomePassword(*askBecomePass, stderr)
	if code != ExitOK {
		return code
	}
	setPasswords(session.Hosts, sshPass, becomePass)
	// The TUI loads the session again from an edited copy of the inventory;
	// passwords entered once are given to those hosts without prompting.
	load := func(inventory string) (*app.Session, error) {
		if inventory == *inv && session != nil {
			s := session
			session = nil // already loaded at start; reopen from now on
			return s, nil
		}
		o := opts
		o.Inventory = inventory
		s, err := app.Open(o)
		if err != nil {
			return nil, err
		}
		setPasswords(s.Hosts, sshPass, becomePass)
		return s, nil
	}
	if err := startTUI(ctx, tui.Config{Inventory: *inv, Load: load, Dial: dial, Guard: jobGuard}); err != nil {
		fmt.Fprintln(stderr, "error:", err) // ErrApplyFailed included: exit 1 like plan/apply
		return ExitFailed
	}
	return ExitOK
}

// setPasswords gives every host the SSH password and hosts with become the
// sudo password.
func setPasswords(hosts []nxyaml.Host, ssh, become string) {
	for i := range hosts {
		hosts[i].SSHPassword = ssh
		if hosts[i].Become {
			hosts[i].BecomePassword = become
		}
	}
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
	if password != "" {
		warnUnusableKeys(hosts, stderr)
	}
	return ExitOK
}

// warnUnusableKeys tells, once per key file, when a key cannot be used: with a
// password the login silently falls back to it, which can hide a wrong key
// path or a passphrase-protected key. A missing key is normal before it is
// installed and is not reported.
func warnUnusableKeys(hosts []nxyaml.Host, stderr io.Writer) {
	fallback := "the SSH password"
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		fallback = "the keys of ssh-agent (SSH_AUTH_SOCK), then the SSH password"
	}
	seen := map[string]bool{}
	for _, h := range hosts {
		if seen[h.KeyFile] {
			continue
		}
		seen[h.KeyFile] = true
		if err := nxssh.UnusableKey(h.KeyFile); err != nil {
			fmt.Fprintf(stderr, "warning: ssh key %s cannot be used (%v); hosts using it log in with %s\n", h.KeyFile, err, fallback)
		}
	}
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
	password, code := becomePassword(ask, stderr)
	if code != ExitOK {
		return code
	}
	for i := range hosts {
		if hosts[i].Become {
			hosts[i].BecomePassword = password
		}
	}
	return ExitOK
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func printReport(w io.Writer, rep domain.HostReport, cmd string, verbose bool) {
	n, failed := 0, 0
	for _, r := range rep.Resources {
		if r.Err != nil {
			failed++
			fmt.Fprintf(w, "  ! %s: %s\n", r.Resource, strings.TrimPrefix(r.Err.Error(), r.Resource+": "))
		}
		for _, note := range r.Notes {
			fmt.Fprintf(w, "  ? %s: %s\n", r.Resource, note) // not a change: not counted
		}
		for _, c := range r.Changes {
			if r.Err != nil && cmd == "apply" {
				continue // already reported as failed
			}
			n++
			fmt.Fprintf(w, "  ~ %s: %s\n", r.Resource, c.Summary)
			if verbose {
				for _, u := range c.Uploads {
					if u.Command != "" { // the writer sets the permissions (Windows)
						fmt.Fprintf(w, "      upload %s (%d bytes)\n", u.Path, len(u.Content))
						continue
					}
					fmt.Fprintf(w, "      upload %s (%d bytes, mode %04o)\n", u.Path, len(u.Content), u.Mode)
				}
				for _, line := range c.Commands {
					fmt.Fprintf(w, "      $ %s\n", line)
				}
			}
		}
	}
	fmt.Fprintln(w, summaryLine(rep.Host, n, failed, cmd))
}

// reportSummary is the last line printReport prints for rep.
func reportSummary(rep domain.HostReport, cmd string) string {
	n, failed := changeCount(rep, cmd)
	return summaryLine(rep.Host, n, failed, cmd)
}

// changeCount counts the changes and the failed resources of rep as
// printReport does: in apply, the changes of a failed resource are not counted.
func changeCount(rep domain.HostReport, cmd string) (n, failed int) {
	for _, r := range rep.Resources {
		if r.Err != nil {
			failed++
			if cmd == "apply" {
				continue
			}
		}
		n += len(r.Changes)
	}
	return n, failed
}

// askedDetailed reports whether args set --detailed-exitcode (or
// -detailed-exitcode, with or without a true value), before the flags are
// parsed.
func askedDetailed(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if name != "detailed-exitcode" || !strings.HasPrefix(a, "-") {
			continue
		}
		if !hasValue {
			return true
		}
		b, err := strconv.ParseBool(value)
		return err == nil && b
	}
	return false
}

func summaryLine(host string, n, failed int, cmd string) string {
	verb := "pending"
	if cmd == "apply" {
		verb = "applied"
	}
	switch {
	case n == 0 && failed == 0:
		return host + ": no changes"
	case failed > 0:
		return fmt.Sprintf("%s: %d change(s) %s, %d resource(s) failed", host, n, verb, failed)
	default:
		return fmt.Sprintf("%s: %d change(s) %s", host, n, verb)
	}
}
