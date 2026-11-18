package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

type stubResource struct {
	id      string
	changes []domain.Change
	err     error
}

func (s stubResource) ID() string { return s.id }
func (s stubResource) Plan(context.Context, ports.Transport) ([]domain.Change, error) {
	return s.changes, s.err
}

func TestPlanDoesNotRunChangeCommands(t *testing.T) {
	fake := porttest.NewFake()
	res := stubResource{id: "user[juan]", changes: []domain.Change{{Resource: "user[juan]", Summary: "create", Commands: []string{"useradd juan"}}}}

	rep := engine.Plan(context.Background(), "web1", fake, []ports.Resource{res})

	if len(fake.Ran) != 0 {
		t.Fatalf("plan must not run commands, ran %v", fake.Ran)
	}
	if !rep.Changed() || rep.Resources[0].Applied {
		t.Fatalf("expected pending, not applied change: %+v", rep)
	}
}

func TestApplyRunsCommandsInOrder(t *testing.T) {
	fake := porttest.NewFake().On("a", ports.Output{}).On("b", ports.Output{})
	res := stubResource{id: "r", changes: []domain.Change{{Commands: []string{"a", "b"}}}}

	rep := engine.Apply(context.Background(), "web1", fake, []ports.Resource{res})

	if rep.Failed() || !rep.Resources[0].Applied {
		t.Fatalf("expected applied without error: %+v", rep)
	}
	if len(fake.Ran) != 2 || fake.Ran[0] != "a" || fake.Ran[1] != "b" {
		t.Fatalf("commands ran out of order: %v", fake.Ran)
	}
}

func TestApplyNoChangesRunsNothing(t *testing.T) {
	fake := porttest.NewFake()
	rep := engine.Apply(context.Background(), "web1", fake, []ports.Resource{stubResource{id: "r"}})
	if len(fake.Ran) != 0 || rep.Changed() || rep.Resources[0].Applied {
		t.Fatalf("in-sync resource must be untouched: ran=%v rep=%+v", fake.Ran, rep)
	}
}

func TestApplyStopsResourceOnNonZeroExit(t *testing.T) {
	fake := porttest.NewFake().On("a", ports.Output{ExitCode: 1, Stderr: "boom"})
	res := stubResource{id: "r", changes: []domain.Change{{Commands: []string{"a", "b"}}}}

	rep := engine.Apply(context.Background(), "web1", fake, []ports.Resource{res})

	if !rep.Failed() || len(fake.Ran) != 1 {
		t.Fatalf("expected failure after first command: ran=%v rep=%+v", fake.Ran, rep)
	}
}

func TestPlanErrorIsReportedAndOtherResourcesContinue(t *testing.T) {
	fake := porttest.NewFake()
	bad := stubResource{id: "bad", err: errors.New("cannot inspect")}
	good := stubResource{id: "good"}

	rep := engine.Plan(context.Background(), "web1", fake, []ports.Resource{bad, good})

	if len(rep.Resources) != 2 || rep.Resources[0].Err == nil || rep.Resources[1].Err != nil {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestApplyUploadsFilesOverStdinBeforeCommands(t *testing.T) {
	up := "umask 077 && mkdir -p -- '/etc/nxgans' && cat > '/etc/nxgans/web.env.nxgans-tmp' && chmod 0600 -- '/etc/nxgans/web.env.nxgans-tmp' && mv -f -- '/etc/nxgans/web.env.nxgans-tmp' '/etc/nxgans/web.env'"
	fake := porttest.NewFake().On(up, ports.Output{}).On("docker run", ports.Output{})
	res := stubResource{id: "r", changes: []domain.Change{{
		Uploads:  []domain.Upload{{Path: "/etc/nxgans/web.env", Content: []byte("SECRET=1\n"), Mode: 0o600}},
		Commands: []string{"docker run"},
	}}}

	rep := engine.Apply(context.Background(), "web1", fake, []ports.Resource{res})

	if rep.Failed() || len(fake.Ran) != 2 || fake.Ran[0] != up || fake.Ran[1] != "docker run" {
		t.Fatalf("ran %v rep=%+v", fake.Ran, rep)
	}
	if fake.Stdin[0] != "SECRET=1\n" || fake.Stdin[1] != "" {
		t.Fatalf("content must go over stdin only: %q", fake.Stdin)
	}
	for _, cmd := range fake.Ran {
		if strings.Contains(cmd, "SECRET") {
			t.Fatalf("secret leaked into command line: %s", cmd)
		}
	}
}

func TestApplyUploadsAsUserWithRunuser(t *testing.T) {
	inner := "(umask 022 && mkdir -p -- '/srv/shop') && umask 077 && cat > '/srv/shop/.env.nxgans-tmp' && chmod 0640 -- '/srv/shop/.env.nxgans-tmp' && mv -f -- '/srv/shop/.env.nxgans-tmp' '/srv/shop/.env'"
	up := "runuser -u 'deploy' -- sh -c '" + strings.ReplaceAll(inner, "'", `'\''`) + "'"
	fake := porttest.NewFake().On(up, ports.Output{})
	res := stubResource{id: "r", changes: []domain.Change{{
		Uploads: []domain.Upload{{Path: "/srv/shop/.env", Content: []byte("SECRET=1\n"), Mode: 0o640, User: "deploy"}},
	}}}

	rep := engine.Apply(context.Background(), "web1", fake, []ports.Resource{res})

	if rep.Failed() || len(fake.Ran) != 1 || fake.Ran[0] != up || fake.Stdin[0] != "SECRET=1\n" {
		t.Fatalf("ran %v rep=%+v", fake.Ran, rep)
	}
}

func TestApplyUploadsWithTheWriterTheResourceGives(t *testing.T) {
	fake := porttest.NewFake().On("WRITE C:\\app\\x.ini", ports.Output{})
	res := stubResource{id: "r", changes: []domain.Change{{
		Uploads: []domain.Upload{{Path: `C:\app\x.ini`, Content: []byte("SECRET=1\n"), Command: `WRITE C:\app\x.ini`}},
	}}}

	rep := engine.Apply(context.Background(), "win1", fake, []ports.Resource{res})

	if rep.Failed() || len(fake.Ran) != 1 || fake.Ran[0] != `WRITE C:\app\x.ini` || fake.Stdin[0] != "SECRET=1\n" {
		t.Fatalf("ran %v stdin %q rep=%+v", fake.Ran, fake.Stdin, rep)
	}
}

func TestNotifyReportsEachResourceAsItFinishes(t *testing.T) {
	fake := porttest.NewFake().On("useradd juan", ports.Output{})
	a := stubResource{id: "user[juan]", changes: []domain.Change{{Resource: "user[juan]", Summary: "create", Commands: []string{"useradd juan"}}}}
	b := stubResource{id: "group[docker]", err: errors.New("boom")}

	for _, tt := range []struct {
		name string
		run  func(func(domain.ResourceReport)) domain.HostReport
	}{
		{"plan", func(n func(domain.ResourceReport)) domain.HostReport {
			return engine.PlanNotify(context.Background(), "web1", fake, []ports.Resource{a, b}, n)
		}},
		{"apply", func(n func(domain.ResourceReport)) domain.HostReport {
			return engine.ApplyNotify(context.Background(), "web1", fake, []ports.Resource{a, b}, n)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var seen []domain.ResourceReport
			rep := tt.run(func(rr domain.ResourceReport) { seen = append(seen, rr) })
			if len(seen) != 2 || seen[0].Resource != "user[juan]" || seen[1].Err == nil {
				t.Fatalf("seen = %+v", seen)
			}
			if seen[0].Applied != rep.Resources[0].Applied || len(rep.Resources) != 2 {
				t.Fatalf("notified %+v, reported %+v", seen, rep.Resources)
			}
		})
	}
}
