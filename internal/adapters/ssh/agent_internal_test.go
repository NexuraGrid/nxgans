package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Each key offered and rejected counts as one attempt for the server's
// MaxAuthTries, so the agent copy of the key file must not be offered again.
func TestOfferedKeysSkipsTheAgentCopyOfTheKeyFile(t *testing.T) {
	signer := func() ssh.Signer {
		_, priv, _ := ed25519.GenerateKey(rand.Reader)
		s, _ := ssh.NewSignerFromKey(priv)
		return s
	}
	file, other := signer(), signer()
	names := func(keys []ssh.Signer) []string {
		var out []string
		for _, k := range keys {
			switch string(k.PublicKey().Marshal()) {
			case string(file.PublicKey().Marshal()):
				out = append(out, "file")
			case string(other.PublicKey().Marshal()):
				out = append(out, "other")
			}
		}
		return out
	}

	if got := names(offeredKeys(file, []ssh.Signer{file, other})); len(got) != 2 || got[0] != "file" || got[1] != "other" {
		t.Fatalf("offered %v, want [file other]", got)
	}
	if got := names(offeredKeys(nil, []ssh.Signer{file, other})); len(got) != 2 || got[0] != "file" || got[1] != "other" {
		t.Fatalf("without a key file offered %v, want every agent key", got)
	}
}
