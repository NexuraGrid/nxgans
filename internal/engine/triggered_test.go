package engine_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// listener records which of its triggers fired.
type listener struct {
	triggers []string
	fired    *[]string
}

func (l listener) ID() string         { return "command[x]" }
func (l listener) Triggers() []string { return l.triggers }
func (l listener) Fired(ids []string) ports.Resource {
	*l.fired = ids
	return l
}
func (l listener) Plan(context.Context, ports.Transport) ([]domain.Change, error) { return nil, nil }

func change(id string) stubResource {
	return stubResource{id: id, changes: []domain.Change{{Resource: id, Summary: "x", Commands: []string{"true " + id}}}}
}

func TestPlanFiresTriggersWithPendingChanges(t *testing.T) {
	var fired []string
	res := []ports.Resource{change("repo[/a]"), stubResource{id: "compose[b]"}, change("file[/c]"),
		listener{triggers: []string{"repo[/a]", "compose[b]", "file[/c]"}, fired: &fired}}

	engine.Plan(context.Background(), "h", porttest.NewFake(), res)

	if !reflect.DeepEqual(fired, []string{"repo[/a]", "file[/c]"}) {
		t.Fatalf("got %v", fired)
	}
}

func TestApplyFiresOnlyTriggersThatWereApplied(t *testing.T) {
	var fired []string
	failed := stubResource{id: "repo[/a]", err: errors.New("boom")}
	fake := porttest.NewFake().On("true file[/c]", ports.Output{})
	res := []ports.Resource{failed, change("file[/c]"), listener{triggers: []string{"repo[/a]", "file[/c]"}, fired: &fired}}

	engine.Apply(context.Background(), "h", fake, res)

	if !reflect.DeepEqual(fired, []string{"file[/c]"}) {
		t.Fatalf("got %v", fired)
	}
}

func TestNothingFiresWithoutChanges(t *testing.T) {
	fired := []string{"sentinel"}
	res := []ports.Resource{stubResource{id: "repo[/a]"}, listener{triggers: []string{"repo[/a]"}, fired: &fired}}

	engine.Plan(context.Background(), "h", porttest.NewFake(), res)

	if len(fired) != 0 {
		t.Fatalf("got %v", fired)
	}
}
