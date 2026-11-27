//go:build !windows

package local_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/local"
)

func TestRunReturnsOutputAndExitCode(t *testing.T) {
	out, err := local.New().Run(context.Background(), "echo out; echo err >&2; exit 3")
	if err != nil || out.Stdout != "out\n" || out.Stderr != "err\n" || out.ExitCode != 3 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestRunUsesPOSIXShAndTheCLocale(t *testing.T) {
	out, err := local.New().Run(context.Background(), `[ "$LC_ALL" = C ] && x=1 && echo "$x"`)
	if err != nil || out.Stdout != "1\n" || out.ExitCode != 0 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestRunInputPassesStdin(t *testing.T) {
	out, err := local.New().RunInput(context.Background(), "cat", []byte("secret\n"))
	if err != nil || out.Stdout != "secret\n" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestRunWithoutStdinReadsNothing(t *testing.T) {
	out, err := local.New().Run(context.Background(), "cat; echo done")
	if err != nil || out.Stdout != "done\n" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestRunStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := local.New().Run(ctx, "sleep 10")
	if err == nil || !strings.Contains(err.Error(), "deadline") || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(start))
	}
}

func TestCloseIsHarmless(t *testing.T) {
	if err := local.New().Close(); err != nil {
		t.Fatal(err)
	}
}
