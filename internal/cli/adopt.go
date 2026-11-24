package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/adopt"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// stdinTerminal reports whether stdin is a terminal; replaced in tests.
var stdinTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// errNoAnswer stops adopt when stdin ends before every question is answered.
var errNoAnswer = errors.New("no answer (end of input); nothing was written")

// secretsOutput is the secrets file adopt writes and how to write it.
type secretsOutput struct {
	path       string
	exists     bool
	encrypted  bool
	ageKey     string
	recipients []string
}

// runAdopt reads every selected host, asks what to do with each variable and
// line the state does not manage, and writes the state files and the secrets
// file only after a final confirmation. It never writes on a host.
func runAdopt(ctx context.Context, args []string, stdout, stderr io.Writer, dial Dialer) int {
	fs := flag.NewFlagSet("nxgans adopt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage, "\nFlags:\n"); fs.PrintDefaults() }
	inv := fs.String("i", "", "inventory file (required)")
	statePath := fs.String("s", "", "desired state file (required)")
	only := fs.String("host", "", "only read this inventory host")
	group := fs.String("group", "", "only read the hosts of this inventory group")
	askSSHPass := fs.Bool("ask-ssh-pass", false, "prompt once for the SSH login password used for every host (or set NXGANS_SSH_PASS)")
	askBecomePass := fs.Bool("ask-become-pass", false, "prompt once for the sudo password used by hosts with become (or set NXGANS_BECOME_PASS)")
	var secretFiles stringList
	fs.Var(&secretFiles, "secrets", "secrets file the state already uses; repeat to layer files, later ones win")
	ageKey := fs.String("age-key", "", "age private key for encrypted secrets (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	secretsOut := fs.String("secrets-out", "", "secrets file to add the values to (default: the last --secrets, else secrets.yaml next to the state file)")
	project := fs.String("project", "", "key level after the host: <host>.<project>.NAME")
	perFile := fs.Bool("project-per-file", false, "use as project the name of the state file that holds each entry, without its extension")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}
	if *inv == "" || *statePath == "" {
		fmt.Fprintln(stderr, "error: -i and -s are required")
		fs.Usage()
		return ExitUsage
	}
	if *project != "" && *perFile {
		fmt.Fprintln(stderr, "error: --project and --project-per-file cannot be combined")
		return ExitUsage
	}
	if *project != "" {
		if err := adopt.CheckProject(*project); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitUsage
		}
	}
	if !stdinTerminal() {
		fmt.Fprintln(stderr, "error: nxgans adopt asks questions; run it in a terminal")
		return ExitUsage
	}
	out, code := adoptOutput(*secretsOut, secretFiles, *statePath, *ageKey, stderr)
	if code != ExitOK {
		return code
	}

	session, err := app.Open(app.Options{Inventory: *inv, State: *statePath, SecretFiles: secretFiles, AgeKeyFile: resolveAgeKeyIf(secretFiles, *ageKey)})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	hosts, err := app.SelectHosts(session.Hosts, *only, *group)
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
	entries, err := session.AdoptEntries(hosts)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	readings, err := readHosts(ctx, hosts, entries, dial, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\nadopt reads every host, so the values it adopts work on all of them; nothing was written\n", err)
		return ExitFailed
	}
	if len(hosts) == 0 {
		fmt.Fprintln(stdout, "Nothing to adopt: no hosts.")
		return ExitOK
	}
	files := adopt.Collect(entries[0], readings)
	if len(files) == 0 {
		fmt.Fprintln(stdout, "Nothing to adopt: every variable and line is managed or ignored.")
		return ExitOK
	}
	if len(hosts) < len(session.Hosts) {
		fmt.Fprintf(stdout, "Note: %s of %d hosts read; what you manage on every host is written with only: for the hosts read.\n", plural(len(hosts), "host"), len(session.Hosts))
	}
	if err := askItems(files, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}

	opts := adopt.Options{Project: *project, PerFile: *perFile, Template: map[string]templating.Host{}}
	for _, h := range session.Hosts {
		opts.Hosts = append(opts.Hosts, h.Name)
	}
	for _, h := range hosts {
		opts.Template[h.Name] = app.TemplateHost(h)
	}
	result, err := adopt.Build(files, opts)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	add, err := newSecrets(ctx, out, result.Secrets)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if len(result.States) == 0 && len(add) == 0 {
		fmt.Fprintln(stdout, "Nothing to write: every item was skipped.")
		return ExitOK
	}
	fmt.Fprintln(stdout, "\nChanges:")
	for _, l := range result.Summary {
		fmt.Fprintln(stdout, "  "+l)
	}
	if len(add) > 0 {
		keys := make([]string, len(add))
		for i, e := range add {
			keys[i] = strings.Join(e.Key, ".")
		}
		fmt.Fprintf(stdout, "  %s: add %s: %s\n", out.path, plural(len(add), "key"), strings.Join(keys, ", "))
	}
	answer, err := readAnswer(stdout, "Write these changes? [y/N]: ")
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if answer != "y" && answer != "yes" {
		fmt.Fprintln(stdout, "Nothing was written.")
		return ExitOK
	}
	return writeAdopted(out, add, result.States, stdout, stderr)
}

// adoptOutput picks the secrets file (S8) and, for an age-encrypted one, its
// key and recipients, before any host is read.
func adoptOutput(flagOut string, secretFiles []string, statePath, ageKey string, stderr io.Writer) (secretsOutput, int) {
	out := secretsOutput{path: flagOut}
	switch {
	case out.path != "":
	case len(secretFiles) > 0:
		out.path = secretFiles[len(secretFiles)-1]
	default:
		out.path = filepath.Join(filepath.Dir(statePath), "secrets.yaml")
	}
	data, err := os.ReadFile(out.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		fmt.Fprintln(stderr, "error: secrets file:", err)
		return out, ExitUsage
	default:
		out.exists = true
	}
	out.encrypted = strings.HasSuffix(out.path, ".age") || (out.exists && agecrypt.IsEncrypted(data))
	if !out.encrypted {
		return out, ExitOK
	}
	out.ageKey = app.ResolveAgeKey(ageKey)
	if _, err := os.Stat(filepath.Join(filepath.Dir(out.path), recipientsFileName)); err != nil {
		fmt.Fprintf(stderr, "error: secrets file %s: no recipients to encrypt it again for (create %s next to it)\n", out.path, recipientsFileName)
		return out, ExitUsage
	}
	recipients, code := recipientsFor(out.path, nil, nil, stderr)
	out.recipients = recipients
	return out, code
}

// readHosts reads, on every host, each env_files file and the file of each
// reporting block. One host that cannot be read stops adopt (S2a).
func readHosts(ctx context.Context, hosts []nxyaml.Host, entries [][]nxyaml.AdoptEntry, dial Dialer, stdout io.Writer) ([]adopt.Reading, error) {
	var readings []adopt.Reading
	for i, h := range hosts {
		fmt.Fprintf(stdout, "reading %s (%s)\n", h.Name, h.Address)
		t, err := dial(ctx, h)
		if err != nil {
			return nil, fmt.Errorf("host %s: connection failed: %w", h.Name, err)
		}
		for _, e := range entries[i] {
			var text string
			switch r := e.Resource.(type) {
			case modules.EnvFile:
				text, err = r.Current(ctx, t)
			case modules.Block:
				if !r.Report {
					continue
				}
				text, err = r.Current(ctx, t)
			default:
				continue
			}
			if err != nil {
				t.Close()
				return nil, fmt.Errorf("host %s: %w", h.Name, err)
			}
			readings = append(readings, adopt.Reading{Host: h.Name, Entry: e, Text: text})
		}
		t.Close()
	}
	return readings, nil
}

// choice is one answer of a question.
type choice struct {
	letter, word string
	answer       adopt.Answer
}

// askItems asks, per file and per item, what to do (L36).
func askItems(files []*adopt.File, stdout, stderr io.Writer) error {
	for _, f := range files {
		fmt.Fprintf(stdout, "\n%s (%s in %s), read on %s:\n", f.Entry.Path, f.Section, f.Entry.File, strings.Join(f.Hosts, ", "))
		for _, it := range f.Items {
			if err := askItem(f, it, stdout, stderr); err != nil {
				return err
			}
		}
	}
	return nil
}

func askItem(f *adopt.File, it *adopt.Item, stdout, stderr io.Writer) error {
	var lacking []string
	for _, h := range f.Hosts {
		if !contains(it.Hosts, h) {
			lacking = append(lacking, h)
		}
	}
	label := it.Name
	switch {
	case it.Name == "":
		label = fmt.Sprintf("line %q", it.Line)
	case f.Section == "blocks":
		label = "SetEnv " + it.Name
	}
	where := "on " + strings.Join(it.Hosts, ", ")
	if len(lacking) > 0 {
		where += " only (not on " + strings.Join(lacking, ", ") + ")"
	}
	if it.NeedsValue() && len(it.Hosts) > 1 {
		if it.SameValue() {
			where += ", same value"
		} else {
			where += ", values differ"
		}
	}
	fmt.Fprintf(stdout, "  %s %s\n", label, where)
	var choices []choice
	switch {
	case it.Unmanageable != "":
		fmt.Fprintf(stdout, "    it cannot be managed: %s\n", it.Unmanageable)
	case len(lacking) == 0:
		choices = append(choices, choice{"m", "manage", adopt.Every})
	default:
		choices = append(choices, choice{"e", "every host", adopt.Every}, choice{"o", "only " + strings.Join(it.Hosts, ", "), adopt.Only})
	}
	if it.Unignorable != "" {
		fmt.Fprintf(stdout, "    it cannot be ignored: %s\n", it.Unignorable)
	} else {
		choices = append(choices, choice{"i", "ignore", adopt.Ignore})
	}
	if len(choices) == 0 {
		fmt.Fprintln(stdout, "    left as it is")
		return nil
	}
	choices = append(choices, choice{"s", "skip", adopt.Skip})
	answer, err := ask(choices, stdout)
	if err != nil {
		return err
	}
	it.Answer = answer
	if answer != adopt.Every || !it.NeedsValue() {
		return nil
	}
	for _, h := range lacking {
		v, err := askValue(f, it, h, stderr)
		if err != nil {
			return err
		}
		it.Extra[h] = v
	}
	return nil
}

// ask shows the choices and reads one, again until it is valid.
func ask(choices []choice, stdout io.Writer) (adopt.Answer, error) {
	words, letters := make([]string, len(choices)), make([]string, len(choices))
	for i, c := range choices {
		words[i], letters[i] = c.word, c.letter
	}
	prompt := fmt.Sprintf("    %s? [%s]: ", joinOr(words), strings.Join(letters, "/"))
	for {
		a, err := readAnswer(stdout, prompt)
		if err != nil {
			return adopt.Skip, err
		}
		for _, c := range choices {
			if a == c.letter || a == c.word || (c.answer == adopt.Only && a == "only") {
				return c.answer, nil
			}
		}
		fmt.Fprintf(stdout, "    please answer %s\n", joinOr(letters))
	}
}

// askValue reads, without echo, the value of an item for a host that lacks it.
func askValue(f *adopt.File, it *adopt.Item, host string, stderr io.Writer) (string, error) {
	for {
		v, err := promptPassword(fmt.Sprintf("    value of %s for %s (hidden): ", it.Name, host))
		if err != nil {
			return "", errNoAnswer
		}
		if f.Section == "blocks" {
			if _, err := modules.SetEnvValue(it.Name, v); err != nil {
				fmt.Fprintln(stderr, "   ", err)
				continue
			}
		}
		return v, nil
	}
}

// readAnswer prints prompt and reads one line from stdin, lower case.
func readAnswer(stdout io.Writer, prompt string) (string, error) {
	fmt.Fprint(stdout, prompt)
	line, err := pipedStdin().ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(stdout)
		return "", errNoAnswer
	}
	return strings.ToLower(strings.TrimSpace(line)), nil
}

// newSecrets returns the entries that are not in the output file yet, and
// refuses one that is there with another value (S7) before anything is
// written.
func newSecrets(ctx context.Context, out secretsOutput, entries []secretsfile.Entry) ([]secretsfile.Entry, error) {
	if !out.exists || len(entries) == 0 {
		return entries, nil
	}
	store, err := secretsfile.LoadWith(secretsfile.Options{AgeKeyFile: out.ageKey}, out.path)
	if err != nil {
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	var add []secretsfile.Entry
	for _, e := range entries {
		key := strings.Join(e.Key, ".")
		v, err := store.Secret(ctx, key)
		switch {
		case err != nil:
			add = append(add, e)
		case v != e.Value:
			return nil, fmt.Errorf("key %s already exists in %s with another value; nothing was written", key, out.path)
		}
	}
	return add, nil
}

// writeAdopted adds the secrets first (all or nothing), then saves each state
// file, and says what was and was not written when a step fails.
func writeAdopted(out secretsOutput, add []secretsfile.Entry, states []*nxyaml.StateFile, stdout, stderr io.Writer) int {
	if len(add) > 0 {
		n, err := secretsfile.Add(out.path, add, secretsfile.AddOptions{AgeKeyFile: out.ageKey, Recipients: out.recipients})
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\nNothing was written.\n", err)
			return ExitFailed
		}
		fmt.Fprintf(stdout, "Wrote %s (%s added).\n", out.path, plural(n, "key"))
	}
	for i, s := range states {
		if err := s.Save(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			var written, missing []string
			if len(add) > 0 {
				written = append(written, out.path)
			}
			for j, x := range states {
				if j < i {
					written = append(written, x.Path())
				} else {
					missing = append(missing, x.Path())
				}
			}
			if len(written) > 0 {
				fmt.Fprintf(stderr, "Written: %s.\n", strings.Join(written, ", "))
			}
			fmt.Fprintf(stderr, "Not written: %s.\n", strings.Join(missing, ", "))
			return ExitFailed
		}
		fmt.Fprintf(stdout, "Wrote %s.\n", s.Path())
	}
	if len(add) > 0 {
		fmt.Fprintf(stdout, "Pass %s with --secrets to plan and apply.\n", out.path)
	}
	return ExitOK
}

func joinOr(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " or " + words[len(words)-1]
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
