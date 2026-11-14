package cli

import (
	"os"
	"testing"
)

// Both --ask-ssh-pass and --ask-become-pass read from a non-terminal stdin
// one line each; the first prompt must not swallow the second line.
func TestPromptPasswordReadsOneLinePerPromptFromPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("ssh-pw\nsudo-pw\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()

	first, err1 := promptPassword("SSH password: ")
	second, err2 := promptPassword("BECOME password (sudo): ")

	if err1 != nil || err2 != nil || first != "ssh-pw" || second != "sudo-pw" {
		t.Fatalf("first=%q (%v) second=%q (%v); want ssh-pw, sudo-pw", first, err1, second, err2)
	}
}
