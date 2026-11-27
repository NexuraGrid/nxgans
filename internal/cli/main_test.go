package cli_test

import (
	"os"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/cli"
)

// The fake hosts of these tests answer only the commands of their state, so
// the check apply and run make for a running detached job (jobguard_test.go
// tests it) is off unless a test turns it on.
func TestMain(m *testing.M) {
	cli.SetJobGuard(nil)
	os.Exit(m.Run())
}
