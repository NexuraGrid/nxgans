package engine_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

// batchedStub records the peers of every Observe call in calls.
type batchedStub struct {
	stubResource
	calls    *[][]string
	observed bool
}

func (b batchedStub) Observe(_ context.Context, _ ports.Transport, peers []ports.Resource) []ports.Resource {
	var ids []string
	out := make([]ports.Resource, len(peers))
	for i, p := range peers {
		s := p.(batchedStub)
		ids = append(ids, s.id)
		s.observed = true
		out[i] = s
	}
	*b.calls = append(*b.calls, ids)
	return out
}

func (b batchedStub) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	if !b.observed {
		panic(b.id + " was planned without being observed")
	}
	return b.stubResource.Plan(ctx, t)
}

// batch builds one batchedStub per id; the ids in changing have a change.
func batch(calls *[][]string, ids []string, changing ...string) []ports.Resource {
	var out []ports.Resource
	for _, id := range ids {
		s := stubResource{id: id}
		for _, c := range changing {
			if c == id {
				s.changes = []domain.Change{{Resource: id, Commands: []string{"do"}}}
			}
		}
		out = append(out, batchedStub{stubResource: s, calls: calls})
	}
	return out
}

func reportIDs(rep domain.HostReport) []string {
	var ids []string
	for _, r := range rep.Resources {
		ids = append(ids, r.Resource)
	}
	return ids
}

func TestPlanObservesBatchedResourcesOnce(t *testing.T) {
	var calls [][]string
	res := batch(&calls, []string{"a", "b", "c"}, "a", "b")
	// A resource of another kind in between neither joins nor splits the batch.
	res = append(res[:1:1], append([]ports.Resource{stubResource{id: "other"}}, res[1:]...)...)

	rep := engine.Plan(context.Background(), "web1", porttest.NewFake(), res)

	if want := [][]string{{"a", "b", "c"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("observed %v, want %v", calls, want)
	}
	if got, want := reportIDs(rep), []string{"a", "other", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("report order %v, want %v", got, want)
	}
}

func TestApplyWithoutChangesObservesOnce(t *testing.T) {
	var calls [][]string
	engine.Apply(context.Background(), "web1", porttest.NewFake(), batch(&calls, []string{"a", "b", "c"}))
	if want := [][]string{{"a", "b", "c"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("observed %v, want %v", calls, want)
	}
}

// After a change what was read is stale. The batches start again at one
// resource and double, so a run that changes everything never reads the same
// long list again and again.
func TestApplyObservesAgainAfterAChange(t *testing.T) {
	var calls [][]string
	fake := porttest.NewFake().On("do", ports.Output{})
	engine.Apply(context.Background(), "web1", fake, batch(&calls, []string{"a", "b", "c", "d", "e"}, "a"))
	if want := [][]string{{"a", "b", "c", "d", "e"}, {"b"}, {"c", "d"}, {"e"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("observed %v, want %v", calls, want)
	}
}

// A change of any other resource, also one that failed half way, makes what
// was read stale too.
func TestApplyObservesAgainAfterAFailedChangeOfAnotherResource(t *testing.T) {
	var calls [][]string
	res := batch(&calls, []string{"a", "b"})
	other := stubResource{id: "other", changes: []domain.Change{{Commands: []string{"boom"}}}}
	fake := porttest.NewFake().On("boom", ports.Output{ExitCode: 1})

	engine.Apply(context.Background(), "web1", fake, []ports.Resource{res[0], other, res[1]})

	if want := [][]string{{"a", "b"}, {"b"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("observed %v, want %v", calls, want)
	}
}
