package cli

import (
	"runtime/debug"
	"strconv"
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
	v := versionNumber()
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

// versionNumber is the version alone, as -V shows it first ("v1.2.3",
// "v1.2.3-dev", "dev").
func versionNumber() string {
	if Version != "" {
		return Version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return moduleVersion(info.Main.Version, buildSetting(info, "vcs.revision"))
}

func buildSetting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}

// moduleVersion turns the module version Go embeds into what -V shows: a
// tagged build shows its tag, a build after a tag shows that tag plus "-dev"
// (it contains commits the release does not), and a build with no tag behind
// it shows "dev".
func moduleVersion(v, rev string) string {
	v = strings.TrimSuffix(v, "+dirty")
	if v == "" || v == "(devel)" {
		return "dev"
	}
	if len(rev) < 12 || !strings.HasSuffix(v, "-"+rev[:12]) {
		return v
	}
	// Pseudo-version: strip "-<rev>" and the 14-digit timestamp before it.
	v = strings.TrimSuffix(v, "-"+rev[:12])
	if len(v) < 15 || v[len(v)-15] != '.' {
		return "dev" // vX.0.0-<time>-<rev>: no tag before this commit
	}
	v = v[:len(v)-15]
	if base, ok := strings.CutSuffix(v, ".0"); ok && strings.Contains(base, "-") {
		return base + "-dev" // vX.Y.Z-pre.0.<time>-<rev>: after tag vX.Y.Z-pre
	}
	// vX.Y.(Z+1)-0.<time>-<rev>: after release tag vX.Y.Z
	base, ok := strings.CutSuffix(v, "-0")
	dot := strings.LastIndex(base, ".")
	if !ok || dot < 0 {
		return "dev"
	}
	patch, err := strconv.Atoi(base[dot+1:])
	if err != nil || patch < 1 {
		return "dev"
	}
	return base[:dot+1] + strconv.Itoa(patch-1) + "-dev"
}
