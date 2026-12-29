package modules

import (
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
)

func TestOnlyPlainInstallsAreJoined(t *testing.T) {
	for _, m := range []string{"apt", "dnf", "pacman"} {
		p := Package{Name: "nginx"}
		merge := p.merge(m)
		if got := strings.ReplaceAll(merge.Command, domain.MergeItems, merge.Item); got != p.installCmd(m) {
			t.Errorf("%s: joined form of one package = %q, want %q", m, got, p.installCmd(m))
		}
	}
	// yum exits 0 with a name it does not have. apk and zypper count a package
	// whose install script failed as installed, which a joined command could
	// not tell from a healthy one.
	for _, m := range []string{"yum", "apk", "zypper"} {
		if got := (Package{Name: "nginx"}).merge(m); got != (domain.Merge{}) {
			t.Errorf("%s must not be joined: %+v", m, got)
		}
	}
	if got := (Package{Name: "nginx", Version: "1.2"}).merge("apt"); got != (domain.Merge{}) {
		t.Errorf("a pinned version must not be joined: %+v", got)
	}
}
