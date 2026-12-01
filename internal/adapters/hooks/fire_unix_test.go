//go:build unix

package hooks_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
)

func TestCommandGetsTheEventOnStdinAndTheEnv(t *testing.T) {
	fast(t)
	out := filepath.Join(t.TempDir(), "event")
	t.Setenv("OUT", out)
	argv := []string{"sh", "-c", `cat > "$OUT"; env > "$OUT.env"; echo noise; echo noise >&2`}

	for _, jobID := range []string{"20261127-120000-ab12", ""} {
		ev := failedEvent()
		ev.JobID = jobID
		if errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Command: argv}), ev); errs != nil {
			t.Fatalf("Fire = %v, want nil", errs)
		}
		stdin, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(ev)
		var decoded hooks.Event
		if err := json.Unmarshal(stdin, &decoded); err != nil {
			t.Fatalf("stdin is not an Event: %v (%q)", err, stdin)
		}
		again, _ := json.Marshal(decoded)
		if string(again) != string(want) {
			t.Errorf("stdin = %s, want %s", again, want)
		}
		env, err := os.ReadFile(out + ".env")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(env), "\n")
		for _, v := range []string{"NXGANS_HOOK_EVENT=failure", "NXGANS_HOST=web1", "NXGANS_JOB_ID=" + jobID, "NXGANS_JOB_STATE=failed", "OUT=" + out} {
			found := false
			for _, l := range lines {
				if l == v {
					found = true
				}
			}
			if !found {
				t.Errorf("env lacks %q", v)
			}
		}
	}
}

func TestCommandFailuresHoldNoArgv(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{"exit", []string{"sh", "-c", "echo S3CRET-OUT; exit 3", "T0KEN-ARG"}, "command: exited 3"},
		{"missing on PATH", []string{"nxgans-no-such-hook-T0KEN", "S3CRET"}, "command: command not found"},
		{"missing path", []string{"/nonexistent/T0KEN/hook", "S3CRET"}, "command: command not found"},
		{"timeout", []string{"sh", "-c", "sleep 5", "T0KEN-ARG"}, "command: timed out after 100ms"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Cleanup(hooks.SetTiming(1, 100*time.Millisecond, time.Millisecond))
			errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Command: c.argv}), failedEvent())
			if len(errs) != 1 || errs[0].Error() != c.want {
				t.Fatalf("Fire = %v, want [%s]", errs, c.want)
			}
			assertMasked(t, errs, "T0KEN", "S3CRET", "sh -c")
		})
	}
}

// A command missing on PATH never ran, so it is reported as not found even
// when the attempt's time is already up (a loaded machine).
func TestMissingCommandIsNotFoundAfterTheDeadline(t *testing.T) {
	t.Cleanup(hooks.SetTiming(1, time.Nanosecond, time.Millisecond))
	errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Command: []string{"nxgans-no-such-hook-T0KEN"}}), failedEvent())
	if len(errs) != 1 || errs[0].Error() != "command: command not found" {
		t.Fatalf("Fire = %v, want [command: command not found]", errs)
	}
}
