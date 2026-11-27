package local

import (
	"slices"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/pwsh"
)

func TestArgvOnLinuxIsShC(t *testing.T) {
	name, args := Transport{}.argv("echo hi")
	if name != "sh" || !slices.Equal(args, []string{"-c", "echo hi"}) {
		t.Fatalf("%s %v", name, args)
	}
}

// On Windows a command runs as the SSH transport runs it: the same prepared
// script, encoded, in a non-interactive PowerShell without a profile.
func TestArgvOnWindowsIsTheEncodedPowerShellScript(t *testing.T) {
	name, args := Transport{windows: true}.argv("Get-Item C:\\")
	want := []string{"-NoProfile", "-NonInteractive", "-EncodedCommand", pwsh.Encode(pwsh.Script("Get-Item C:\\"))}
	if name != "powershell" || !slices.Equal(args, want) {
		t.Fatalf("%s %v", name, args)
	}
}
