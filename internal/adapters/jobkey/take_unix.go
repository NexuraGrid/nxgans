//go:build !windows

package jobkey

import (
	"errors"
	"fmt"
	"io"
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

// take opens the key without following a symbolic link and checks the open
// file itself, so the file checked is the file read. A key that fails a
// check is deleted too: a key is never used twice nor left behind.
func take(_, id string) (string, error) {
	p := LinuxPath(os.Geteuid() == 0, runtimeDir(), id)
	// O_NOFOLLOW refuses a symbolic link; O_NONBLOCK keeps a FIFO planted at
	// the path from blocking the runner (it is then refused as not regular).
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("%s: %w", p, ErrGone)
	case errors.Is(err, syscall.ELOOP):
		os.Remove(p) // the link only, never its target
		return "", fmt.Errorf("job key %s is not a regular file", p)
	case err != nil:
		os.Remove(p) // a key that cannot be used is not left behind either
		return "", fmt.Errorf("job key: %w", err)
	}
	defer f.Close()
	key, checkErr := read(f, p)
	if err := os.Remove(p); err != nil && checkErr == nil {
		return "", fmt.Errorf("job key: cannot delete it before use: %w", err)
	}
	if checkErr != nil {
		return "", checkErr
	}
	return key, nil
}

func read(f *os.File, p string) (string, error) {
	info, err := f.Stat()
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
	data, err := io.ReadAll(io.LimitReader(f, MaxKeySize+1))
	if err != nil {
		return "", fmt.Errorf("job key: %w", err)
	}
	if len(data) > MaxKeySize {
		return "", fmt.Errorf("job key %s is longer than %d bytes", p, MaxKeySize)
	}
	return strings.TrimSpace(string(data)), nil
}
