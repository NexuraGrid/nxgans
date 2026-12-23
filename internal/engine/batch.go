package engine

import (
	"context"
	"reflect"

	"github.com/NexuraGrid/nxgans/internal/ports"
)

// observer reads the state of ports.Batched resources ahead, several of the
// same type at once.
type observer struct {
	resources []ports.Resource
	observed  map[int]ports.Resource // by index in resources
	// window is how many resources to read at once; 0 means all of them. After
	// a change it starts again at 1 and doubles, so a run that changes every
	// resource does not read all the remaining ones after each change.
	window int
}

func newObserver(resources []ports.Resource) *observer {
	return &observer{resources: resources, observed: map[int]ports.Resource{}}
}

// at returns the resource at index i, observed when it is ports.Batched.
func (o *observer) at(ctx context.Context, t ports.Transport, i int) ports.Resource {
	if r, ok := o.observed[i]; ok {
		return r
	}
	first, ok := o.resources[i].(ports.Batched)
	if !ok {
		return o.resources[i]
	}
	kind := reflect.TypeOf(o.resources[i])
	var indexes []int
	var peers []ports.Resource
	for j := i; j < len(o.resources) && (o.window == 0 || len(peers) < o.window); j++ {
		if reflect.TypeOf(o.resources[j]) == kind {
			indexes, peers = append(indexes, j), append(peers, o.resources[j])
		}
	}
	o.window *= 2
	for n, r := range first.Observe(ctx, t, peers) {
		o.observed[indexes[n]] = r
	}
	return o.observed[i]
}

// forget drops what was read: the host changed since.
func (o *observer) forget() {
	clear(o.observed)
	o.window = 1
}
