//go:build windows

package local_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/local"
)

// A cancelled command leaves nothing running: winget starts the installer as
// a process of its own, which kept installing after a job was cancelled.
func TestRunStopsTheProcessesACancelledCommandStarted(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "still-running")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := local.New().Run(ctx, "Start-Process powershell -WindowStyle Hidden -ArgumentList '-NoProfile', '-Command', "+
		"\"Start-Sleep 5; New-Item -ItemType File -Path '"+marker+"'\"\nStart-Sleep 60")

	if err == nil {
		t.Fatal("no error")
	}
	time.Sleep(8 * time.Second)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the process the command started kept running after the cancel")
	}
}
