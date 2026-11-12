package become_test

import (
	"context"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func TestSudoWrapsAndQuotesCommand(t *testing.T) {
	want := `sudo -n sh -c 'getent passwd '\''juan'\'''`
	fake := porttest.NewFake().On(want, ports.Output{Stdout: "ok"})

	out, err := become.Sudo{Inner: fake}.Run(context.Background(), "getent passwd 'juan'")

	if err != nil || out.Stdout != "ok" {
		t.Fatalf("ran %v err=%v", fake.Ran, err)
	}
}

func TestSudoPassesStdinThrough(t *testing.T) {
	want := `sudo -n sh -c 'cat > '\''/x'\'''`
	fake := porttest.NewFake().On(want, ports.Output{})

	_, err := become.Sudo{Inner: fake}.RunInput(context.Background(), "cat > '/x'", []byte("data"))

	if err != nil || len(fake.Stdin) != 1 || fake.Stdin[0] != "data" {
		t.Fatalf("ran %v stdin %q err=%v", fake.Ran, fake.Stdin, err)
	}
}
