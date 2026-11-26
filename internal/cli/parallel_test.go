package cli_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func planFake() *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents})
}

// signalWriter collects the output and closes seen once a write contains want.
type signalWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	want string
	seen chan struct{}
	once sync.Once
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if strings.Contains(string(p), w.want) {
		w.once.Do(func() { close(w.seen) })
	}
	return w.buf.Write(p)
}

func (w *signalWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestParallelPrintsEachHostWholeWhenItFinishesThenASummaryInInventoryOrder(t *testing.T) {
	inv, state := files(t)
	out := &signalWriter{want: "== web2 (10.0.0.6)", seen: make(chan struct{})}
	var errOut bytes.Buffer
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if h.Name == "web1" {
			// web1 finishes only after the block of web2 was printed: both run at once.
			select {
			case <-out.seen:
			case <-time.After(5 * time.Second):
				return nil, errors.New("web2 did not run while web1 was running")
			}
		}
		return planFake(), nil
	}

	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", state, "--parallel", "2"}, out, &errOut, dial)

	block := func(name, addr string) string {
		return "== " + name + " (" + addr + ")\n" +
			"  ~ file[/var/www/app/.env]: owner juan -> root\n" +
			"  ~ file[/var/www/app/.env]: mode 664 -> 0640\n" +
			name + ": 2 change(s) pending\n"
	}
	want := block("web2", "10.0.0.6") + block("web1", "10.0.0.5") +
		"== summary\nweb1: 2 change(s) pending\nweb2: 2 change(s) pending\n"
	if code != 0 || out.String() != want {
		t.Fatalf("code=%d stderr=%s out=\n%s\nwant=\n%s", code, errOut.String(), out.String(), want)
	}
}

func TestParallelRunsAtMostNHostsAtOnce(t *testing.T) {
	_, state := files(t)
	inv := filepath.Join(t.TempDir(), "inventory.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: a\n    address: 10.0.0.1\n  - name: b\n    address: 10.0.0.2\n  - name: c\n    address: 10.0.0.3\n  - name: d\n    address: 10.0.0.4\n"), 0o600)
	var mu sync.Mutex
	running, most := 0, 0
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		mu.Lock()
		running++
		if running > most {
			most = running
		}
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return planFake(), nil
	}
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", state, "--parallel", "2"}, &out, &errOut, dial)

	if code != 0 || most != 2 {
		t.Fatalf("code=%d most at once=%d stderr=%s", code, most, errOut.String())
	}
}

func TestParallelFailedHostFailsTheRunAndShowsInTheSummary(t *testing.T) {
	inv, state := files(t)
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if h.Name == "web2" {
			return nil, errors.New("refused")
		}
		return planFake(), nil
	}
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"apply", "-i", inv, "-s", state, "--parallel", "2"}, &out, &errOut, dial)

	if code != cli.ExitFailed || !strings.Contains(out.String(), "== web2 (10.0.0.6)\n  ! connection failed: refused\n") ||
		!strings.HasSuffix(out.String(), "web2: connection failed\n") {
		t.Fatalf("code=%d out=%s", code, out.String())
	}
}

func TestParallelBelowOneIsAUsageError(t *testing.T) {
	inv, state := files(t)
	for _, n := range []string{"0", "-3"} {
		code, out, dialed := run(t, planFake(), "plan", "-i", inv, "-s", state, "--parallel", n)
		if code != cli.ExitUsage || !strings.Contains(out, "error: --parallel must be at least 1") || len(dialed) != 0 {
			t.Fatalf("--parallel %s: code=%d dialed=%v out=%s", n, code, dialed, out)
		}
	}
}

func TestWithoutParallelHostsRunOneByOneWithLiveOutputAndNoSummary(t *testing.T) {
	inv, state := files(t)
	fake := planFake()

	code, out, dialed := run(t, fake, "plan", "-i", inv, "-s", state)

	host := func(name, addr string) string {
		return "== " + name + " (" + addr + ")\n" +
			"  ~ file[/var/www/app/.env]: owner juan -> root\n" +
			"  ~ file[/var/www/app/.env]: mode 664 -> 0640\n" +
			name + ": 2 change(s) pending\n"
	}
	if code != 0 || out != host("web1", "10.0.0.5")+host("web2", "10.0.0.6") || strings.Join(dialed, ",") != "web1,web2" {
		t.Fatalf("code=%d dialed=%v out=%s", code, dialed, out)
	}
}

func TestUsageListsParallel(t *testing.T) {
	_, out, _ := run(t, porttest.NewFake(), "plan", "-h")
	if !strings.Contains(out, "[--parallel <n>]") || !strings.Contains(out, "-parallel") {
		t.Fatalf("usage = %s", out)
	}
}
