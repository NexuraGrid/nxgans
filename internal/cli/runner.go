package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// BundleFile is the name of the bundle inside a job directory.
const BundleFile = "bundle.json"

// localTransport runs the job's commands on this machine; tests replace it.
var localTransport = func() ports.Transport { return local.New() }

// runRunner is "nxgans runner <job-dir>": the hidden command a detached job
// starts on the target. It applies the job's bundle on this machine with the
// engine apply uses and prints what apply prints for that host. It is not a
// user command and is not listed in the usage.
func runRunner(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(stderr, "usage: nxgans runner <job-dir>")
		return ExitUsage
	}
	data, err := os.ReadFile(filepath.Join(args[0], BundleFile))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	b, err := bundle.Decode(data, versionNumber())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitUsage
	}
	if b.OS != runtime.GOOS {
		fmt.Fprintf(stderr, "error: the job of %s is for %s, this runner runs on %s\n", b.Host, b.OS, runtime.GOOS)
		return ExitUsage
	}
	t := localTransport()
	defer t.Close()
	rep := engine.ApplyNotify(ctx, b.Host, t, b.Resources, nil)
	printReport(stdout, rep, "apply", false)
	if rep.Failed() {
		return ExitFailed
	}
	return ExitOK
}
