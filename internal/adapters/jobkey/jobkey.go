// Package jobkey keeps the key of a detached job's sealed bundle off the
// target's disk. On Linux (and any other non-Windows system) the key is a file in /run (a tmpfs, so RAM only):
// /run/nxgans/jobs/<id>.key for a root job, $XDG_RUNTIME_DIR/nxgans/jobs/<id>.key
// (/run/user/<uid>/...) for a rootless one. On Windows it sits in the job
// directory as key.dpapi, protected with DPAPI for the local machine, so only
// that machine can open it. Take reads the key and deletes it before the
// runner does anything else, so a key is used once.
package jobkey

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// WindowsFile is the name of the DPAPI-protected key inside a Windows job
// directory.
const WindowsFile = "key.dpapi"

// MaxKeySize bounds a key file. An age key is about 75 bytes; a longer file
// is refused, never cut.
const MaxKeySize = 4096

// ErrGone is returned when the key is not there: the target restarted (the
// tmpfs was emptied) or the job already ran.
var ErrGone = errors.New("the job key is gone (the target restarted, or the job already ran)")

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ID returns the job ID of jobDir, its last element, and checks it can name
// a key file.
func ID(jobDir string) (string, error) {
	id := filepath.Base(filepath.Clean(jobDir))
	if !validID.MatchString(id) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid job ID %q (job directory %s)", id, jobDir)
	}
	return id, nil
}

// LinuxPath is where the key of job id lives on a Linux target: under /run
// for a root job, under the user's runtime directory for a rootless one.
func LinuxPath(root bool, runtimeDir, id string) string {
	if root {
		return path.Join("/run/nxgans/jobs", id+".key")
	}
	return path.Join(runtimeDir, "nxgans/jobs", id+".key")
}

// Take reads the key of the job in jobDir, deletes it and returns it.
func Take(jobDir string) (string, error) {
	id, err := ID(jobDir)
	if err != nil {
		return "", err
	}
	return take(jobDir, id)
}
