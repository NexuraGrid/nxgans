package modules

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func runSh(t *testing.T, cmd string) (int, string, time.Duration) {
	t.Helper()
	var stderr strings.Builder
	c := exec.Command("sh", "-c", cmd)
	c.Stderr = &stderr
	start := time.Now()
	err := c.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return code, stderr.String(), time.Since(start)
}

func TestTimedStopsACommandThatRunsTooLongAndSaysSo(t *testing.T) {
	code, stderr, took := runSh(t, timed("sleep 30", time.Second))

	if code == 0 || took > 10*time.Second {
		t.Fatalf("code=%d took=%v", code, took)
	}
	want := "compose up did not finish within 1s and was stopped (set timeout: on this compose entry to wait longer)\n"
	if stderr != want {
		t.Fatalf("stderr = %q, want %q", stderr, want)
	}
}

func TestTimedKeepsTheExitCodeAndOutputOfACommandThatEndsInTime(t *testing.T) {
	code, stderr, _ := runSh(t, timed("echo boom >&2; exit 3", 5*time.Second))
	if code != 3 || stderr != "boom\n" {
		t.Fatalf("failing command: code=%d stderr=%q", code, stderr)
	}
	code, stderr, _ = runSh(t, timed("true", 5*time.Second))
	if code != 0 || stderr != "" {
		t.Fatalf("ok command: code=%d stderr=%q", code, stderr)
	}
	// Quotes and the exit of a command list survive the sh -c wrapping.
	code, _, _ = runSh(t, timed(`p=$(echo 'it''s') || { echo "x" >&2; exit 9; }; [ "$p" = "its" ] && exit 0; exit 4`, 5*time.Second))
	if code != 0 {
		t.Fatalf("quoting: code=%d", code)
	}
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Minute: "10m", 45 * time.Minute: "45m", time.Hour: "1h", 90 * time.Minute: "1h30m",
		90 * time.Second: "1m30s", time.Second: "1s",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
}
