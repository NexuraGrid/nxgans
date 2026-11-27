package hooks_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
)

func failedEvent() hooks.Event {
	return hooks.Event{
		Outcome:   hooks.OnFailure,
		JobID:     "20261127-120000-ab12",
		Host:      "web1",
		State:     "failed",
		Started:   time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC),
		Finished:  time.Date(2026, 11, 27, 12, 1, 30, 0, time.UTC),
		Changed:   2,
		Unchanged: 5,
		Failed:    1,
		Failures:  []hooks.Failure{{Resource: "package[nginx]", Error: "apt-get exited 100"}},
	}
}

func onAll(s hooks.Sink) []hooks.Hook {
	return []hooks.Hook{{On: []string{hooks.OnSuccess, hooks.OnFailure}, Sinks: []hooks.Sink{s}}}
}

type request struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// recorder is an httptest server that records each request and answers with
// the status codes in codes, the last one repeating.
type recorder struct {
	srv   *httptest.Server
	mu    sync.Mutex
	reqs  []request
	codes []int
}

func newRecorder(t *testing.T, codes ...int) *recorder {
	t.Helper()
	if len(codes) == 0 {
		codes = []int{http.StatusOK}
	}
	r := &recorder{codes: codes}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, request{req.Method, req.URL.RequestURI(), req.Header.Clone(), body})
		code := r.codes[min(len(r.reqs), len(r.codes))-1]
		r.mu.Unlock()
		w.WriteHeader(code)
		fmt.Fprint(w, "response body S3CRET-BODY")
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) requests() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]request(nil), r.reqs...)
}

func fast(t *testing.T) {
	t.Helper()
	t.Cleanup(hooks.SetTiming(3, 2*time.Second, time.Millisecond))
}

func TestWebhookPostsTheEventAsJSON(t *testing.T) {
	fast(t)
	r := newRecorder(t)
	ev := failedEvent()

	if errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Webhook: r.srv.URL + "/hook"}), ev); errs != nil {
		t.Fatalf("Fire = %v, want nil", errs)
	}
	reqs := r.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	got := reqs[0]
	if got.Method != http.MethodPost || got.Path != "/hook" {
		t.Errorf("request = %s %s, want POST /hook", got.Method, got.Path)
	}
	if ct := got.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	var decoded hooks.Event
	if err := json.Unmarshal(got.Body, &decoded); err != nil {
		t.Fatalf("body is not an Event: %v", err)
	}
	want, _ := json.Marshal(ev)
	again, _ := json.Marshal(decoded)
	if string(want) != string(again) {
		t.Errorf("body = %s, want %s", again, want)
	}
}

func TestSlackPostsTheMessageAsText(t *testing.T) {
	fast(t)
	r := newRecorder(t)
	ev := failedEvent()

	if errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Slack: r.srv.URL}), ev); errs != nil {
		t.Fatalf("Fire = %v, want nil", errs)
	}
	reqs := r.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	if reqs[0].Method != http.MethodPost || reqs[0].Header.Get("Content-Type") != "application/json" {
		t.Errorf("request = %s %q", reqs[0].Method, reqs[0].Header.Get("Content-Type"))
	}
	var body map[string]string
	if err := json.Unmarshal(reqs[0].Body, &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if len(body) != 1 || body["text"] != hooks.Message(ev) {
		t.Errorf("body = %q, want {text: %q}", body, hooks.Message(ev))
	}
}

func TestNtfyPostsTheMessageWithHeaders(t *testing.T) {
	cases := []struct {
		name                  string
		ev                    hooks.Event
		title, priority, tags string
	}{
		{"failure", failedEvent(), "nxgans web1 failed", "high", "warning"},
		{"success", hooks.Event{Outcome: hooks.OnSuccess, Host: "db1", State: "succeeded", Changed: 1},
			"nxgans db1 succeeded", "default", "white_check_mark"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fast(t)
			r := newRecorder(t)
			if errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Ntfy: r.srv.URL + "/my-topic"}), c.ev); errs != nil {
				t.Fatalf("Fire = %v, want nil", errs)
			}
			reqs := r.requests()
			if len(reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(reqs))
			}
			got := reqs[0]
			if got.Method != http.MethodPost || got.Path != "/my-topic" {
				t.Errorf("request = %s %s", got.Method, got.Path)
			}
			if string(got.Body) != hooks.Message(c.ev) {
				t.Errorf("body = %q, want %q", got.Body, hooks.Message(c.ev))
			}
			for h, want := range map[string]string{
				"Content-Type": "text/plain; charset=utf-8",
				"Title":        c.title,
				"Priority":     c.priority,
				"Tags":         c.tags,
			} {
				if v := got.Header.Get(h); v != want {
					t.Errorf("%s = %q, want %q", h, v, want)
				}
			}
		})
	}
}

func TestOnlyHooksFiringOnTheOutcomeSendAndASharedSinkSendsOnce(t *testing.T) {
	fast(t)
	a, b := newRecorder(t), newRecorder(t)
	sa := hooks.Sink{Name: "a", Webhook: a.srv.URL}
	sb := hooks.Sink{Name: "b", Webhook: b.srv.URL}
	hs := []hooks.Hook{
		{On: []string{hooks.OnSuccess}, Sinks: []hooks.Sink{sa}},
		{On: []string{hooks.OnFailure}, Sinks: []hooks.Sink{sb}},
		{On: []string{hooks.OnFailure, hooks.OnSuccess}, Sinks: []hooks.Sink{sa}},
	}
	ev := hooks.Event{Outcome: hooks.OnSuccess, Host: "web1", State: "succeeded"}

	if errs := hooks.Fire(context.Background(), hs, ev); errs != nil {
		t.Fatalf("Fire = %v, want nil", errs)
	}
	if n := len(a.requests()); n != 1 {
		t.Errorf("sink a requests = %d, want 1", n)
	}
	if n := len(b.requests()); n != 0 {
		t.Errorf("sink b requests = %d, want 0", n)
	}
}

func TestNothingFiresReturnsNil(t *testing.T) {
	fast(t)
	r := newRecorder(t)
	hs := []hooks.Hook{{On: []string{hooks.OnFailure}, Sinks: []hooks.Sink{{Webhook: r.srv.URL}}}}
	ev := hooks.Event{Outcome: hooks.OnSuccess, Host: "web1", State: "succeeded"}
	if errs := hooks.Fire(context.Background(), hs, ev); errs != nil {
		t.Errorf("Fire = %v, want nil", errs)
	}
	if errs := hooks.Fire(context.Background(), nil, ev); errs != nil {
		t.Errorf("Fire(nil) = %v, want nil", errs)
	}
	if n := len(r.requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

func TestRetriesUntilDelivered(t *testing.T) {
	fast(t)
	r := newRecorder(t, 500, 500, 200)
	if errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Webhook: r.srv.URL}), failedEvent()); errs != nil {
		t.Fatalf("Fire = %v, want nil", errs)
	}
	if n := len(r.requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestGivesUpAfterThreeAttempts(t *testing.T) {
	fast(t)
	r := newRecorder(t, 500)
	errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Name: "ops", Webhook: r.srv.URL}), failedEvent())
	if len(errs) != 1 || errs[0].Error() != "ops (webhook): HTTP 500" {
		t.Fatalf("Fire = %v, want [ops (webhook): HTTP 500]", errs)
	}
	if n := len(r.requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestErrorsFollowTheOrderSinksFirstAppear(t *testing.T) {
	fast(t)
	bad, good := newRecorder(t, 500), newRecorder(t)
	hs := []hooks.Hook{
		{On: []string{hooks.OnFailure}, Sinks: []hooks.Sink{{Name: "z", Slack: bad.srv.URL}, {Name: "ok", Webhook: good.srv.URL}}},
		{On: []string{hooks.OnFailure}, Sinks: []hooks.Sink{{Name: "a", Ntfy: bad.srv.URL}, {Name: "z", Slack: bad.srv.URL}}},
	}
	errs := hooks.Fire(context.Background(), hs, failedEvent())
	var got []string
	for _, e := range errs {
		got = append(got, e.Error())
	}
	want := []string{"z (slack): HTTP 500", "a (ntfy): HTTP 500"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Fire = %q, want %q", got, want)
	}
}

func TestStopsRetryingWhenTheContextIsDone(t *testing.T) {
	t.Cleanup(hooks.SetTiming(3, 2*time.Second, 5*time.Second))
	r := newRecorder(t, 500)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for len(r.requests()) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	errs := hooks.Fire(ctx, onAll(hooks.Sink{Webhook: r.srv.URL}), failedEvent())
	if time.Since(start) > 2*time.Second {
		t.Errorf("Fire took %s, want it to stop when ctx is done", time.Since(start))
	}
	if len(errs) != 1 {
		t.Fatalf("Fire = %v, want one error", errs)
	}
	if n := len(r.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestATimeoutSaysSoWithoutTheURL(t *testing.T) {
	t.Cleanup(hooks.SetTiming(1, 30*time.Millisecond, time.Millisecond))
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs first: lets the handler end
	errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Name: "slow", Webhook: srv.URL + "/hook/T0KEN-123?k=S3CRET"}), failedEvent())
	if len(errs) != 1 || errs[0].Error() != "slow (webhook): timed out after 30ms" {
		t.Fatalf("Fire = %v, want [slow (webhook): timed out after 30ms]", errs)
	}
}

func assertMasked(t *testing.T, errs []error, secrets ...string) {
	t.Helper()
	for _, e := range errs {
		for _, s := range secrets {
			if strings.Contains(e.Error(), s) {
				t.Errorf("error %q holds %q", e, s)
			}
		}
	}
}

func TestARedirectIsAFailureAndErrorsHoldNoURLPartsOrBodies(t *testing.T) {
	fast(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere?k=S3CRET", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	url := srv.URL + "/hook/T0KEN-123?k=S3CRET"
	hs := []hooks.Hook{{On: []string{hooks.OnFailure}, Sinks: []hooks.Sink{{Webhook: url}, {Ntfy: url}, {Slack: url}}}}

	errs := hooks.Fire(context.Background(), hs, failedEvent())
	want := []string{"webhook: HTTP 302", "ntfy: HTTP 302", "slack: HTTP 302"}
	if len(errs) != len(want) {
		t.Fatalf("Fire = %v, want %q", errs, want)
	}
	for i, e := range errs {
		if e.Error() != want[i] {
			t.Errorf("error %d = %q, want %q", i, e, want[i])
		}
	}
	assertMasked(t, errs, "T0KEN-123", "S3CRET", srv.URL, "apt-get")
}

func TestARefusedConnectionHoldsNoURL(t *testing.T) {
	fast(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL + "/hook/T0KEN-123?k=S3CRET"
	srv.Close()

	errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Name: "w", Webhook: url}), failedEvent())
	if len(errs) != 1 || !strings.HasPrefix(errs[0].Error(), "w (webhook): ") {
		t.Fatalf("Fire = %v, want one w (webhook) error", errs)
	}
	assertMasked(t, errs, "T0KEN-123", "S3CRET", strings.TrimPrefix(srv.URL, "http://"), "127.0.0.1")
}

func TestAnInvalidURLHoldsNoURL(t *testing.T) {
	fast(t)
	errs := hooks.Fire(context.Background(), onAll(hooks.Sink{Webhook: "ht!tp://bad host/T0KEN-123?k=S3CRET"}), failedEvent())
	if len(errs) != 1 || errs[0].Error() != "webhook: invalid URL" {
		t.Fatalf("Fire = %v, want [webhook: invalid URL]", errs)
	}
}

func TestMessage(t *testing.T) {
	ev := failedEvent()
	ev.Reason = "the time limit of 30m was reached"
	ev.State = "timeout"
	ev.Failures = nil
	for i := 1; i <= 12; i++ {
		ev.Failures = append(ev.Failures, hooks.Failure{Resource: fmt.Sprintf("file[/etc/f%d]", i), Error: "denied"})
	}
	ev.Failed = 12
	var want strings.Builder
	want.WriteString("nxgans: web1 job 20261127-120000-ab12 timeout (the time limit of 30m was reached)\n")
	want.WriteString("2 changed, 5 unchanged, 12 failed")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&want, "\nfile[/etc/f%d]: denied", i)
	}
	want.WriteString("\n... and 2 more")
	if got := hooks.Message(ev); got != want.String() {
		t.Errorf("Message =\n%s\nwant\n%s", got, want.String())
	}

	plain := hooks.Event{Outcome: hooks.OnSuccess, Host: "db1", State: "succeeded", Changed: 3, Unchanged: 1}
	if got, want := hooks.Message(plain), "nxgans: db1 apply succeeded\n3 changed, 1 unchanged, 0 failed"; got != want {
		t.Errorf("Message = %q, want %q", got, want)
	}

	ten := failedEvent()
	ten.Failures = ten.Failures[:0]
	for i := 0; i < 10; i++ {
		ten.Failures = append(ten.Failures, hooks.Failure{Resource: "r", Error: "e"})
	}
	if got := hooks.Message(ten); strings.Contains(got, "more") || strings.Count(got, "\nr: e") != 10 {
		t.Errorf("Message with 10 failures = %q", got)
	}
}
