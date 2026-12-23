package modules

import (
	"context"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// maxBatchNames limits the package names of one command, in bytes: the command
// travels base64-encoded as one argument, which Linux limits to 128 KiB.
const maxBatchNames = 32 << 10

var _ ports.Batched = Package{}

// observedPackage is a Package whose host state was already read. It plans
// like Package, with the recorded answers instead of new commands.
type observedPackage struct {
	Package
	answers map[string]ports.Output // by command
}

func (p observedPackage) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	return p.Package.Plan(ctx, replay{Transport: t, answers: p.answers})
}

// replay answers the recorded commands and runs any other one.
type replay struct {
	ports.Transport
	answers map[string]ports.Output
}

func (r replay) Run(ctx context.Context, cmd string) (ports.Output, error) {
	if out, ok := r.answers[cmd]; ok {
		return out, nil
	}
	return r.Transport.Run(ctx, cmd)
}

// Observe detects the package manager and queries every package of peers in
// one command (several for very long lists).
func (Package) Observe(ctx context.Context, t ports.Transport, peers []ports.Resource) []ports.Resource {
	out := make([]ports.Resource, len(peers))
	copy(out, peers)
	var names []string
	seen, size := map[string]bool{}, 0
	answers := map[string]ports.Output{}
	for _, r := range peers {
		p, ok := r.(Package)
		if !ok || seen[p.Name] {
			continue
		}
		if _, err := p.validate(); err != nil {
			continue // Plan reports it without asking the host
		}
		if size+len(p.Name) > maxBatchNames {
			queryPackages(ctx, t, names, answers)
			names, size = nil, 0
		}
		seen[p.Name] = true
		names = append(names, p.Name)
		size += len(p.Name) + len("'' ")
	}
	if len(names) > 0 {
		queryPackages(ctx, t, names, answers)
	}
	if len(answers) == 0 {
		return out
	}
	for i, r := range out {
		if p, ok := r.(Package); ok {
			out[i] = observedPackage{Package: p, answers: answers}
		}
	}
	return out
}

// queryPackages adds to answers what the detection and the query of each name
// print and exit with. Queries that fail for another reason than "not
// installed" are left out, so Plan runs them again and reports the error.
func queryPackages(ctx context.Context, t ports.Transport, names []string, answers map[string]ports.Output) {
	out, err := t.Run(ctx, batchQuery(names))
	if err != nil || out.ExitCode != 0 {
		return
	}
	lines := strings.Split(out.Stdout, "\n")
	code, manager, _ := strings.Cut(lines[0], "|")
	switch {
	case code == "3":
		answers[detectPackageManager] = ports.Output{ExitCode: 3}
		return
	case code != "0" || packageQuery(manager, "") == "":
		return
	}
	answers[detectPackageManager] = ports.Output{Stdout: manager + "\n"}
	for _, line := range lines[1:] {
		fields := strings.SplitN(line, "|", 3) // name|exit code|first line of output
		if len(fields) != 3 {
			continue
		}
		code, err := strconv.Atoi(fields[1])
		if err != nil || (code != 0 && code != packageNotInstalled) {
			continue
		}
		answers[packageQuery(manager, fields[0])] = ports.Output{Stdout: fields[2] + "\n", ExitCode: code}
	}
}

// batchQuery prints "exit code|manager", then a "name|exit code|first line of
// output" line per name.
func batchQuery(names []string) string {
	var b strings.Builder
	b.WriteString("pm=$(" + detectPackageManager + ")\n" +
		`printf '%s|%s\n' "$?" "$pm"` + "\ncase \"$pm\" in\n")
	for _, m := range []string{"apt", "dnf", "yum", "zypper", "pacman", "apk"} {
		b.WriteString(m + ") query() { " + packageQueryCmd[m] + `"$1"; };;` + "\n")
	}
	b.WriteString("*) exit 0;;\nesac\nnl='\n'\nfor n in")
	for _, n := range names {
		b.WriteString(" " + q(n))
	}
	b.WriteString(`; do out=$(query "$n" 2>/dev/null); printf '%s|%s|%s\n' "$n" "$?" "${out%%"$nl"*}"; done`)
	return b.String()
}
