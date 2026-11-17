package tui

// SetOwnership replaces how file owners are read and changed, so tests can
// simulate an inventory owned by another user. It returns a restore func.
func SetOwnership(of func(path string) (uid, gid int, err error), ch func(path string, uid, gid int) error) func() {
	oldOf, oldCh := ownerOf, chown
	ownerOf, chown = of, ch
	return func() { ownerOf, chown = oldOf, oldCh }
}
