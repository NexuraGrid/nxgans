package cli

import (
	"runtime/debug"
	"strings"
)

// Version can be set at build time with
// -ldflags "-X github.com/NexuraGrid/nxgans/internal/cli.Version=v1.2.3".
// When empty, the module version from the build info is used.
var Version = ""

// versionString describes the running binary: its version plus the git commit
// and commit date that Go embeds when building from a git checkout, so users
// can compare their build against the repository.
func versionString() string {
	info, ok := debug.ReadBuildInfo()
	v := Version
	if v == "" && ok && info.Main.Version != "" && info.Main.Version != "(devel)" && !isPseudoVersion(info) {
		v = strings.TrimSuffix(info.Main.Version, "+dirty")
	}
	if v == "" {
		v = "dev"
	}
	if !ok {
		return "nxgans " + v
	}
	var rev, date string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.time":
			date = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	var extra []string
	if rev != "" {
		if len(rev) > 7 {
			rev = rev[:7]
		}
		if dirty {
			rev += "-dirty"
		}
		extra = append(extra, "commit "+rev)
	}
	if date != "" {
		extra = append(extra, date)
	}
	if len(extra) == 0 {
		return "nxgans " + v
	}
	return "nxgans " + v + " (" + strings.Join(extra, ", ") + ")"
}

// isPseudoVersion reports whether the module version is the pseudo-version Go
// derives from an untagged commit (it ends with the commit's 12-char prefix),
// which says nothing the commit and date do not already say.
func isPseudoVersion(info *debug.BuildInfo) bool {
	v := strings.TrimSuffix(info.Main.Version, "+dirty")
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 12 {
			return strings.HasSuffix(v, "-"+s.Value[:12])
		}
	}
	return false
}
