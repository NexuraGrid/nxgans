package engine_test

import (
	"context"
	"errors"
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
