package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// runValidate loads and renders the files like plan does, without connecting
// to any host.
func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("nxgans validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	statePath := fs.String("s", "", "desired state file (required)")
	only := fs.String("host", "", "only check this inventory host")
	group := fs.String("group", "", "only check the hosts of this inventory group")
	var secretFiles stringList
	fs.Var(&secretFiles, "secrets", "secrets file: plain YAML (mode 0600) or age-encrypted; repeat to layer files, later ones win")
	ageKey := fs.String("age-key", "", "age private key for encrypted secrets (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected argument %q (use --host to pick one host)\n", fs.Arg(0))
		return ExitUsage
	}
	if *inv == "" || *statePath == "" {
		fmt.Fprintln(stderr, "error: -i and -s are required")
		fs.Usage()
		return ExitUsage
	}
	session, err := app.Open(app.Options{Inventory: *inv, State: *statePath, SecretFiles: secretFiles, AgeKeyFile: resolveAgeKeyIf(secretFiles, *ageKey)})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	hosts, err := app.SelectHosts(session.Hosts, *only, *group)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	states, err := session.Render(hosts)
	if err == nil {
		_, err = session.Hooks(hosts)
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	for i, h := range hosts {
		if err := checkResources(states[i]); err != nil {
			fmt.Fprintf(stderr, "error: host %s: %v\n", h.Name, err)
			return ExitFailed
		}
	}
	for i, h := range hosts {
		fmt.Fprintf(stdout, "%s: %d resource(s)\n", h.Name, len(states[i]))
	}
	fmt.Fprintf(stdout, "ok: %d host(s), nothing was contacted\n", len(hosts))
	return ExitOK
}

// checkResources runs the checks each resource makes before it asks the host
// anything: an error of a plan that never used the transport is about the
// files. What needs the host is left to plan.
func checkResources(resources []ports.Resource) error {
	for _, r := range resources {
		t := &offline{}
		if _, err := r.Plan(context.Background(), t); err != nil && !t.used {
			return err
		}
	}
	return nil
}

// offline is a transport that reaches nothing and notes that it was asked.
type offline struct{ used bool }

var errOffline = errors.New("validate does not connect to hosts")

func (o *offline) Run(context.Context, string) (ports.Output, error) {
	o.used = true
	return ports.Output{}, errOffline
}

func (o *offline) RunInput(context.Context, string, []byte) (ports.Output, error) {
	o.used = true
	return ports.Output{}, errOffline
}

func (o *offline) Close() error { return nil }

// runDoctor connects to every selected host, which checks SSH, the host key,
// the login and sudo, and says how to fix what fails. It changes nothing.
func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) int {
	fs := flag.NewFlagSet("nxgans doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	only := fs.String("host", "", "only check this inventory host")
	group := fs.String("group", "", "only check the hosts of this inventory group")
	askSSHPass := fs.Bool("ask-ssh-pass", false, "prompt once for the SSH login password used for every host (or set NXGANS_SSH_PASS)")
	askBecomePass := fs.Bool("ask-become-pass", false, "prompt once for the sudo password used by hosts with become (or set NXGANS_BECOME_PASS)")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected argument %q (use --host to pick one host)\n", fs.Arg(0))
		return ExitUsage
	}
	if *inv == "" {
		fmt.Fprintln(stderr, "error: -i is required")
		fs.Usage()
		return ExitUsage
	}
	all, err := nxyaml.LoadInventory(*inv)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	hosts, err := app.SelectHosts(all, *only, *group)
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
	code := ExitOK
	for _, h := range hosts {
		fmt.Fprintf(stdout, "== %s (%s)\n", h.Name, h.Address)
		if err := checkHost(ctx, h, dial); err != nil {
			fmt.Fprintf(stdout, "  ! %v\n  fix: %s\n", err, hint(h, err))
			code = ExitFailed
			continue
		}
		checked := "ssh, host key, login"
		if h.Become {
			checked += ", sudo"
		}
		fmt.Fprintf(stdout, "  ok: %s\n", checked)
	}
	return code
}

// checkHost connects to h and runs a command that does nothing.
func checkHost(ctx context.Context, h nxyaml.Host, dial Dialer) error {
	t, err := dial(ctx, h)
	if err != nil {
		return err
	}
	defer t.Close()
	probe := "true"
	if h.OS == nxyaml.OSWindows {
		probe = "exit 0"
	}
	out, err := t.Run(ctx, probe)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("the host cannot run commands (exit %d): %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// hint says what to do about a connection error of h.
func hint(h nxyaml.Host, err error) string {
	msg := err.Error()
	has := func(s string) bool { return strings.Contains(msg, s) }
	switch {
	case errors.Is(err, become.ErrAuth):
		return "run with --ask-become-pass, or allow " + h.User + " to use sudo without a password"
	case has("knownhosts: key is unknown"):
		return fmt.Sprintf("read the host key: ssh-keyscan -p %d %s > nxgans.hostkey && ssh-keygen -lf nxgans.hostkey ; only if the fingerprint is the server's, then: cat nxgans.hostkey >> %s", h.Port, h.Address, h.KnownHostsFile)
	case has("knownhosts: key mismatch"):
		name := h.Address // known_hosts names another port as [address]:port
		if h.Port != 22 {
			name = fmt.Sprintf("'[%s]:%d'", h.Address, h.Port)
		}
		return fmt.Sprintf("the host key changed; only if you expected it (reinstalled server): ssh-keygen -f %s -R %s", h.KnownHostsFile, name)
	case has("load known_hosts"):
		return "create the file: touch " + h.KnownHostsFile + ", then add the host key with ssh-keyscan"
	case has("unable to authenticate"), has("password was rejected"):
		return fmt.Sprintf("install your public key on the host (ssh-copy-id -p %d -i %s.pub %s@%s) or run with --ask-ssh-pass", h.Port, h.KeyFile, h.User, h.Address)
	case has("read ssh key"), has("parse ssh key"):
		return "set key: in the inventory to an existing private key, or load it in ssh-agent (ssh-add)"
	case has("dial "), has("timed out"), has("proxy_command"):
		return "check address and port in the inventory, that the server is up and that a firewall allows SSH"
	}
	return fmt.Sprintf("try by hand to see more: ssh -v -p %d %s@%s", h.Port, h.User, h.Address)
}
