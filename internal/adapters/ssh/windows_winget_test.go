package ssh_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	nxssh "github.com/NexuraGrid/nxgans/internal/adapters/ssh"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// fakeWinget emulates the winget subcommands nxgans uses. Installed packages
// are lines "ID VERSION" in $FAKE_WINGET/installed; every call is logged.
const fakeWinget = `#!/bin/sh
dir=$FAKE_WINGET
echo "$*" >> "$dir/calls"
sub=$1; shift
id=""; version=""; out=""
while [ $# -gt 0 ]; do
  case $1 in
    --id) id=$2; shift;;
    --version) version=$2; shift;;
    -o) out=$2; shift;;
  esac
  shift
done
touch "$dir/installed"
case $sub in
  export)
    printf '{"Sources":[{"Packages":[' > "$out"
    sep=""
    while read -r i v; do printf '%s{"PackageIdentifier":"%s","Version":"%s"}' "$sep" "$i" "$v" >> "$out"; sep=","; done < "$dir/installed"
    printf ']}]}' >> "$out";;
  show) case $id in Git.Git|Mozilla.Firefox) exit 0;; *) exit 20;; esac;;
  install)
    grep -v "^$id " "$dir/installed" > "$dir/tmp"; mv "$dir/tmp" "$dir/installed"
    echo "$id ${version:-2.47.0}" >> "$dir/installed";;
  uninstall)
    grep -v "^$id " "$dir/installed" > "$dir/tmp"; mv "$dir/tmp" "$dir/installed";;
esac
`

func TestWingetThroughRealPowerShell(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh not installed")
	}
	bin, state := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(bin, "powershell"), []byte("#!/bin/sh\nexec "+pwsh+" \"$@\"\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "winget"), []byte(fakeWinget), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_WINGET", state)
	cfg := setup(t, true)
	cfg.OS = "windows"
	tr, err := nxssh.Dial(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	ctx := context.Background()
	git := []ports.Resource{modules.WinPackage{Name: "Git.Git"}}

	if r := engine.Plan(ctx, "win1", tr, git).Resources[0]; r.Err != nil || len(r.Changes) != 1 || r.Changes[0].Summary != "install package" {
		t.Fatalf("plan: %+v", r)
	}
	if r := engine.Apply(ctx, "win1", tr, git).Resources[0]; r.Err != nil || !r.Applied {
		t.Fatalf("apply: %+v", r)
	}
	if r := engine.Plan(ctx, "win1", tr, git).Resources[0]; r.Err != nil || len(r.Changes) != 0 {
		t.Fatalf("plan after apply must have no changes: %+v", r)
	}

	pinned := []ports.Resource{modules.WinPackage{Name: "Git.Git", Version: "2.46.1"}}
	if r := engine.Apply(ctx, "win1", tr, pinned).Resources[0]; r.Err != nil || r.Changes[0].Summary != "change version 2.47.0 -> 2.46.1" {
		t.Fatalf("pin: %+v", r)
	}
	if got, _ := os.ReadFile(filepath.Join(state, "installed")); string(got) != "Git.Git 2.46.1\n" {
		t.Fatalf("installed = %q", got)
	}

	absent := []ports.Resource{modules.WinPackage{Name: "Git.Git", State: "absent"}}
	if r := engine.Apply(ctx, "win1", tr, absent).Resources[0]; r.Err != nil || r.Changes[0].Summary != "remove package 2.46.1" {
		t.Fatalf("absent: %+v", r)
	}
	if r := engine.Plan(ctx, "win1", tr, absent).Resources[0]; r.Err != nil || len(r.Changes) != 0 {
		t.Fatalf("absent again: %+v", r)
	}

	calls, _ := os.ReadFile(filepath.Join(state, "calls"))
	for _, want := range []string{
		"install --id Git.Git --exact --silent --accept-package-agreements --accept-source-agreements --disable-interactivity",
		"install --id Git.Git --exact --version 2.46.1 --force --silent",
		"uninstall --id Git.Git --exact --silent",
	} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("winget calls lack %q:\n%s", want, calls)
		}
	}
}
