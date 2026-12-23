package engine

import (
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// maxRound limits one joined command, in bytes as sudo quotes it (see
// quotedLen): it travels base64-encoded, a third longer, as one argument,
// which Linux limits to 128 KiB.
const maxRound = 90 << 10

// quotedLen is the length of s inside single quotes, where each quote of s
// takes four bytes.
func quotedLen(s string) int { return len(s) + 3*strings.Count(s, "'") }

// planTogether plans the ports.Together resources at the same time and
// returns their reports by index. Each Plan runs unchanged, so it still asks
// one thing after another (who owns the parent directories, then the file as
// that user); only the commands of different resources are joined.
func planTogether(ctx context.Context, t ports.Transport, resources []ports.Resource) map[int]domain.ResourceReport {
	var indexes []int
	for i, r := range resources {
		if p, ok := r.(ports.Together); ok && p.PlansTogether() {
			indexes = append(indexes, i)
		}
	}
	if len(indexes) < 2 {
		return map[int]domain.ResourceReport{} // nothing to join
	}
	rounds := &rounds{Transport: t, running: len(indexes)}
	reports := make([]domain.ResourceReport, len(indexes))
	var wg sync.WaitGroup
	for n, i := range indexes {
		wg.Go(func() {
			defer rounds.leave(ctx)
			reports[n] = planReport(ctx, seat{rounds, n}, resources[i])
		})
	}
	wg.Wait()
	byIndex := make(map[int]domain.ResourceReport, len(indexes))
	for n, i := range indexes {
		byIndex[i] = reports[n]
	}
	return byIndex
}

// rounds is the transport of plans that run at the same time. A command waits
// until every plan still running has asked for one; then they are sent
// together. While a round is sent every plan is waiting, so the inner
// transport is never used by two at once.
type rounds struct {
	ports.Transport
	mu      sync.Mutex
	running int // plans not finished yet
	waiting []*call
}

// seat is the transport of one of those plans.
type seat struct {
	*rounds
	plan int
}

type call struct {
	plan  int // at most one call of each plan waits
	cmd   string
	stdin []byte
	out   ports.Output
	err   error
	done  chan struct{}
}

func (r seat) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return r.RunInput(ctx, cmd, nil)
}

func (r seat) RunInput(ctx context.Context, cmd string, stdin []byte) (ports.Output, error) {
	c := &call{plan: r.plan, cmd: cmd, stdin: stdin, done: make(chan struct{})}
	r.mu.Lock()
	r.waiting = append(r.waiting, c)
	round := r.take()
	r.mu.Unlock()
	r.send(ctx, round)
	<-c.done
	return c.out, c.err
}

// leave ends one plan; the others may have been waiting only for it.
func (r *rounds) leave(ctx context.Context) {
	r.mu.Lock()
	r.running--
	round := r.take()
	r.mu.Unlock()
	r.send(ctx, round)
}

// take returns the waiting calls, in the order of their plans, when no plan is
// left to ask, or nil.
func (r *rounds) take() []*call {
	if len(r.waiting) < r.running {
		return nil
	}
	round := r.waiting
	r.waiting = nil
	slices.SortFunc(round, func(a, b *call) int { return a.plan - b.plan })
	return round
}

// send runs the calls of a round and wakes up their plans, all at the end.
func (r *rounds) send(ctx context.Context, round []*call) {
	var cmds []string
	answers := map[string]*answer{}
	for _, c := range round {
		if c.stdin != nil {
			c.out, c.err = r.Transport.RunInput(ctx, c.cmd, c.stdin)
		} else if answers[c.cmd] == nil {
			answers[c.cmd] = &answer{}
			cmds = append(cmds, c.cmd)
		}
	}
	for len(cmds) > 0 {
		script, size, n := "", 0, 0
		for n < len(cmds) {
			line := joined(cmds[n])
			if n > 0 && size+quotedLen(line) > maxRound {
				break
			}
			script += line
			size += quotedLen(line)
			n++
		}
		r.runJoined(ctx, script, cmds[:n], answers)
		cmds = cmds[n:]
	}
	for _, c := range round {
		if c.stdin == nil {
			c.out, c.err = answers[c.cmd].out, answers[c.cmd].err
		}
	}
	for _, c := range round {
		close(c.done)
	}
}

type answer struct {
	out ports.Output
	err error
}

// runJoined fills the answers of cmds with one command, script. An answer
// that does not come back whole is asked again on its own.
func (r *rounds) runJoined(ctx context.Context, script string, cmds []string, answers map[string]*answer) {
	var lines []string
	if len(cmds) > 1 {
		out, err := r.Transport.Run(ctx, script)
		if err != nil { // the connection or sudo: the same for all of them
			for _, cmd := range cmds {
				answers[cmd].err = err
			}
			return
		}
		lines = strings.Split(out.Stdout, "\n")
	}
	for i, cmd := range cmds {
		if len(lines) == len(cmds)+1 { // each line ends with \n
			if out, ok := parseJoined(lines[i]); ok {
				answers[cmd].out = out
				continue
			}
		}
		answers[cmd].out, answers[cmd].err = r.Transport.Run(ctx, cmd)
	}
}

// joined is the part of a joined command that runs cmd in its own shell and
// prints one line: base64(stdout \n base64(stderr \n exit code)). Everything
// a command prints is encoded, so the content of a file cannot pass for the
// answer of another command.
func joined(cmd string) string {
	return `{ e=$({ sh -c ` + q(cmd) + ` 3>&- </dev/null; printf '\n%s' "$?" >&2; } 2>&1 >&3 | base64 | tr -d '\n'); printf '\n%s' "$e"; } 3>&1 | base64 | tr -d '\n'; echo` + "\n"
}

func parseJoined(line string) (ports.Output, bool) {
	stdout, rest, ok := decodeCut(line)
	if !ok {
		return ports.Output{}, false
	}
	stderr, code, ok := decodeCut(rest)
	if !ok {
		return ports.Output{}, false
	}
	exit, err := strconv.Atoi(code)
	return ports.Output{Stdout: stdout, Stderr: stderr, ExitCode: exit}, err == nil
}

// decodeCut decodes s and cuts it at its last newline.
func decodeCut(s string) (before, after string, ok bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	i := strings.LastIndexByte(string(b), '\n')
	if err != nil || i < 0 {
		return "", "", false
	}
	return string(b[:i]), string(b[i+1:]), true
}
