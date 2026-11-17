//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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
