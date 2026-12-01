package launcher

import "time"

// SetPaths points the probe at test directories: the systemd marker, the
// base of user runtime directories and the filesystem types that count as
// RAM (instead of tmpfs and ramfs). It returns a function restoring them.
func SetPaths(marker, runtimeBase string, fs ...string) func() {
	oldMarker, oldBase, oldFS := systemdMarker, userRuntimeBase, ramFS
	systemdMarker, userRuntimeBase, ramFS = marker, runtimeBase, fs
	return func() { systemdMarker, userRuntimeBase, ramFS = oldMarker, oldBase, oldFS }
}

// SystemdRun is the command line that starts the unit of job.
var SystemdRun = systemdRun

// SetWinWaits shortens how long WinCancel and a Windows launch wait.
func SetWinWaits(cancel, start time.Duration) func() {
	oldCancel, oldStart := cancelWait, startWait
	cancelWait, startWait = cancel, start
	return func() { cancelWait, startWait = oldCancel, oldStart }
}

// WinAlive is the alive condition of the Windows jobs lock.
var WinAlive = winAlive
