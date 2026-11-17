//go:build unix

package tui

import (
	"fmt"
	"os"
	"syscall"
)

// ownerOf and chown read and change a file's owner; tests replace them.
var (
	ownerOf = func(path string) (uid, gid int, err error) {
		info, err := os.Stat(path)
		if err != nil {
			return 0, 0, err
		}
		st := info.Sys().(*syscall.Stat_t)
		return int(st.Uid), int(st.Gid), nil
	}
	chown = os.Chown
)

// hardLinks reports how many names the file has.
func hardLinks(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink)
	}
	return 1
}

// keepOwner gives path the owner and group of the inventory inv, when they
// differ. It fails instead of saving a file with another owner.
func keepOwner(path, inv string) error {
	uid, gid, err := ownerOf(inv)
	if err != nil {
		return err
	}
	cu, cg, err := ownerOf(path)
	if err != nil {
		return err
	}
	if cu == uid && cg == gid {
		return nil
	}
	if err := chown(path, uid, gid); err != nil {
		if pe, ok := err.(*os.PathError); ok {
			err = pe.Err
		}
		return fmt.Errorf("cannot keep the owner (uid %d, gid %d) of %s: %w", uid, gid, inv, err)
	}
	return nil
}
