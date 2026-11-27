//go:build !windows

package jobkey

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// runtimeDir is the runtime directory of a rootless job: the one systemd
// gives a user unit, else /run/user/<uid>.
func runtimeDir() string {
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return d
	}
	return "/run/user/" + strconv.Itoa(os.Geteuid())
}

func take(_, id string) (string, error) {
	p := LinuxPath(os.Geteuid() == 0, runtimeDir(), id)
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", p, ErrGone)
	}
	if err != nil {
		return "", fmt.Errorf("job key: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("job key %s is not a regular file", p)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("job key %s is accessible by other users (mode %04o)", p, info.Mode().Perm())
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return "", fmt.Errorf("job key %s belongs to another user (uid %d)", p, st.Uid)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("job key: %w", err)
	}
	if err := os.Remove(p); err != nil {
		return "", fmt.Errorf("job key: cannot delete it before use: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}
