package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"filippo.io/age"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	"github.com/NexuraGrid/nxgans/internal/app"
)

const recipientsFileName = ".age-recipients"

// secretsEdit decrypts a file into a private temp file, opens the editor,
// validates the result and re-encrypts it when it changed.
func secretsEdit(args []string, stderr io.Writer) int {
	fs := newFlags("edit", stderr)
	keyFlag := fs.String("age-key", "", "age private key")
	var r, rFiles stringList
	fs.Var(&r, "r", "recipient public key (repeatable)")
	fs.Var(&rFiles, "R", "recipients file (repeatable)")
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	file := fs.Arg(0)
	recipients, code := recipientsFor(file, r, rFiles, stderr)
	if code != ExitOK {
		return code
	}
	ids, plain, code := decryptFile(*keyFlag, file, stderr)
	if code != ExitOK {
		return code
	}

	// Remove the plaintext even if the session dies while the editor is open
	// (a dropped SSH connection sends SIGHUP). Only SIGKILL cannot be handled.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sigs)

	dir, err := os.MkdirTemp("", "nxgans-edit-*") // 0700
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	defer os.RemoveAll(dir) // never leave plaintext behind
	tmp := filepath.Join(dir, strings.TrimSuffix(filepath.Base(file), ".age"))
	if !strings.HasSuffix(tmp, ".yaml") && !strings.HasSuffix(tmp, ".yml") {
		tmp += ".yaml" // editor syntax highlighting
	}
	if err := os.WriteFile(tmp, plain, 0o600); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}

	if err := runEditor(tmp, sigs); err != nil {
		fmt.Fprintf(stderr, "error: editor: %v; %s was not changed\n", err, file)
		return ExitFailed
	}
	edited, err := os.ReadFile(tmp)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if bytes.Equal(edited, plain) {
		fmt.Fprintf(stderr, "no changes; %s left as is\n", file)
		return ExitOK
	}
	if len(bytes.TrimSpace(edited)) == 0 {
		fmt.Fprintf(stderr, "error: edited file is empty; aborting, %s was not changed\n", file)
		return ExitFailed
	}
	if err := secretsfile.Validate(edited); err != nil {
		fmt.Fprintf(stderr, "error: edited content is invalid: %v; %s was not changed\n", err, file)
		return ExitFailed
	}
	warnIfLockedOut(ids, recipients, file, stderr)
	if code := encryptTo(file, edited, recipients, stderr); code != ExitOK {
		return code
	}
	fmt.Fprintf(stderr, "updated %s for %d recipient(s)\n", file, len(recipients))
	return ExitOK
}

// secretsRekey re-encrypts files for the current recipients.
func secretsRekey(args []string, stderr io.Writer) int {
	fs := newFlags("rekey", stderr)
	keyFlag := fs.String("age-key", "", "age private key")
	var r, rFiles stringList
	fs.Var(&r, "r", "recipient public key (repeatable)")
	fs.Var(&rFiles, "R", "recipients file (repeatable)")
	if fs.Parse(args) != nil || fs.NArg() == 0 {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	for _, file := range fs.Args() {
		recipients, code := recipientsFor(file, r, rFiles, stderr)
		if code != ExitOK {
			return code
		}
		ids, plain, code := decryptFile(*keyFlag, file, stderr)
		if code != ExitOK {
			return code
		}
		warnIfLockedOut(ids, recipients, file, stderr)
		if code := encryptTo(file, plain, recipients, stderr); code != ExitOK {
			return code
		}
		fmt.Fprintf(stderr, "rekeyed %s for %d recipient(s)\n", file, len(recipients))
	}
	return ExitOK
}

// recipientsFor returns -r/-R recipients, or the .age-recipients file next to file.
func recipientsFor(file string, r, rFiles []string, stderr io.Writer) ([]string, int) {
	files := rFiles
	if len(r) == 0 && len(rFiles) == 0 {
		def := filepath.Join(filepath.Dir(file), recipientsFileName)
		if _, err := os.Stat(def); err != nil {
			fmt.Fprintf(stderr, "error: no recipients: pass -r/-R or create %s\n", def)
			return nil, ExitUsage
		}
		files = []string{def}
	}
	recipients := append([]string{}, r...)
	for _, f := range files {
		list, err := readRecipientsFile(f)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return nil, ExitFailed
		}
		recipients = append(recipients, list...)
	}
	return recipients, ExitOK
}

func readRecipientsFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 && line[0] != '#' {
			out = append(out, string(line))
		}
	}
	return out, nil
}

func decryptFile(keyFlag, file string, stderr io.Writer) ([]age.Identity, []byte, int) {
	key := app.ResolveAgeKey(keyFlag)
	if key == "" {
		fmt.Fprintln(stderr, "error: no age key (use --age-key, NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
		return nil, nil, ExitUsage
	}
	ids, err := agecrypt.LoadIdentities(key)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return nil, nil, ExitFailed
	}
	data, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return nil, nil, ExitFailed
	}
	if !agecrypt.IsEncrypted(data) {
		fmt.Fprintf(stderr, "error: %s is not an age-encrypted file\n", file)
		return nil, nil, ExitFailed
	}
	plain, err := agecrypt.Decrypt(data, ids)
	if err != nil {
		fmt.Fprintf(stderr, "error: cannot decrypt %s: %v\n", file, err)
		return nil, nil, ExitFailed
	}
	return ids, plain, ExitOK
}

// encryptTo encrypts plain for recipients and atomically replaces file.
func encryptTo(file string, plain []byte, recipients []string, stderr io.Writer) int {
	enc, err := agecrypt.Encrypt(plain, recipients)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if err := writeAtomic(file, enc, 0o644); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	return ExitOK
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".nxgans-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// runEditor opens path with $VISUAL, then $EDITOR, then vi. Like git, the
// command runs through sh, so it may include arguments or quoted paths
// ("code --wait", "'/my dir/editor'"). A signal on sigs stops the editor.
func runEditor(path string, sigs <-chan os.Signal) error {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if strings.TrimSpace(editor) == "" {
		editor = "vi"
	}
	// exec replaces sh with the editor, so a forwarded signal reaches it.
	cmd := exec.Command("sh", "-c", "exec "+editor+` "$@"`, "sh", path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case sig := <-sigs:
		_ = cmd.Process.Signal(sig)
		<-done
		return fmt.Errorf("interrupted (%s)", signalName(sig))
	}
}

func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGHUP:
		return "SIGHUP: session closed"
	case syscall.SIGTERM:
		return "SIGTERM"
	case os.Interrupt:
		return "SIGINT"
	}
	return sig.String()
}

// warnIfLockedOut warns when none of the user's own keys is a recipient:
// after writing, the user could no longer decrypt the file.
func warnIfLockedOut(ids []age.Identity, recipients []string, file string, stderr io.Writer) {
	listed := map[string]bool{}
	for _, r := range recipients {
		listed[strings.TrimSpace(r)] = true
	}
	for _, id := range ids {
		if x, ok := id.(*age.X25519Identity); ok && listed[x.Recipient().String()] {
			return
		}
	}
	fmt.Fprintf(stderr, "warning: your age key is not among the recipients of %s; you will not be able to decrypt it\n", file)
}
