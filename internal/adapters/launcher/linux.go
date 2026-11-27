// Package launcher starts detached jobs on a target over the transport apply
// uses. On Linux a job is a transient systemd unit running "nxgans runner
// <job-dir>": a system unit for a root job (nxgans runs as root there, with
// user root or become), a user unit for a rootless one, which needs linger.
// Nothing is enabled at boot and no system setting is changed; nxgans writes
// only under its own directories.
package launcher

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobdir"
	"github.com/NexuraGrid/nxgans/internal/adapters/jobkey"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// RefusedError is a host that cannot run detached jobs. Probe returns it
// before anything is written on the host.
type RefusedError struct{ msg string }

func (e *RefusedError) Error() string { return e.msg }

func refused(format string, args ...any) error {
	return &RefusedError{msg: fmt.Sprintf(format, args...)}
}

// StopMargin is how long a unit may run past the job's time limit before
// systemd stops it: the runner's own limit fires first, so the job ends as
// timeout and cleans up; systemd's is the backstop.
const StopMargin = 2 * time.Minute

// launchWindow is how long a lock taken by a job that has not started yet
// (no status.json) counts as held: the launcher takes the lock before the
// unit exists.
const launchWindow = 120

// idGlob matches a job ID (jobdir.NewID) as a shell pattern.
const idGlob = "[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z-[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]"

// Paths the probe looks at; tests point them elsewhere.
var (
	systemdMarker   = "/run/systemd/system" // exists when systemd is the init system
	userRuntimeBase = "/run/user"           // the runtime directory of user units
	rootKeyBase     = "/run"                // where jobkey keeps root keys
	ramFS           = []string{"tmpfs", "ramfs"}
)

// Target is a Linux host that can run detached jobs, as Probe found it.
type Target struct {
	Host       string // inventory name, for messages
	Root       bool   // a system unit (root) or a user unit (rootless)
	User       string // the user jobs run as
	UID        string
	Home       string
	RuntimeDir string // the user's runtime directory (rootless jobs)
}

// JobsRoot is the directory holding the host's jobs.
func (tg Target) JobsRoot() string { return jobdir.LinuxRoot(tg.Root, tg.Home) }

// Unit is the systemd unit of job id.
func Unit(id string) string { return "nxgans-job-" + id + ".service" }

// Probe checks, without writing anything, that the host can run detached
// jobs: systemd as init, flock for the jobs lock, the key's directory in RAM
// and, for a rootless job, linger for the user. root says how nxgans runs
// there: as root (user root or become; t then runs as root) or as the SSH
// user. A user with uid 0 always gets a root job.
func Probe(ctx context.Context, t ports.Transport, host string, root bool) (Target, error) {
	script := "[ -d " + q(systemdMarker) + " ] && command -v systemd-run >/dev/null && command -v systemctl >/dev/null || { echo refuse=systemd; exit 0; }\n" +
		"command -v flock >/dev/null || { echo refuse=flock; exit 0; }\n" +
		"printf 'user=%s\\nuid=%s\\nhome=%s\\n' \"$(id -un)\" \"$(id -u)\" \"$HOME\"\n" +
		"printf 'rootfs=%s\\n' \"$(stat -f -c %T -- " + q(rootKeyBase) + " 2>/dev/null)\"\n" +
		"printf 'userfs=%s\\n' \"$(stat -f -c %T -- \"" + userRuntimeBase + "/$(id -u)\" 2>/dev/null)\"\n"
	if !root {
		script += "printf 'linger=%s\\n' \"$(loginctl show-user -p Linger --value -- \"$(id -un)\" 2>/dev/null)\"\n"
	}
	out, err := t.Run(ctx, script)
	if err != nil {
		return Target{}, fmt.Errorf("%s: check service mode: %w", host, err)
	}
	if out.ExitCode != 0 {
		return Target{}, fmt.Errorf("%s: check service mode: exited %d: %s", host, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	v := map[string]string{}
	for _, line := range strings.Split(out.Stdout, "\n") {
		if k, val, ok := strings.Cut(line, "="); ok {
			v[k] = val
		}
	}
	switch v["refuse"] {
	case "systemd":
		return Target{}, refused("service mode is not supported on %s: no systemd", host)
	case "flock":
		return Target{}, refused("service mode is not supported on %s: no flock (util-linux)", host)
	}
	tg := Target{Host: host, User: v["user"], UID: v["uid"], Home: v["home"]}
	if _, err := strconv.Atoi(tg.UID); err != nil || tg.User == "" {
		return Target{}, fmt.Errorf("%s: check service mode: unexpected answer %q", host, out.Stdout)
	}
	// Whoever logs in as root runs root jobs: the runner, as root, looks for
	// the key under /run.
	tg.Root = tg.UID == "0"
	if root && !tg.Root {
		return Target{}, fmt.Errorf("%s: a root job needs nxgans to run as root there (user root or become), it runs as %s", host, tg.User)
	}
	keyBase, keyFS := rootKeyBase, v["rootfs"]
	if !tg.Root {
		if !strings.HasPrefix(tg.Home, "/") {
			return Target{}, fmt.Errorf("%s: check service mode: %s has no home directory", host, tg.User)
		}
		tg.RuntimeDir = path.Join(userRuntimeBase, tg.UID)
		if v["linger"] != "yes" {
			return Target{}, refused(`service mode needs linger for %s on %s: ask an administrator to run "loginctl enable-linger %s"`, tg.User, host, tg.User)
		}
		keyBase, keyFS = tg.RuntimeDir, v["userfs"]
	}
	if !slices.Contains(ramFS, keyFS) {
		return Target{}, refused("service mode is not supported on %s: %s is not in RAM (tmpfs), where the job key must be", host, keyBase)
	}
	return tg, nil
}

// Job is a launched job.
type Job struct {
	ID   string
	Dir  string // its directory on the host
	Unit string // its systemd unit
}

// Launch starts the job of b on the host Probe found, running the nxgans
// binary runner there (already on the host, of the same version as this
// one). It takes the host's jobs lock, prunes old jobs, writes the job
// directory with the sealed bundle and the key (in RAM, through stdin, never
// on a command line), and starts the unit, which ends after b.Timeout plus
// StopMargin at the latest. A failure after the first write undoes what it
// wrote, unless the unit already runs.
func Launch(ctx context.Context, t ports.Transport, tg Target, runner string, b bundle.Bundle, now time.Time) (Job, error) {
	if b.Timeout <= 0 {
		return Job{}, fmt.Errorf("%s: a job needs a time limit", tg.Host)
	}
	if b.OS != "linux" {
		return Job{}, fmt.Errorf("%s: the job is for %s, not linux", tg.Host, b.OS)
	}
	if !path.IsAbs(runner) {
		return Job{}, fmt.Errorf("%s: the runner binary must be an absolute path, got %q", tg.Host, runner)
	}
	// systemd expands % specifiers and $VARIABLES in the command it runs.
	for _, p := range []string{runner, tg.JobsRoot()} {
		if strings.ContainsAny(p, "%$") {
			return Job{}, fmt.Errorf("%s: %s holds %% or $, which systemd would expand: service mode cannot use it", tg.Host, p)
		}
	}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	id := jobdir.NewID(now)
	root := tg.JobsRoot()
	job := Job{ID: id, Dir: path.Join(root, id), Unit: Unit(id)}

	if err := jobdir.Acquire(ctx, t, root, id, alive(tg)); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	// From here on something is written: undo it on failure.
	keyPath := jobkey.LinuxPath(tg.Root, tg.RuntimeDir, id)
	launched := false
	defer func() {
		if !launched {
			rollback(context.WithoutCancel(ctx), t, tg, job, keyPath)
		}
	}()
	if err := jobdir.Prune(ctx, t, root, id, jobdir.Keep, bundle.SealedFile); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	sealedPath := path.Join(job.Dir, bundle.SealedFile)
	if err := run(ctx, t, "write the job", "umask 077\nchmod 0700 -- "+q(root)+"\nmkdir -m 0700 -- "+q(job.Dir)+"\n"+
		"cat > "+q(sealedPath+".tmp")+"\nmv -f -- "+q(sealedPath+".tmp")+" "+q(sealedPath)+"\n", sealed); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	// noclobber: the key is written to a new file only.
	if err := run(ctx, t, "write the job key", "umask 077\nmkdir -p -m 0700 -- "+q(path.Dir(keyPath))+"\nset -C\ncat > "+q(keyPath)+"\n", []byte(key)); err != nil {
		return Job{}, fmt.Errorf("%s: %w", tg.Host, err)
	}
	// Started under the lock's guard, and only while this job still holds
	// it: a launch slower than the launch window may have lost it.
	if err := jobdir.Holding(ctx, t, root, id, systemdRun(tg, job, runner, b.Timeout)); err != nil {
		return Job{}, fmt.Errorf("%s: start the job: %w", tg.Host, err)
	}
	launched = true
	return job, nil
}

// systemdRun starts the unit. Type=exec makes systemd-run return once the
// runner was started, so a binary that cannot run is reported here.
func systemdRun(tg Target, job Job, runner string, timeout time.Duration) string {
	limit := strconv.FormatInt(int64((timeout+StopMargin+time.Second-1)/time.Second), 10)
	args := []string{"systemd-run"}
	if tg.Root {
		args = append(args, "--collect", "--quiet")
	} else {
		args = append(args, "--user", "--collect", "--quiet")
	}
	args = append(args, "--unit="+job.Unit, "--description="+q("nxgans job "+job.ID),
		"-p", "Type=exec", "-p", "RuntimeMaxSec="+limit)
	if tg.Root {
		args = append(args, "-p", "User=root") // root's HOME and USER, as apply gets them through sudo
	}
	args = append(args, "--", q(runner), "runner", q(job.Dir))
	return userEnv(tg) + strings.Join(args, " ") + "\n"
}

// alive is the lock's shell condition (see jobdir.Acquire): the holder is
// a job ID and its unit is running, or it took the lock moments ago and has
// not started yet. A lock from the future (the clock stepped back) is stale.
func alive(tg Target) string {
	return "case $holder in " + idGlob + ") ;; *) false ;; esac && " +
		"{ { " + userEnv(tg) + "case $(systemctl " + userFlag(tg) + "show -p ActiveState --value -- \"nxgans-job-$holder.service\" 2>/dev/null) in " +
		"active|activating|deactivating|reloading) true ;; *) false ;; esac; } || " +
		"{ [ ! -e " + q(tg.JobsRoot()) + "/\"$holder\"/" + jobdir.StatusFile + " ] && " +
		"taken=$(stat -c %Y -- \"$lock\") && age=$(( $(date +%s) - taken )) && [ \"$age\" -ge 0 ] && [ \"$age\" -lt " + strconv.Itoa(launchWindow) + " ]; }; }"
}

// rollback deletes what Launch wrote for job and releases its lock, unless
// its unit runs: then the job owns them.
func rollback(ctx context.Context, t ports.Transport, tg Target, job Job, keyPath string) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out, err := t.Run(ctx, userEnv(tg)+"case $(systemctl "+userFlag(tg)+"show -p ActiveState --value -- "+q(job.Unit)+" 2>/dev/null) in "+
		"active|activating|deactivating|reloading) exit 3 ;; esac\n"+
		"rm -f -- "+q(keyPath)+"\nrm -rf -- "+q(job.Dir)+"\n")
	if err != nil || out.ExitCode != 0 {
		return
	}
	jobdir.Release(ctx, t, tg.JobsRoot(), job.ID)
}

func run(ctx context.Context, t ports.Transport, what, script string, stdin []byte) error {
	out, err := t.RunInput(ctx, "set -e\n"+script, stdin)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("%s: exited %d: %s", what, out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// userEnv points systemctl and systemd-run at the user's manager, which a
// session without pam_systemd does not announce.
func userEnv(tg Target) string {
	if tg.Root {
		return ""
	}
	return "XDG_RUNTIME_DIR=" + q(tg.RuntimeDir) + "; export XDG_RUNTIME_DIR; "
}

func userFlag(tg Target) string {
	if tg.Root {
		return ""
	}
	return "--user "
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Running reports the job that runs on the host, if any: the holder of the
// jobs lock while it is alive (the same condition the lock uses). root says
// how nxgans runs there, as for Probe. It only reads, and needs no systemd:
// a host where no job ever ran has no lock.
func Running(ctx context.Context, t ports.Transport, root bool) (string, error) {
	out, err := t.Run(ctx, "printf '%s\\n%s' \"$(id -u)\" \"$HOME\"")
	if err != nil {
		return "", fmt.Errorf("check for a running job: %w", err)
	}
	uid, home, _ := strings.Cut(out.Stdout, "\n")
	if out.ExitCode != 0 || uid == "" {
		return "", fmt.Errorf("check for a running job: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	tg := Target{Root: root || uid == "0", UID: uid, Home: home, RuntimeDir: path.Join(userRuntimeBase, uid)}
	if !tg.Root && !strings.HasPrefix(home, "/") {
		return "", nil // no home, so no jobs root either
	}
	out, err = t.Run(ctx, "lock="+q(path.Join(tg.JobsRoot(), "lock"))+"\n"+
		"[ -s \"$lock\" ] || exit 0\n"+
		"holder=$(head -c 64 -- \"$lock\")\n"+
		"if "+alive(tg)+"; then printf '%s' \"$holder\"; exit 3; fi\n")
	if err != nil {
		return "", fmt.Errorf("check for a running job: %w", err)
	}
	switch out.ExitCode {
	case 0:
		return "", nil
	case 3:
		return strings.TrimSpace(out.Stdout), nil
	}
	return "", fmt.Errorf("check for a running job: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}
