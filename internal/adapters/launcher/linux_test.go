//go:build linux

package launcher_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/launcher"
	"github.com/NexuraGrid/nxgans/internal/adapters/local"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

var ctx = context.Background()

const (
	host   = "web1"
	runner = "/opt/nxgans/bin/nxgans"
	secret = "s3cret-token-value"
	other  = "20261127T120000Z-cccccc"
)

var start = time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)

// fakeHost is a rootless Linux host on this machine: HOME, the user runtime
// directory and the systemd marker live in a temporary directory, and fake
// systemd-run, systemctl and loginctl record what they are asked.
type fakeHost struct {
	t                   *testing.T
	dir, home, run, bin string
	uid                 string
}

func newHost(t *testing.T) *fakeHost {
	t.Helper()
	d := t.TempDir()
	h := &fakeHost{t: t, dir: d, home: filepath.Join(d, "home"), bin: filepath.Join(d, "bin"), uid: strconv.Itoa(os.Geteuid())}
	h.run = filepath.Join(d, "run-user", h.uid)
	for _, p := range []string{h.home, h.run, h.bin, filepath.Join(d, "systemd")} {
		must(t, os.MkdirAll(p, 0o700))
	}
	h.script("systemd-run", `printf '%s\n' "$@" > "$FAKE/systemd-run.args"
printf '%s' "$XDG_RUNTIME_DIR" > "$FAKE/systemd-run.env"
for a; do case $a in --unit=*) unit=${a#--unit=} ;; esac; done
[ -f "$FAKE/systemd-run.active" ] && echo active > "$FAKE/state.$unit"
[ -f "$FAKE/systemd-run.fail" ] && { echo 'Failed to start transient service unit' >&2; exit 1; }
exit 0`)
	h.script("systemctl", `for a; do u=$a; done
if [ -f "$FAKE/state.$u" ]; then cat "$FAKE/state.$u"; else echo inactive; fi`)
	h.script("loginctl", `cat "$FAKE/linger" 2>/dev/null; true`)
	h.write("linger", "yes\n")
	t.Setenv("FAKE", d)
	t.Setenv("HOME", h.home)
	t.Setenv("PATH", h.bin+":"+os.Getenv("PATH"))
	out, err := exec.Command("stat", "-f", "-c", "%T", h.run).Output()
	must(t, err)
	t.Cleanup(launcher.SetPaths(filepath.Join(d, "systemd"), filepath.Join(d, "run-user"), strings.TrimSpace(string(out))))
	return h
}

func (h *fakeHost) script(name, body string) {
	must(h.t, os.WriteFile(filepath.Join(h.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755))
}

func (h *fakeHost) write(name, content string) {
	must(h.t, os.WriteFile(filepath.Join(h.dir, name), []byte(content), 0o600))
}

func (h *fakeHost) jobs() string { return filepath.Join(h.home, ".local/state/nxgans/jobs") }

func (h *fakeHost) key(id string) string { return filepath.Join(h.run, "nxgans/jobs", id+".key") }

func (h *fakeHost) lock() string {
	data, _ := os.ReadFile(filepath.Join(h.jobs(), "lock"))
	return strings.TrimSpace(string(data))
}

// jobDirs lists the job directories of the host.
func (h *fakeHost) jobDirs() []string {
	entries, _ := os.ReadDir(h.jobs())
	var ids []string
	for _, e := range entries {
		if jobdir.IsID(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids
}

func (h *fakeHost) probe(t ports.Transport) launcher.Target {
	h.t.Helper()
	tg, err := launcher.Probe(ctx, t, host, false)
	must(h.t, err)
	return tg
}

// recorder keeps every command it runs, so tests can check what went on a
// command line.
type recorder struct {
	ports.Transport
	cmds []string
}

func (r *recorder) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return r.RunInput(ctx, cmd, nil)
}

func (r *recorder) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	r.cmds = append(r.cmds, cmd)
	return r.Transport.RunInput(ctx, cmd, stdin)
}

func job() bundle.Bundle {
	return bundle.Bundle{Version: "test", Host: host, OS: "linux", Timeout: 45 * time.Minute, Resources: []ports.Resource{
		modules.Command{Name: "deploy", Run: "echo " + secret, Always: true},
	}}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mode(t *testing.T, p string) os.FileMode {
	t.Helper()
	info, err := os.Stat(p)
	must(t, err)
	return info.Mode().Perm()
}

func TestLaunchStartsAUserUnitWithTheSealedBundleAndTheKeyInRAM(t *testing.T) {
	h := newHost(t)
	rec := &recorder{Transport: local.New()}
	tg := h.probe(rec)
	j, err := launcher.Launch(ctx, rec, tg, runner, job(), start)
	must(t, err)

	if !jobdir.IsID(j.ID) || !strings.HasPrefix(j.ID, "20261127T130000Z-") {
		t.Fatalf("job ID %q", j.ID)
	}
	if j.Dir != filepath.Join(h.jobs(), j.ID) || j.Unit != "nxgans-job-"+j.ID+".service" {
		t.Fatalf("job %+v", j)
	}
	if m := mode(t, j.Dir); m != 0o700 {
		t.Fatalf("job directory mode %o", m)
	}
	if m := mode(t, h.jobs()); m != 0o700 {
		t.Fatalf("jobs root mode %o", m)
	}
	sealed, err := os.ReadFile(filepath.Join(j.Dir, bundle.SealedFile))
	must(t, err)
	if strings.Contains(string(sealed), secret) {
		t.Fatal("the bundle on disk holds the secret in clear text")
	}
	if m := mode(t, filepath.Join(j.Dir, bundle.SealedFile)); m != 0o600 {
		t.Fatalf("bundle mode %o", m)
	}
	key, err := os.ReadFile(h.key(j.ID))
	must(t, err)
	if m := mode(t, h.key(j.ID)); m != 0o600 {
		t.Fatalf("key mode %o", m)
	}
	b, err := bundle.Open(sealed, string(key), "test")
	must(t, err)
	if b.Timeout != 45*time.Minute || len(b.Resources) != 1 {
		t.Fatalf("bundle %+v", b)
	}
	if got := h.lock(); got != j.ID {
		t.Fatalf("lock held by %q, want %q", got, j.ID)
	}

	args, err := os.ReadFile(filepath.Join(h.dir, "systemd-run.args"))
	must(t, err)
	want := []string{"--user", "--collect", "--quiet", "--unit=" + j.Unit, "--description=nxgans job " + j.ID,
		"-p", "Type=exec", "-p", "RuntimeMaxSec=2820", "--", runner, "runner", j.Dir}
	if got := strings.Split(strings.TrimSuffix(string(args), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("systemd-run\n got %q\nwant %q", got, want)
	}
	env, _ := os.ReadFile(filepath.Join(h.dir, "systemd-run.env"))
	if string(env) != h.run {
		t.Fatalf("XDG_RUNTIME_DIR = %q, want %q", env, h.run)
	}
	for _, c := range rec.cmds {
		if strings.Contains(c, string(key)) || strings.Contains(c, secret) {
			t.Fatalf("a command line holds the key or the secret:\n%s", c)
		}
	}
}

// A root job is a system unit run as root, with the same time limit.
func TestARootJobIsASystemUnitRunAsRoot(t *testing.T) {
	tg := launcher.Target{Host: host, Root: true, User: "root", UID: "0", Home: "/root"}
	j := launcher.Job{ID: "20261127T130000Z-abcdef", Dir: "/var/lib/nxgans/jobs/20261127T130000Z-abcdef", Unit: "nxgans-job-20261127T130000Z-abcdef.service"}
	got := launcher.SystemdRun(tg, j, "/var/lib/nxgans/bin/1.5.0/nxgans", 2*time.Hour)
	want := "systemd-run --collect --quiet --unit=nxgans-job-20261127T130000Z-abcdef.service --description='nxgans job 20261127T130000Z-abcdef'" +
		" -p Type=exec -p RuntimeMaxSec=7320 -p User=root -- '/var/lib/nxgans/bin/1.5.0/nxgans' runner '/var/lib/nxgans/jobs/20261127T130000Z-abcdef'\n"
	if got != want {
		t.Fatalf("\n got %q\nwant %q", got, want)
	}
	if tg.JobsRoot() != "/var/lib/nxgans/jobs" {
		t.Fatal(tg.JobsRoot())
	}
}

// assertNothingWritten checks a refused host was left as it was.
func assertNothingWritten(t *testing.T, h *fakeHost) {
	t.Helper()
	for _, d := range []string{h.home, h.run} {
		entries, err := os.ReadDir(d)
		must(t, err)
		if len(entries) != 0 {
			t.Fatalf("%s was written: %v", d, entries)
		}
	}
	if _, err := os.Stat(filepath.Join(h.dir, "systemd-run.args")); err == nil {
		t.Fatal("systemd-run ran")
	}
}

func assertRefused(t *testing.T, err error, want string) {
	t.Helper()
	var r *launcher.RefusedError
	if !errors.As(err, &r) || err.Error() != want {
		t.Fatalf("err = %v, want refusal %q", err, want)
	}
}

func TestProbeRefusesAHostWithoutSystemd(t *testing.T) {
	h := newHost(t)
	must(t, os.Remove(filepath.Join(h.dir, "systemd")))
	_, err := launcher.Probe(ctx, local.New(), host, false)
	assertRefused(t, err, "service mode is not supported on web1: no systemd")
	assertNothingWritten(t, h)
}

func TestProbeRefusesARootlessUserWithoutLinger(t *testing.T) {
	h := newHost(t)
	h.write("linger", "no\n")
	user, err := exec.Command("id", "-un").Output()
	must(t, err)
	u := strings.TrimSpace(string(user))
	_, err = launcher.Probe(ctx, local.New(), host, false)
	assertRefused(t, err, `service mode needs linger for `+u+` on web1: ask an administrator to run "loginctl enable-linger `+u+`"`)
	assertNothingWritten(t, h)
}

func TestProbeRefusesAHostWithoutFlock(t *testing.T) {
	h := newHost(t)
	// Only what the probe needs, without flock.
	only := filepath.Join(h.dir, "only")
	must(t, os.Mkdir(only, 0o700))
	for _, tool := range []string{"sh", "id", "stat"} {
		p, err := exec.LookPath(tool)
		must(t, err)
		must(t, os.Symlink(p, filepath.Join(only, tool)))
	}
	t.Setenv("PATH", h.bin+":"+only)
	_, err := launcher.Probe(ctx, local.New(), host, false)
	assertRefused(t, err, "service mode is not supported on web1: no flock (util-linux)")
	assertNothingWritten(t, h)
}

func TestProbeRefusesAKeyDirectoryThatIsNotInRAM(t *testing.T) {
	h := newHost(t)
	t.Cleanup(launcher.SetPaths(filepath.Join(h.dir, "systemd"), filepath.Join(h.dir, "run-user"), "no-such-fs"))
	_, err := launcher.Probe(ctx, local.New(), host, false)
	assertRefused(t, err, "service mode is not supported on web1: "+h.run+" is not in RAM (tmpfs), where the job key must be")
	assertNothingWritten(t, h)
}

func TestProbeOfARootJobNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("runs as root")
	}
	newHost(t)
	_, err := launcher.Probe(ctx, local.New(), host, true)
	if err == nil || !strings.Contains(err.Error(), "a root job needs nxgans to run as root there (user root or become)") {
		t.Fatalf("err = %v", err)
	}
}

func TestLaunchRefusesAJobWithoutATimeLimit(t *testing.T) {
	h := newHost(t)
	tg := h.probe(local.New())
	b := job()
	b.Timeout = 0
	if _, err := launcher.Launch(ctx, local.New(), tg, runner, b, start); err == nil || !strings.Contains(err.Error(), "a job needs a time limit") {
		t.Fatalf("err = %v", err)
	}
	assertNothingWritten(t, h)
}

// holdLock makes job other hold the host's lock, taken age ago.
func holdLock(t *testing.T, h *fakeHost, age time.Duration) {
	t.Helper()
	must(t, os.MkdirAll(h.jobs(), 0o700))
	p := filepath.Join(h.jobs(), "lock")
	must(t, os.WriteFile(p, []byte(other+"\n"), 0o600))
	taken := time.Now().Add(-age)
	must(t, os.Chtimes(p, taken, taken))
}

func assertBusy(t *testing.T, h *fakeHost, err error) {
	t.Helper()
	if err == nil || err.Error() != "web1: job "+other+" is running (nxgans jobs status)" {
		t.Fatalf("err = %v", err)
	}
	if h.lock() != other || len(h.jobDirs()) != 0 {
		t.Fatalf("lock %q, jobs %v", h.lock(), h.jobDirs())
	}
	if entries, _ := os.ReadDir(h.run); len(entries) != 0 {
		t.Fatalf("a key was written: %v", entries)
	}
}

func TestLaunchRefusesAHostWhoseJobRuns(t *testing.T) {
	h := newHost(t)
	holdLock(t, h, time.Hour)
	h.write("state.nxgans-job-"+other+".service", "active\n")
	tg := h.probe(local.New())
	_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	assertBusy(t, h, err)
}

// The launcher takes the lock before the unit exists: a lock taken moments
// ago by a job that has not started yet is held.
func TestLaunchRefusesAHostWhoseJobIsBeingLaunched(t *testing.T) {
	h := newHost(t)
	holdLock(t, h, 5*time.Second)
	tg := h.probe(local.New())
	_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	assertBusy(t, h, err)
}

func TestLaunchTakesOverAStaleLock(t *testing.T) {
	for name, setup := range map[string]func(h *fakeHost){
		"a launch that never started": func(h *fakeHost) { holdLock(t, h, 10*time.Minute) },
		"a job that started and stopped": func(h *fakeHost) {
			holdLock(t, h, 5*time.Second)
			must(t, os.MkdirAll(filepath.Join(h.jobs(), other), 0o700))
			must(t, os.WriteFile(filepath.Join(h.jobs(), other, jobdir.StatusFile), []byte(`{"state":"running"}`), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			setup(h)
			tg := h.probe(local.New())
			j, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
			must(t, err)
			if h.lock() != j.ID {
				t.Fatalf("lock held by %q", h.lock())
			}
		})
	}
}

func TestLaunchUndoesWhatItWroteWhenTheUnitDoesNotStart(t *testing.T) {
	h := newHost(t)
	h.write("systemd-run.fail", "")
	tg := h.probe(local.New())
	_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	if err == nil || !strings.Contains(err.Error(), "web1: start the job: exited 1: Failed to start transient service unit") {
		t.Fatalf("err = %v", err)
	}
	if ids := h.jobDirs(); len(ids) != 0 {
		t.Fatalf("job directories left: %v", ids)
	}
	if entries, _ := os.ReadDir(filepath.Join(h.run, "nxgans/jobs")); len(entries) != 0 {
		t.Fatalf("key left: %v", entries)
	}
	if h.lock() != "" {
		t.Fatalf("lock left, held by %q", h.lock())
	}
}

// A unit that runs owns its job: a failure reported after it started
// deletes nothing and keeps the lock.
func TestLaunchKeepsAJobWhoseUnitRuns(t *testing.T) {
	h := newHost(t)
	h.write("systemd-run.fail", "")
	h.write("systemd-run.active", "")
	tg := h.probe(local.New())
	_, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	if err == nil {
		t.Fatal("no error")
	}
	ids := h.jobDirs()
	if len(ids) != 1 || h.lock() != ids[0] {
		t.Fatalf("jobs %v, lock %q", ids, h.lock())
	}
	if _, err := os.Stat(h.key(ids[0])); err != nil {
		t.Fatal("the key was deleted:", err)
	}
}

// Launching keeps the newest 20 jobs, the new one included, and deletes the
// sealed bundle an interrupted job left behind.
func TestLaunchPrunesOldJobs(t *testing.T) {
	h := newHost(t)
	for i := range 21 {
		id := start.Add(-time.Duration(i+1)*time.Hour).Format("20060102T150405Z") + "-000000"
		must(t, os.MkdirAll(filepath.Join(h.jobs(), id), 0o700))
		must(t, os.WriteFile(filepath.Join(h.jobs(), id, bundle.SealedFile), []byte("left"), 0o600))
	}
	tg := h.probe(local.New())
	j, err := launcher.Launch(ctx, local.New(), tg, runner, job(), start)
	must(t, err)
	ids := h.jobDirs()
	if len(ids) != jobdir.Keep || ids[len(ids)-1] != j.ID {
		t.Fatalf("%d jobs kept: %v", len(ids), ids)
	}
	for _, id := range ids[:len(ids)-1] {
		if _, err := os.Stat(filepath.Join(h.jobs(), id, bundle.SealedFile)); err == nil {
			t.Fatalf("job %s still has its sealed bundle", id)
		}
	}
	if _, err := os.Stat(filepath.Join(j.Dir, bundle.SealedFile)); err != nil {
		t.Fatal("the new job lost its bundle:", err)
	}
}
