package hooks

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Delivery timing: each sink gets up to attempts tries of at most timeout
// each, waiting backoff after the first failure and doubling it after each
// next one. Tests replace them.
var (
	attempts = 3
	timeout  = 10 * time.Second
	backoff  = time.Second
)

// maxMessageFailures is how many failed resources Message lists.
const maxMessageFailures = 10

// client never follows a redirect: a 3xx is a failure, so a sink's request
// (and its token) is never replayed somewhere else.
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Fire sends ev to every sink of the hooks in hs that fire on ev.Outcome. A
// sink that several hooks select is sent once, and every sink is sent
// concurrently, retried as the delivery timing says until ctx is done. It
// returns one error per sink not delivered, in the order the sinks first
// appear, as "<label>: <reason>"; the reason never holds the sink's URL, its
// command line, the payload or a response. It returns nil when every sink was
// delivered or none fired.
func Fire(ctx context.Context, hs []Hook, ev Event) []error {
	var sinks []Sink
	seen := map[string]bool{}
	for _, h := range hs {
		if !h.Fires(ev.Outcome) {
			continue
		}
		for _, s := range h.Sinks {
			key, _ := json.Marshal(s)
			if seen[string(key)] {
				continue
			}
			seen[string(key)] = true
			sinks = append(sinks, s)
		}
	}
	if len(sinks) == 0 {
		return nil
	}

	results := make([]error, len(sinks))
	var wg sync.WaitGroup
	for i, s := range sinks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := deliver(ctx, s, ev); err != nil {
				results[i] = fmt.Errorf("%s: %w", s.Label(), err)
			}
		}()
	}
	wg.Wait()

	var errs []error
	for _, err := range results {
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// deliver sends ev to s with the bounded retries.
func deliver(ctx context.Context, s Sink, ev Event) error {
	var err error
	wait := backoff
	for try := 1; try <= attempts; try++ {
		actx, cancel := context.WithTimeout(ctx, timeout)
		err = send(actx, s, ev)
		cancel()
		if err == nil || ctx.Err() != nil || try == attempts {
			return err
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return err
		case <-t.C:
		}
		wait *= 2
	}
	return err
}

// send makes one attempt to deliver ev to s.
func send(ctx context.Context, s Sink, ev Event) error {
	switch s.Kind() {
	case "webhook":
		body, err := json.Marshal(ev)
		if err != nil {
			return errors.New("cannot encode the event")
		}
		return post(ctx, s.Webhook, body, map[string]string{"Content-Type": "application/json"})
	case "slack":
		body, err := json.Marshal(map[string]string{"text": Message(ev)})
		if err != nil {
			return errors.New("cannot encode the message")
		}
		return post(ctx, s.Slack, body, map[string]string{"Content-Type": "application/json"})
	case "ntfy":
		priority, tags := "default", "white_check_mark"
		if ev.Outcome == OnFailure {
			priority, tags = "high", "warning"
		}
		return post(ctx, s.Ntfy, []byte(Message(ev)), map[string]string{
			"Content-Type": "text/plain; charset=utf-8",
			"Title":        "nxgans " + ev.Host + " " + ev.State,
			"Priority":     priority,
			"Tags":         tags,
		})
	case "command":
		return run(ctx, s.Command, ev)
	}
	return errors.New("no sink")
}

// post sends body to rawURL. Its errors never hold the URL or the response.
func post(ctx context.Context, rawURL string, body []byte, header map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid URL")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return httpReason(ctx, err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// httpReason says why a request failed without the URL, the host or the
// address: a *url.Error and most network errors print them.
func httpReason(ctx context.Context, err error) error {
	var (
		dnsErr  *net.DNSError
		sysErr  *os.SyscallError
		certErr *tls.CertificateVerificationError
		recErr  tls.RecordHeaderError
	)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("timed out after %s", timeout)
	case errors.Is(err, context.Canceled):
		return errors.New("cancelled")
	case errors.As(err, &dnsErr):
		return errors.New("cannot resolve the host")
	case errors.As(err, &certErr):
		return errors.New("TLS certificate not trusted")
	case errors.As(err, &recErr):
		return errors.New("TLS handshake failed")
	case errors.As(err, &sysErr):
		// The system error alone, like "connection refused", has no address.
		return fmt.Errorf("cannot connect: %s", sysErr.Err)
	}
	return errors.New("request failed")
}

// run runs argv with the Event on stdin. Its errors never hold argv or what
// the command printed, which is discarded.
func run(ctx context.Context, argv []string, ev Event) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return errors.New("cannot encode the event")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Env = append(os.Environ(),
		"NXGANS_HOOK_EVENT="+ev.Outcome,
		"NXGANS_HOST="+ev.Host,
		"NXGANS_JOB_ID="+ev.JobID,
		"NXGANS_JOB_STATE="+ev.State,
	)
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	switch {
	// A command that cannot start never ran, so the deadline did not stop it.
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return errors.New("command not found")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("timed out after %s", timeout)
	case errors.Is(ctx.Err(), context.Canceled):
		return errors.New("cancelled")
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		return fmt.Errorf("exited %d", exitErr.ExitCode())
	case errors.As(err, &exitErr):
		return errors.New("killed by a signal")
	}
	return errors.New("cannot start")
}

// Message is the text a hook sends to a person: what ended and how, the
// counts, and at most ten failed resources with their error lines.
func Message(ev Event) string {
	var head string
	if ev.JobID == "" {
		head = fmt.Sprintf("nxgans: %s apply %s", ev.Host, ev.State)
	} else {
		head = fmt.Sprintf("nxgans: %s job %s %s", ev.Host, ev.JobID, ev.State)
	}
	if ev.Reason != "" {
		head += " (" + ev.Reason + ")"
	}
	lines := []string{head, fmt.Sprintf("%d changed, %d unchanged, %d failed", ev.Changed, ev.Unchanged, ev.Failed)}
	for i, f := range ev.Failures {
		if i == maxMessageFailures {
			lines = append(lines, fmt.Sprintf("... and %d more", len(ev.Failures)-maxMessageFailures))
			break
		}
		lines = append(lines, f.Resource+": "+f.Error)
	}
	return strings.Join(lines, "\n")
}
