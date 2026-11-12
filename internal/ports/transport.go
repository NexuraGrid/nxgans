// Package ports defines the interfaces between the nxgans core and the outside
// world. Modules depend only on these interfaces, never on a concrete transport,
// so an agent-based transport can be added later without touching them.
package ports

import "context"

// Output is the result of running one command on a host.
type Output struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Transport runs shell commands on a single host.
// A non-zero exit code is reported in Output, not as an error; the error is
// reserved for transport failures (connection lost, session refused, ...).
type Transport interface {
	Run(ctx context.Context, cmd string) (Output, error)
	Close() error
}
