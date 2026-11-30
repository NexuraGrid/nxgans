// Package jobdir keeps the state of detached jobs on the target, so it can be
// read after any disconnect. Every job has a directory, named after its ID,
// under the jobs root of the host:
//
//	/var/lib/nxgans/jobs/<id>/          root jobs
//	~/.local/state/nxgans/jobs/<id>/    rootless jobs
//	C:\ProgramData\nxgans\jobs\<id>\    Windows
//
// It holds status.json (the job's state and counts), log (the text apply
// prints for that host) and report.json (one entry per resource). The jobs
// root also holds the per-host lock (see Acquire). status.json is read by
// later nxgans versions too (nxgans jobs), so new fields are added, never
// renamed or removed.
package jobdir

import (
	"crypto/rand"
	"encoding/hex"
	"path"
	"regexp"
	"time"
)

// Keep is how many jobs of a host are kept; older ones are deleted at launch.
const Keep = 20

// Files of a job directory.
const (
	StatusFile = "status.json"
	LogFile    = "log"
	ReportFile = "report.json"
	// CancelFile asks a Windows job's runner to stop (nxgans jobs cancel):
	// stopping its Scheduled Task would kill it before it cleans up.
	CancelFile = "cancel"
	lockFile   = "lock"
)

// idPattern matches the IDs NewID makes; anything else under the jobs root
// is not a job and is never touched.
var idPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$`)

// NewID returns a job ID that sorts by time: the UTC start time to the
// second and a random suffix, like 20261127T130000Z-3fa9c1.
func NewID(now time.Time) string {
	b := make([]byte, 3)
	rand.Read(b) // never fails (crypto/rand)
	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

// IsID reports whether name is a job ID made by NewID.
func IsID(name string) bool { return idPattern.MatchString(name) }

// LinuxRoot is the jobs root on a Linux target: /var/lib/nxgans/jobs for a
// root job, <home>/.local/state/nxgans/jobs for a rootless one.
func LinuxRoot(root bool, home string) string {
	if root {
		return "/var/lib/nxgans/jobs"
	}
	return path.Join(home, ".local/state/nxgans/jobs")
}

// WindowsRoot is the jobs root on a Windows target.
const WindowsRoot = `C:\ProgramData\nxgans\jobs`
