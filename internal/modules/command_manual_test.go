package modules_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

var rebuild = modules.Command{Name: "rebuild", Run: "docker compose -p web up -d --build", Manual: true}

func TestManualCommandNeverRunsInPlanOrApply(t *testing.T) {
	fake := porttest.NewFake()
	changes, err := rebuild.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 || len(fake.Ran) != 0 {
		t.Fatalf("changes=%v ran=%v err=%v", changes, fake.Ran, err)
	}
}

func TestInvokedManualCommandRuns(t *testing.T) {
	changes, err := rebuild.Invoke().Plan(context.Background(), porttest.NewFake())
	want := []string{"sh -c 'docker compose -p web up -d --build'"}
	if err != nil || len(changes) != 1 || changes[0].Summary != "run (manual)" || !reflect.DeepEqual(changes[0].Commands, want) {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestManualCannotBeCombined(t *testing.T) {
	for _, c := range []modules.Command{
		{Name: "a", Run: "true", Manual: true, Always: true},
		{Name: "a", Run: "true", Manual: true, Unless: "true"},
		{Name: "a", Run: "true", Manual: true, OnChange: []string{"compose[web]"}},
	} {
		_, err := c.Invoke().Plan(context.Background(), porttest.NewFake().On("sh -c 'true'", ports.Output{}))
		if err == nil || err.Error() != "command[a]: manual cannot be combined with always, unless or on_change" {
			t.Errorf("%+v: err=%v", c, err)
		}
	}
}

// A command without manual still needs a trigger.
func TestCommandWithoutTriggerOrManualIsStillAnError(t *testing.T) {
	_, err := modules.Command{Name: "a", Run: "true"}.Plan(context.Background(), porttest.NewFake())
	if err == nil || err.Error() != "command[a]: needs unless, on_change, always: true or manual: true (a command that runs on every apply must say so)" {
		t.Fatalf("err=%v", err)
	}
}
