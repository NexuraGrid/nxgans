package jobdir

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// The lock and the retention below run as POSIX sh through a transport, so
// the launcher runs them over SSH and the runner runs them on the target
// itself, with the same code. The lock needs flock (util-linux), so it is
// for Linux targets; Windows targets get theirs with T5.

// BusyError is returned by Acquire when another job of the host is running.
type BusyError struct{ Holder string }

func (e *BusyError) Error() string {
	holder := e.Holder
	if !IsID(holder) { // the lock's bytes are never echoed as they are
		holder = "(unreadable ID)"
	}
	return "job " + holder + " is running (nxgans jobs status)"
}

// guard serializes every lock operation of a jobs root with flock, so
// reading the holder, checking it and replacing it happen as one step.
func guard(root, body string) string {
	return "set -e\n" +
		"command -v flock >/dev/null || { echo 'flock is required (util-linux)' >&2; exit 70; }\n" +
		"mkdir -p -m 0700 -- " + q(root) + "\n" +
		"exec 9>>" + q(path.Join(root, ".lock.guard")) + "\n" +
		"flock -w 30 9 || { echo 'timed out waiting for the jobs lock' >&2; exit 75; }\n" +
		body
}

// Acquire takes the lock of the jobs root for job id: one job per host at a
// time. A lock whose holder is no longer alive is stale and taken over.
// alive is a shell condition that succeeds while the job named in $holder
// runs (for example "systemctl is-active --quiet -- \"nxgans-job-$holder\"");
// $lock names the lock file, so it can also look at when the lock was taken.
func Acquire(ctx context.Context, t ports.Transport, root, id, alive string) error {
	if !IsID(id) {
		return fmt.Errorf("invalid job ID %q", id)
	}
	lock := q(path.Join(root, lockFile))
	tmp := q(path.Join(root, lockFile+".tmp"))
	body := "lock=" + lock + "\n" +
		"if [ -s \"$lock\" ]; then\n" +
		"  holder=$(head -c 64 -- \"$lock\")\n" +
		"  if " + alive + "; then printf '%s' \"$holder\"; exit 3; fi\n" +
		"fi\n" +
		"printf '%s\\n' " + q(id) + " > " + tmp + "\n" +
		"mv -f -- " + tmp + " " + lock + "\n"
	out, err := t.Run(ctx, guard(root, body))
	if err != nil {
		return fmt.Errorf("take the jobs lock: %w", err)
	}
	switch out.ExitCode {
	case 0:
		return nil
	case 3:
		return &BusyError{Holder: strings.TrimSpace(out.Stdout)}
	}
	return fmt.Errorf("take the jobs lock: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
}

// Release drops the lock of the jobs root if job id holds it.
func Release(ctx context.Context, t ports.Transport, root, id string) error {
	lock := q(path.Join(root, lockFile))
	body := "if [ \"$(head -c 64 -- " + lock + " 2>/dev/null)\" = " + q(id) + " ]; then rm -f -- " + lock + "; fi\n"
	out, err := t.Run(ctx, guard(root, body))
	if err != nil {
		return fmt.Errorf("release the jobs lock: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("release the jobs lock: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// ErrLockLost is returned by Holding when job id no longer holds the lock:
// it was taken over as stale while the job was being launched.
var ErrLockLost = errors.New("the jobs lock was taken over by another job")

// lostCode is the exit code of Holding's check, with lostMarker on stderr.
const (
	lostCode   = 76
	lostMarker = "nxgans-jobs-lock: not held"
)

// Holding runs script under the guard of the jobs root, only while job id
// holds the lock, so no other launcher can take the lock over in between.
func Holding(ctx context.Context, t ports.Transport, root, id, script string) error {
	lock := q(path.Join(root, lockFile))
	body := "if [ \"$(head -c 64 -- " + lock + " 2>/dev/null | tr -d '\\n')\" != " + q(id) + " ]; then echo '" + lostMarker + "' >&2; exit " + strconv.Itoa(lostCode) + "; fi\n" + script
	out, err := t.Run(ctx, guard(root, body))
	if err != nil {
		return err
	}
	if out.ExitCode == lostCode && strings.Contains(out.Stderr, lostMarker) {
		return ErrLockLost
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

// Prune keeps the newest keep jobs of the jobs root and the job current,
// deleting the older ones, and deletes the sealed bundle left in any kept
// job but current (a job interrupted by a restart). Only directories named
// like job IDs are touched.
func Prune(ctx context.Context, t ports.Transport, root, current string, keep int, sealedFile string) error {
	// NUL-separated, so a name holding a newline cannot pass for a job ID.
	out, err := t.Run(ctx, "if [ -d "+q(root)+" ]; then cd -- "+q(root)+" && find . -mindepth 1 -maxdepth 1 -print0; fi")
	if err != nil {
		return fmt.Errorf("list the jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("list the jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	var ids []string
	for _, name := range strings.Split(out.Stdout, "\x00") {
		name = strings.TrimPrefix(name, "./")
		if IsID(name) && name != current {
			ids = append(ids, name)
		}
	}
	slices.Sort(ids)
	slices.Reverse(ids) // newest first
	if current != "" {
		keep-- // the current job counts
	}
	keep = max(keep, 0)
	var cmds []string
	for i, id := range ids {
		dir := q(path.Join(root, id))
		if i >= keep {
			cmds = append(cmds, "rm -rf -- "+dir)
		} else {
			cmds = append(cmds, "rm -f -- "+q(path.Join(root, id, sealedFile)))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	out, err = t.Run(ctx, strings.Join(cmds, " && "))
	if err != nil {
		return fmt.Errorf("delete old jobs: %w", err)
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("delete old jobs: exited %d: %s", out.ExitCode, strings.TrimSpace(out.Stderr))
	}
	return nil
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
