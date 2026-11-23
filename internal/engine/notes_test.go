package engine_test

import (
	"context"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

type notedResource struct{ notes []string }

func (notedResource) ID() string { return "env-file[/a/.env]" }
func (notedResource) Plan(context.Context, ports.Transport) ([]domain.Change, error) {
	panic("the engine must call PlanNotes on a resource that has it")
}
func (n notedResource) PlanNotes(context.Context, ports.Transport) ([]domain.Change, []string, error) {
	return nil, n.notes, nil
}

func TestPlanAndApplyKeepTheNotesOfAResource(t *testing.T) {
	r := notedResource{notes: []string{"1 variable is not managed: B (run nxgans adopt)"}}
	for name, rep := range map[string]domain.HostReport{
		"plan":  engine.Plan(context.Background(), "web1", porttest.NewFake(), []ports.Resource{r}),
		"apply": engine.Apply(context.Background(), "web1", porttest.NewFake(), []ports.Resource{r}),
	} {
		if len(rep.Resources) != 1 || len(rep.Resources[0].Notes) != 1 || rep.Resources[0].Notes[0] != r.notes[0] {
			t.Fatalf("%s: %+v", name, rep.Resources)
		}
		if rep.Changed() {
			t.Fatalf("%s: a note is not a change", name)
		}
	}
}
