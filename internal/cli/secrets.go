package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	"github.com/NexuraGrid/nxgans/internal/adapters/secretsfile"
	"github.com/NexuraGrid/nxgans/internal/app"
)

const secretsUsage = `Usage:
  nxgans secrets keygen [-o <key file>]
      create an age private key (default ~/.config/nxgans/age.key, mode 0600)
      and print its public key (recipient)
  nxgans secrets encrypt (-r <age1...> | -R <recipients file>)... -o <out.age> <plain.yaml>
      validate a plain secrets file and encrypt it for the recipients
  nxgans secrets decrypt [--age-key <key file>] <file.age>
      print the decrypted file to stdout
  nxgans secrets edit [--age-key <key file>] [-r <age1...> | -R <recipients file>]... <file.age>
      decrypt into a private temp file, open $VISUAL/$EDITOR, validate and re-encrypt if changed
  nxgans secrets rekey [--age-key <key file>] [-r <age1...> | -R <recipients file>]... <file.age>...
      re-encrypt files for the current recipients (e.g. after adding or removing a person)

  edit and rekey default to the .age-recipients file next to each file. rekey stops at the
  first file it cannot rekey; files before it are already rekeyed (each is reported).
`

func runSecrets(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	switch args[0] {
	case "keygen":
		return secretsKeygen(args[1:], stdout, stderr)
	case "encrypt":
		return secretsEncrypt(args[1:], stderr)
	case "decrypt":
		return secretsDecrypt(args[1:], stdout, stderr)
	case "edit":
		return secretsEdit(args[1:], stderr)
	case "rekey":
		return secretsRekey(args[1:], stderr)
	}
	fmt.Fprint(stderr, secretsUsage)
	return ExitUsage
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("nxgans secrets "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, secretsUsage) }
	return fs
}

func secretsKeygen(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("keygen", stderr)
	out := fs.String("o", app.DefaultAgeKey(), "key file to create")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *out == "" {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o700); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	recipient, err := agecrypt.WriteNewIdentity(*out)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	fmt.Fprintln(stdout, recipient)
	fmt.Fprintf(stderr, "created %s; share the public key above, never the key file\n", *out)
	return ExitOK
}

func secretsEncrypt(args []string, stderr io.Writer) int {
	fs := newFlags("encrypt", stderr)
	var recipients, recipientFiles stringList
	fs.Var(&recipients, "r", "recipient public key (repeatable)")
	fs.Var(&recipientFiles, "R", "file with one recipient per line (repeatable)")
	out := fs.String("o", "", "encrypted output file")
	if fs.Parse(args) != nil || fs.NArg() != 1 || *out == "" || len(recipients)+len(recipientFiles) == 0 {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	if sameFile(*out, fs.Arg(0)) {
		fmt.Fprintln(stderr, "error: -o must differ from the input file")
		return ExitUsage
	}
	for _, f := range recipientFiles {
		list, err := readRecipientsFile(f)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitFailed
		}
		recipients = append(recipients, list...)
	}
	plain, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if agecrypt.IsEncrypted(plain) {
		fmt.Fprintf(stderr, "error: %s is already encrypted\n", fs.Arg(0))
		return ExitFailed
	}
	// Refuse to encrypt a file nxgans could not read later.
	if err := secretsfile.Validate(plain); err != nil {
		fmt.Fprintf(stderr, "error: %s: %v\n", fs.Arg(0), err)
		return ExitFailed
	}
	enc, err := agecrypt.Encrypt(plain, recipients)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if err := os.WriteFile(*out, enc, 0o644); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	fmt.Fprintf(stderr, "wrote %s for %d recipient(s); it is safe to commit. Keep %s out of git.\n", *out, len(recipients), fs.Arg(0))
	return ExitOK
}

func sameFile(a, b string) bool {
	if x, err := filepath.Abs(a); err == nil {
		if y, err := filepath.Abs(b); err == nil && x == y {
			return true
		}
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func secretsDecrypt(args []string, stdout, stderr io.Writer) int {
	fs := newFlags("decrypt", stderr)
	keyFlag := fs.String("age-key", "", "age private key (default: $NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
	if fs.Parse(args) != nil || fs.NArg() != 1 {
		fmt.Fprint(stderr, secretsUsage)
		return ExitUsage
	}
	key := app.ResolveAgeKey(*keyFlag)
	if key == "" {
		fmt.Fprintln(stderr, "error: no age key (use --age-key, NXGANS_AGE_KEY_FILE or ~/.config/nxgans/age.key)")
		return ExitUsage
	}
	ids, err := agecrypt.LoadIdentities(key)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitFailed
	}
	if !agecrypt.IsEncrypted(data) {
		// age's own error would quote the first line, which may be a secret.
		fmt.Fprintf(stderr, "error: %s is not an age-encrypted file\n", fs.Arg(0))
		return ExitFailed
	}
	plain, err := agecrypt.Decrypt(data, ids)
	if err != nil {
		fmt.Fprintf(stderr, "error: cannot decrypt %s: %v\n", fs.Arg(0), err)
		return ExitFailed
	}
	stdout.Write(plain)
	return ExitOK
}
