package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// editorScript installs a fake $EDITOR that records the temp file's path and
// permissions in log, then runs body (sh) with the file as $1.
func editorScript(t *testing.T, body string) (log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "editor.log")
	script := filepath.Join(dir, "editor.sh")
	os.WriteFile(script, []byte("#!/bin/sh\necho \"$1\" > "+log+"\nstat -c '%a' \"$1\" \"$(dirname \"$1\")\" >> "+log+"\n"+body+"\n"), 0o755)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", script)
	t.Setenv("TMPDIR", t.TempDir()) // a killed test run must not leave plaintext in /tmp
	return log
}

// encryptedRepo creates a key, a .age-recipients file and an encrypted secrets file.
func encryptedRepo(t *testing.T, content string) (dir, key, enc string) {
	t.Helper()
	dir = t.TempDir()
	key = filepath.Join(dir, "age.key")
	_, r, _ := runSecrets(t, "keygen", "-o", key)
	os.WriteFile(filepath.Join(dir, ".age-recipients"), []byte(r), 0o644)
	plain := filepath.Join(dir, "plain.yaml")
	os.WriteFile(plain, []byte(content), 0o600)
	enc = filepath.Join(dir, "prod.secrets.yaml.age")
	if code, _, errOut := runSecrets(t, "encrypt", "-R", filepath.Join(dir, ".age-recipients"), "-o", enc, plain); code != 0 {
		t.Fatalf("encrypt: %s", errOut)
	}
	os.Remove(plain)
	return dir, key, enc
}

func decrypt(t *testing.T, key, enc string) string {
	t.Helper()
	code, out, errOut := runSecrets(t, "decrypt", "--age-key", key, enc)
	if code != 0 {
		t.Fatalf("decrypt: %s", errOut)
	}
	return out
}

func TestSecretsEditReencryptsChangesUsingDefaultRecipients(t *testing.T) {
	_, key, enc := encryptedRepo(t, "db:\n  password: old\n")
	log := editorScript(t, `printf 'db:\n  password: new\n' > "$1"`)

	code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc)

	if code != 0 || decrypt(t, key, enc) != "db:\n  password: new\n" {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
	data, _ := os.ReadFile(log)
	lines := strings.Fields(string(data))
	if len(lines) != 3 || lines[1] != "600" || lines[2] != "700" {
		t.Fatalf("temp file must be 0600 in a 0700 dir, editor saw %q", lines)
	}
	if _, err := os.Stat(lines[0]); !os.IsNotExist(err) {
		t.Fatalf("plaintext temp file %s must be removed", lines[0])
	}
	if raw, _ := os.ReadFile(enc); strings.Contains(string(raw), "new") {
		t.Fatal("file must stay encrypted")
	}
}

func TestSecretsEditWithoutChangesLeavesFileUntouched(t *testing.T) {
	_, key, enc := encryptedRepo(t, "a: b\n")
	before, _ := os.ReadFile(enc)
	editorScript(t, "true")

	code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc)

	after, _ := os.ReadFile(enc)
	if code != 0 || string(before) != string(after) || !strings.Contains(errOut, "no changes") {
		t.Fatalf("code=%d err=%s changed=%v", code, errOut, string(before) != string(after))
	}
}

func TestSecretsEditInvalidYAMLKeepsOriginalAndRemovesTemp(t *testing.T) {
	_, key, enc := encryptedRepo(t, "a: b\n")
	before, _ := os.ReadFile(enc)
	log := editorScript(t, `printf 'keys: [x]\n' > "$1"`)

	code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc)

	after, _ := os.ReadFile(enc)
	data, _ := os.ReadFile(log)
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		t.Fatalf("editor was not run: code=%d err=%s", code, errOut)
	}
	_, statErr := os.Stat(fields[0])
	if code != 1 || string(before) != string(after) || !os.IsNotExist(statErr) || !strings.Contains(errOut, "keys") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestSecretsEditFailingEditorKeepsOriginal(t *testing.T) {
	_, key, enc := encryptedRepo(t, "a: b\n")
	before, _ := os.ReadFile(enc)
	editorScript(t, `printf 'a: c\n' > "$1"; exit 1`)

	code, _, _ := runSecrets(t, "edit", "--age-key", key, enc)

	after, _ := os.ReadFile(enc)
	if code != 1 || string(before) != string(after) {
		t.Fatalf("code=%d", code)
	}
}

func TestSecretsEditWithoutRecipientsIsUsageError(t *testing.T) {
	dir, key, enc := encryptedRepo(t, "a: b\n")
	os.Remove(filepath.Join(dir, ".age-recipients"))
	editorScript(t, "true")

	code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc)

	if code != 2 || !strings.Contains(errOut, ".age-recipients") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestSecretsRekeyAddsAndRemovesReaders(t *testing.T) {
	dir, keyA, enc := encryptedRepo(t, "a: b\n")
	keyB := filepath.Join(dir, "b.key")
	_, rB, _ := runSecrets(t, "keygen", "-o", keyB)

	// Add B: both can read.
	os.WriteFile(filepath.Join(dir, ".age-recipients"), append(mustRead(t, filepath.Join(dir, ".age-recipients")), []byte(rB)...), 0o644)
	if code, _, errOut := runSecrets(t, "rekey", "--age-key", keyA, enc); code != 0 {
		t.Fatalf("rekey: %s", errOut)
	}
	if decrypt(t, keyA, enc) != "a: b\n" || decrypt(t, keyB, enc) != "a: b\n" {
		t.Fatal("both recipients must decrypt after adding B")
	}

	// Remove A: only B can read.
	if code, _, errOut := runSecrets(t, "rekey", "--age-key", keyB, "-r", strings.TrimSpace(rB), enc); code != 0 {
		t.Fatalf("rekey: %s", errOut)
	}
	if code, _, _ := runSecrets(t, "decrypt", "--age-key", keyA, enc); code == 0 {
		t.Fatal("removed recipient must not decrypt anymore")
	}
}

func TestSecretsRekeyHandlesSeveralFilesAndFailsWithoutTouchingOnBadKey(t *testing.T) {
	dir, key, enc1 := encryptedRepo(t, "a: 1\n")
	plain := filepath.Join(dir, "p2.yaml")
	os.WriteFile(plain, []byte("b: 2\n"), 0o600)
	enc2 := filepath.Join(dir, "two.age")
	runSecrets(t, "encrypt", "-R", filepath.Join(dir, ".age-recipients"), "-o", enc2, plain)

	if code, _, errOut := runSecrets(t, "rekey", "--age-key", key, enc1, enc2); code != 0 {
		t.Fatalf("rekey: %s", errOut)
	}
	if decrypt(t, key, enc1) != "a: 1\n" || decrypt(t, key, enc2) != "b: 2\n" {
		t.Fatal("content must be preserved")
	}

	other := filepath.Join(dir, "other.key")
	runSecrets(t, "keygen", "-o", other)
	before, _ := os.ReadFile(enc1)
	if code, _, _ := runSecrets(t, "rekey", "--age-key", other, enc1); code != 1 {
		t.Fatalf("want exit 1 with a key that cannot decrypt, got %d", code)
	}
	if after, _ := os.ReadFile(enc1); string(after) != string(before) {
		t.Fatal("file must be untouched when decryption fails")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSecretsEditRemovesPlaintextWhenTerminatedDuringEditor(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		_, key, enc := encryptedRepo(t, "db:\n  password: x\n")
		before, _ := os.ReadFile(enc)
		log := editorScript(t, "exec sleep 30") // a real editor is a single process that receives the signal

		done := make(chan int, 1)
		go func() { code, _, _ := runSecrets(t, "edit", "--age-key", key, enc); done <- code }()

		var tmp string
		deadline := time.Now().Add(5 * time.Second)
		for tmp == "" && time.Now().Before(deadline) {
			if data, _ := os.ReadFile(log); len(strings.Fields(string(data))) == 3 {
				tmp = strings.Fields(string(data))[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
		if tmp == "" {
			t.Fatal("editor did not start")
		}
		syscall.Kill(os.Getpid(), sig)

		select {
		case code := <-done:
			if code != 1 {
				t.Fatalf("%v: want exit 1, got %d", sig, code)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%v: edit did not stop", sig)
		}
		if _, err := os.Stat(filepath.Dir(tmp)); !os.IsNotExist(err) {
			t.Fatalf("%v: plaintext temp dir %s must be removed", sig, filepath.Dir(tmp))
		}
		if after, _ := os.ReadFile(enc); string(after) != string(before) {
			t.Fatalf("%v: encrypted file must be untouched", sig)
		}
	}
}

func TestSecretsEditEmptiedFileAborts(t *testing.T) {
	_, key, enc := encryptedRepo(t, "a: b\n")
	before, _ := os.ReadFile(enc)
	editorScript(t, `: > "$1"`)

	code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc)

	after, _ := os.ReadFile(enc)
	if code != 1 || string(before) != string(after) || !strings.Contains(errOut, "empty") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestSecretsEditEditorPathWithSpaces(t *testing.T) {
	_, key, enc := encryptedRepo(t, "a: b\n")
	dir := filepath.Join(t.TempDir(), "my editor")
	os.MkdirAll(dir, 0o755)
	script := filepath.Join(dir, "ed.sh")
	os.WriteFile(script, []byte("#!/bin/sh\nprintf 'a: c\\n' > \"$1\"\n"), 0o755)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "'"+script+"'")

	if code, _, errOut := runSecrets(t, "edit", "--age-key", key, enc); code != 0 || decrypt(t, key, enc) != "a: c\n" {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}

func TestSecretsRekeyWarnsWhenYourKeyLosesAccess(t *testing.T) {
	dir, keyA, enc := encryptedRepo(t, "a: b\n")
	_, rB, _ := runSecrets(t, "keygen", "-o", filepath.Join(dir, "b.key"))

	code, _, errOut := runSecrets(t, "rekey", "--age-key", keyA, "-r", strings.TrimSpace(rB), enc)

	if code != 0 || !strings.Contains(errOut, "warning") || !strings.Contains(errOut, "your age key") {
		t.Fatalf("code=%d err=%s", code, errOut)
	}
}
