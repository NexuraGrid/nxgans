// Package domain holds the core concepts of nxgans: desired-state changes and
// their results. It has no dependency on how hosts are reached.
package domain

// Change is a single difference between the desired and the actual state of
// a resource, together with the commands that reconcile it.
type Change struct {
	Resource string   // e.g. "user[juan]"
	Summary  string   // human readable description of the change
	Uploads  []Upload // files written before Commands run
	Commands []string // shell commands that apply the change, in order
	Merge    Merge    // set when apply may run it together with others
}

// Merge lets apply run one command for several consecutive changes with the
// same Command: MergeItems in it is replaced by their Items. Set it only when
// a failed command cannot leave a half-done item looking done.
type Merge struct {
	Command string
	Item    string // as written on the command line (quoted)
}

// MergeItems marks where Merge.Command takes the items.
const MergeItems = "\x00"

// Upload is a file written on the host. Its content travels over stdin, never
// on a command line, so secrets cannot be read from the process list.
type Upload struct {
	Path    string
	Content []byte
	Mode    uint32 // e.g. 0o600
	User    string // when set, the file is written as this user (runuser), not as root
	// Command, when set, writes the file instead of the default POSIX script
	// (for hosts without sh, such as Windows): it runs with Content on stdin,
	// and Mode and User are left to it.
	Command string
}

// ResourceReport is the outcome of planning (and optionally applying) one resource.
type ResourceReport struct {
	Resource string
	Changes  []Change
	Notes    []string // worth knowing, not changes (e.g. variables nxgans does not manage)
	Applied  bool
	Err      error
}

// HostReport aggregates every resource report for one host.
type HostReport struct {
	Host      string
	Resources []ResourceReport
}

// Changed reports whether any resource on the host has pending or applied changes.
func (h HostReport) Changed() bool {
	for _, r := range h.Resources {
		if len(r.Changes) > 0 {
			return true
		}
	}
	return false
}

// Failed reports whether any resource on the host failed.
func (h HostReport) Failed() bool {
	for _, r := range h.Resources {
		if r.Err != nil {
			return true
		}
	}
	return false
}
