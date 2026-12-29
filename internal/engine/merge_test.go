package engine_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// installStub plans an install until a command of installed ran.
type installStub struct {
	name      string
	fake      *porttest.FakeTransport
	installed []string
	needs     string // plan fails until this command ran
}

func (s installStub) ID() string { return s.name }
func (s installStub) Plan(context.Context, ports.Transport) ([]domain.Change, error) {
	if s.needs != "" && !slices.Contains(s.fake.Ran, s.needs) {
		return nil, errors.New("not available")
	}
	for _, c := range s.installed {
		if slices.Contains(s.fake.Ran, c) {
			return nil, nil
		}
	}
	return []domain.Change{{Resource: s.name, Summary: "install", Commands: []string{"add " + s.name},
		Merge: domain.Merge{Command: "add " + domain.MergeItems, Item: s.name}}}, nil
}

func applied(rep domain.HostReport) []bool {
	var out []bool
	for _, r := range rep.Resources {
		out = append(out, r.Applied)
	}
	return out
}

func TestApplyInstallsConsecutivePackagesInOneCommand(t *testing.T) {
	fake := porttest.NewFake().On("add a b c", ports.Output{})
	var rs []ports.Resource
	for _, n := range []string{"a", "b", "c"} {
		rs = append(rs, installStub{name: n, fake: fake})
	}

	rep := engine.Apply(context.Background(), "web1", fake, rs)

	if rep.Failed() || !slices.Equal(applied(rep), []bool{true, true, true}) || !slices.Equal(fake.Ran, []string{"add a b c"}) {
		t.Fatalf("ran=%v rep=%+v", fake.Ran, rep)
	}
}

func TestApplyFallsBackToOneByOneWhenTheJoinedInstallFails(t *testing.T) {
	fake := porttest.NewFake().On("add a bad c", ports.Output{ExitCode: 1}).On("add a", ports.Output{}).
		On("add bad", ports.Output{ExitCode: 1, Stderr: "no such package"}).On("add c", ports.Output{})
	rs := []ports.Resource{installStub{name: "a", fake: fake, installed: []string{"add a"}},
		installStub{name: "bad", fake: fake}, installStub{name: "c", fake: fake, installed: []string{"add c"}}}

	rep := engine.Apply(context.Background(), "web1", fake, rs)

	want := []string{"add a bad c", "add a", "add bad", "add c"}
	if !slices.Equal(fake.Ran, want) || !slices.Equal(applied(rep), []bool{true, false, true}) || rep.Resources[1].Err == nil {
		t.Fatalf("ran=%v rep=%+v", fake.Ran, rep)
	}
}

// What the failed command did install, or a later one brought along as a
// dependency, is a success; the package that still needs installing carries
// the error.
func TestApplyBlamesOnlyWhatIsStillMissing(t *testing.T) {
	fake := porttest.NewFake().On("add app lib bad", ports.Output{ExitCode: 1}).On("add app", ports.Output{}).
		On("add bad", ports.Output{ExitCode: 1, Stderr: "script failed"})
	rs := []ports.Resource{installStub{name: "app", fake: fake, installed: []string{"add app"}},
		installStub{name: "lib", fake: fake, installed: []string{"add app"}}, installStub{name: "bad", fake: fake}}

	rep := engine.Apply(context.Background(), "web1", fake, rs)

	if !slices.Equal(applied(rep), []bool{true, true, false}) || rep.Resources[0].Err != nil || rep.Resources[1].Err != nil ||
		rep.Resources[2].Err == nil || len(rep.Resources[1].Changes) != 1 {
		t.Fatalf("ran=%v rep=%+v", fake.Ran, rep)
	}
}

// A package that needs an earlier one (a repository release) is planned again
// after that one was installed.
func TestApplyInstallsBeforePlanningAPackageThatNeedsIt(t *testing.T) {
	fake := porttest.NewFake().On("add release", ports.Output{}).On("add tool", ports.Output{})
	rs := []ports.Resource{installStub{name: "release", fake: fake}, installStub{name: "tool", fake: fake, needs: "add release"}}

	rep := engine.Apply(context.Background(), "web1", fake, rs)

	if rep.Failed() || !slices.Equal(fake.Ran, []string{"add release", "add tool"}) {
		t.Fatalf("ran=%v rep=%+v", fake.Ran, rep)
	}
}
