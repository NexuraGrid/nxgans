// Package porttest provides test doubles for the ports package.
package porttest

import (
	"context"
	"fmt"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// FakeTransport answers commands from a fixed table and records every command run.
// Unknown commands fail the call so tests notice unexpected interactions. It
// cannot run the joined commands of ports.Together plans: it answers them like
// a host without base64, without recording them, and the engine then asks for
// each command on its own.
type FakeTransport struct {
	Responses map[string]ports.Output
	Ran       []string
	Stdin     []string // stdin of each command in Ran ("" for Run)
}

// NewFake returns an empty FakeTransport.
func NewFake() *FakeTransport {
	return &FakeTransport{Responses: map[string]ports.Output{}}
}

// On registers the output returned for cmd.
func (f *FakeTransport) On(cmd string, out ports.Output) *FakeTransport {
	f.Responses[cmd] = out
	return f
}

func (f *FakeTransport) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return f.RunInput(ctx, cmd, nil)
}

func (f *FakeTransport) RunInput(_ context.Context, cmd string, stdin []byte) (ports.Output, error) {
	if strings.HasPrefix(cmd, "{ e=$(") {
		return ports.Output{ExitCode: 127}, nil
	}
	f.Ran = append(f.Ran, cmd)
	f.Stdin = append(f.Stdin, string(stdin))
	out, ok := f.Responses[cmd]
	if !ok {
		return ports.Output{}, fmt.Errorf("fake transport: unexpected command %q", cmd)
	}
	return out, nil
}

func (f *FakeTransport) Close() error { return nil }
