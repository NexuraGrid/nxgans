package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func cmdPlan(t *testing.T, c modules.Command, fired []string, fake *porttest.FakeTransport) ([]string, string, error) {
	t.Helper()
	r := c.Fired(fired)
	changes, err := r.Plan(context.Background(), fake)
	if err != nil || len(changes) == 0 {
		return nil, "", err
	}
	return changes[0].Commands, changes[0].Summary, nil
}

func TestCommandOnChangeRunsOnlyWhenATriggerChanged(t *testing.T) {
	c := modules.Command{Name: "migrate", Run: "php artisan migrate --force", Dir: "/srv/app", User: "deploy",
		OnChange: []string{"repo[/srv/app]", "env-file[/srv/app/.env]"}}

	cmds, summary, err := cmdPlan(t, c, []string{"repo[/srv/app]"}, porttest.NewFake())

	want := []string{"runuser -u 'deploy' -- sh -c " + shq("cd -- '/srv/app' && php artisan migrate --force")}
	if err != nil || !reflect.DeepEqual(cmds, want) || summary != "run (repo[/srv/app] changed)" {
		t.Fatalf("got %q %q err=%v", cmds, summary, err)
	}
	if cmds, _, _ := cmdPlan(t, c, nil, porttest.NewFake()); cmds != nil {
		t.Fatalf("nothing changed, got %q", cmds)
	}
}

func TestCommandUnlessSkipsWhenTheCheckPasses(t *testing.T) {
	c := modules.Command{Name: "seed", Run: "./seed.sh && touch .seeded", Dir: "/srv/app", Unless: "test -f .seeded"}
	check := "sh -c " + shq("cd -- '/srv/app' && test -f .seeded")

	if cmds, _, err := cmdPlan(t, c, nil, porttest.NewFake().On(check, ports.Output{})); err != nil || cmds != nil {
		t.Fatalf("check passed, got %q err=%v", cmds, err)
	}
	cmds, summary, err := cmdPlan(t, c, nil, porttest.NewFake().On(check, ports.Output{ExitCode: 1}))
	if err != nil || summary != "run (unless check failed)" || !reflect.DeepEqual(cmds, []string{"sh -c " + shq("cd -- '/srv/app' && ./seed.sh && touch .seeded")}) {
		t.Fatalf("got %q %q err=%v", cmds, summary, err)
	}
}

func TestCommandOnChangeAndUnlessBothGate(t *testing.T) {
	c := modules.Command{Name: "x", Run: "do-it", OnChange: []string{"compose[shop]"}, Unless: "is-done"}
	fake := porttest.NewFake() // unless is not even asked when nothing fired
	if cmds, _, err := cmdPlan(t, c, nil, fake); err != nil || cmds != nil || len(fake.Ran) != 0 {
		t.Fatalf("got %q err=%v ran=%v", cmds, err, fake.Ran)
	}
	if cmds, _, _ := cmdPlan(t, c, []string{"compose[shop]"}, porttest.NewFake().On("sh -c 'is-done'", ports.Output{})); cmds != nil {
		t.Fatalf("check passed, got %q", cmds)
	}
}

func TestCommandAlwaysRunsEveryTime(t *testing.T) {
	c := modules.Command{Name: "warm", Run: "curl -fsS http://127.0.0.1:3000/ >/dev/null", Always: true}
	cmds, summary, err := cmdPlan(t, c, nil, porttest.NewFake())
	if err != nil || summary != "run (always)" || len(cmds) != 1 {
		t.Fatalf("got %q %q err=%v", cmds, summary, err)
	}
}

func TestCommandUnlessErrorIsReported(t *testing.T) {
	c := modules.Command{Name: "x", Run: "a", Unless: "b"}
	if _, _, err := cmdPlan(t, c, nil, porttest.NewFake()); err == nil {
		t.Fatal("a transport error must not be taken for a failed check")
	}
}

func TestCommandValidation(t *testing.T) {
	cases := map[string]modules.Command{
		"needs unless, on_change, always: true or manual: true": {Name: "x", Run: "a"},
		"always cannot be combined with unless or on_change":    {Name: "x", Run: "a", Always: true, Unless: "b"},
		"needs run":                          {Name: "x", Always: true},
		`invalid command name "a b"`:         {Name: "a b", Run: "a", Always: true},
		"dir must be absolute and canonical": {Name: "x", Run: "a", Always: true, Dir: "srv/app"},
		`invalid user name "Bad User"`:       {Name: "x", Run: "a", Always: true, User: "Bad User"},
	}
	for want, c := range cases {
		if _, _, err := cmdPlan(t, c, nil, porttest.NewFake()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got err=%v", want, err)
		}
	}
}

func TestCommandIsTriggered(t *testing.T) {
	var r ports.Resource = modules.Command{Name: "x", Run: "a", OnChange: []string{"repo[/a]"}}
	tr, ok := r.(ports.Triggered)
	if !ok || !reflect.DeepEqual(tr.Triggers(), []string{"repo[/a]"}) || r.ID() != "command[x]" {
		t.Fatalf("got %v %v", ok, r.ID())
	}
}
