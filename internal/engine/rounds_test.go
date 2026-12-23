package engine_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// shHost runs commands with the local sh and records them.
type shHost struct {
	ran  []string
	fail func(cmd string) error
	edit func(out *ports.Output)
}

func newShHost(t *testing.T) *shHost {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX sh")
	}
	return &shHost{}
}

func (h *shHost) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return h.RunInput(ctx, cmd, nil)
}

func (h *shHost) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	h.ran = append(h.ran, cmd)
	if h.fail != nil {
		if err := h.fail(cmd); err != nil {
			return ports.Output{}, err
		}
	}
	c := exec.CommandContext(ctx, "sh", "-c", cmd)
	c.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	out := ports.Output{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.ExitCode, err = exit.ExitCode(), nil
	}
	if h.edit != nil {
		h.edit(&out)
	}
	return out, err
}

func (h *shHost) Close() error { return nil }

// reader is a resource that runs cmds one after another and reports what
// each one gave as notes.
type reader struct {
	id       string
	cmds     []string
	stdin    []byte
	together bool
}

func (r reader) ID() string          { return r.id }
func (r reader) PlansTogether() bool { return r.together }
func (r reader) Plan(context.Context, ports.Transport) ([]domain.Change, error) {
	panic("the engine calls PlanNotes")
}

func (r reader) PlanNotes(ctx context.Context, t ports.Transport) ([]domain.Change, []string, error) {
	var notes []string
	for _, cmd := range r.cmds {
		out, err := t.RunInput(ctx, cmd, r.stdin)
		if err != nil {
			return nil, notes, err
		}
		notes = append(notes, fmt.Sprintf("%q %q %d", out.Stdout, out.Stderr, out.ExitCode))
	}
	return nil, notes, nil
}

// readers returns resources that use the shell in every way a round must not
// change: any output, exits, syntax errors, plans of different lengths.
func readers(together bool) []ports.Resource {
	cmds := [][]string{
		{"echo one", "echo two", "echo three"},
		{`printf 'no newline'`},
		{`printf 'many\n\n\n'`, "exit 3"},
		{`printf '\000\377\n0'`},
		{"echo out; echo err >&2; printf 'last' >&2; exit 7"},
		{"if"},
		{"cat; echo 'it'\\''s'"},
		{"true", "echo same"},
		{},
		{"echo same", "x=1; echo $x", "echo $x."},
	}
	var out []ports.Resource
	for i, c := range cmds {
		out = append(out, reader{id: fmt.Sprintf("r%d", i), cmds: c, together: together})
	}
	return out
}

func TestPlanInRoundsGivesTheSameReport(t *testing.T) {
	alone, together := newShHost(t), newShHost(t)
	want := engine.Plan(context.Background(), "web1", alone, readers(false))

	var notified []string
	got := engine.PlanNotify(context.Background(), "web1", together, readers(true), func(r domain.ResourceReport) { notified = append(notified, r.Resource) })

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("in rounds:\n%+v\none by one:\n%+v", got, want)
	}
	if !reflect.DeepEqual(notified, reportIDs(want)) {
		t.Fatalf("notified in order %v", notified)
	}
	if len(alone.ran) != 15 || len(together.ran) != 3 {
		t.Fatalf("ran %d commands one by one and %d in rounds, want 15 and 3", len(alone.ran), len(together.ran))
	}
}

// Files are checked right before they are written, so apply never plans ahead.
func TestApplyDoesNotPlanInRounds(t *testing.T) {
	host := newShHost(t)
	engine.Apply(context.Background(), "web1", host, readers(true))
	if len(host.ran) != 15 {
		t.Fatalf("ran %d commands, want 15", len(host.ran))
	}
}

func TestPlanInRoundsRunsTheSameCommandOnce(t *testing.T) {
	host := newShHost(t)
	res := []ports.Resource{reader{id: "a", cmds: []string{"echo x"}, together: true}, reader{id: "b", cmds: []string{"echo x"}, together: true}}
	rep := engine.Plan(context.Background(), "web1", host, res)
	if !reflect.DeepEqual(host.ran, []string{"echo x"}) || !reflect.DeepEqual(rep.Resources[0].Notes, rep.Resources[1].Notes) {
		t.Fatalf("ran %q, report %+v", host.ran, rep)
	}
}

func TestPlanInRoundsSplitsLongRounds(t *testing.T) {
	host := newShHost(t)
	var res []ports.Resource
	for i := range 40 {
		res = append(res, reader{id: fmt.Sprint(i), cmds: []string{fmt.Sprintf("echo %d # %s", i, strings.Repeat("'", 500))}, together: true})
	}
	rep := engine.Plan(context.Background(), "web1", host, res)
	for i, r := range rep.Resources {
		if want := []string{fmt.Sprintf(`"%d\n" "" 0`, i)}; !reflect.DeepEqual(r.Notes, want) {
			t.Fatalf("resource %d got %v err=%v", i, r.Notes, r.Err)
		}
	}
	if n := len(host.ran); n < 2 || n > 20 {
		t.Fatalf("ran %d commands, want a few", n)
	}
}

func TestPlanInRoundsKeepsStdinApart(t *testing.T) {
	host := newShHost(t)
	res := []ports.Resource{
		reader{id: "a", cmds: []string{"cat"}, stdin: []byte("secret"), together: true},
		reader{id: "b", cmds: []string{"cat"}, together: true},
	}
	rep := engine.Plan(context.Background(), "web1", host, res)
	if a, b := rep.Resources[0].Notes[0], rep.Resources[1].Notes[0]; a != `"secret" "" 0` || b != `"" "" 0` {
		t.Fatalf("got %s and %s", a, b)
	}
}

func TestPlanInRoundsReportsALostConnectionOnEveryResource(t *testing.T) {
	host := newShHost(t)
	lost := errors.New("connection lost")
	host.fail = func(string) error { return lost }
	rep := engine.Plan(context.Background(), "web1", host, readers(true)[:3])
	for _, r := range rep.Resources {
		if !errors.Is(r.Err, lost) {
			t.Fatalf("%s: got %v", r.Resource, r.Err)
		}
	}
	if len(host.ran) != 1 {
		t.Fatalf("ran %d commands on a lost connection", len(host.ran))
	}
}

// A host where the joined command does not work (no base64, a cut output)
// still gets a correct plan, one command at a time.
func TestPlanInRoundsFallsBackToOneByOne(t *testing.T) {
	want := engine.Plan(context.Background(), "web1", newShHost(t), readers(false))
	host := newShHost(t)
	host.edit = func(out *ports.Output) {
		if len(host.ran) == 1 {
			out.Stdout = out.Stdout[:len(out.Stdout)/2]
		}
	}
	if got := engine.Plan(context.Background(), "web1", host, readers(true)); !reflect.DeepEqual(got, want) {
		t.Fatalf("got:\n%+v\nwant:\n%+v", got, want)
	}
}

// The commands of a round go in the order of the resources, so two runs send
// the same bytes.
func TestPlanInRoundsKeepsTheOrderOfTheResources(t *testing.T) {
	host := newShHost(t)
	var res []ports.Resource
	for i := range 20 {
		res = append(res, reader{id: fmt.Sprint(i), cmds: []string{fmt.Sprintf("echo n%d.", i)}, together: true})
	}
	engine.Plan(context.Background(), "web1", host, res)
	last := -1
	for i := range 20 {
		at := strings.Index(host.ran[0], fmt.Sprintf("echo n%d.", i))
		if at <= last {
			t.Fatalf("command %d is out of order in %q", i, host.ran[0])
		}
		last = at
	}
}
