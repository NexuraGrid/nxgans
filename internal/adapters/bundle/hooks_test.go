package bundle_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/bundle"
	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
)

// The hooks travel with the job, sealed: their URLs may hold tokens (S8e).
func TestHooksTravelSealedInTheBundle(t *testing.T) {
	b := bundle.Bundle{Version: "v1", Host: "web1", OS: "linux", Hooks: []hooks.Hook{
		{On: []string{"failure"}, Sinks: []hooks.Sink{{Name: "ops", Slack: "https://hooks.slack.com/services/T0KEN-xyz"}, {Command: []string{"logger", "nxgans"}}}},
	}}
	sealed, key, err := bundle.Seal(b)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("T0KEN-xyz")) || bytes.Contains(sealed, []byte("hooks.slack.com")) {
		t.Fatal("the sealed bundle shows a hook URL")
	}
	got, err := bundle.Open(sealed, key, "v1")
	if err != nil || !reflect.DeepEqual(got, b) {
		t.Fatalf("got %#v, %v", got, err)
	}
}
