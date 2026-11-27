package app

import (
	"context"
	"fmt"

	"github.com/NexuraGrid/nxgans/internal/adapters/hooks"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// Hooks renders the hooks of each host: their URLs and command arguments may
// use the templates of the state ({{ secret "a.b" }}, host variables), so
// tokens can come from the secrets files. Like Render, it runs before any
// connection, so a hook that cannot be rendered leaves every host untouched.
// Its errors name the host, the hook and the sink kind, never a value.
func (s *Session) Hooks(hosts []nxyaml.Host) ([][]hooks.Hook, error) {
	out := make([][]hooks.Hook, len(hosts))
	for i, h := range hosts {
		for j, hook := range h.Hooks {
			r := hooks.Hook{On: hook.On}
			for _, sink := range hook.Sinks {
				rendered, err := s.renderSink(h, sink)
				if err != nil {
					return nil, fmt.Errorf("host %s: hook #%d %s: %w", h.Name, j+1, sink.Kind(), err)
				}
				if err := nxyaml.CheckSink(rendered); err != nil {
					return nil, fmt.Errorf("host %s: hook #%d: %w", h.Name, j+1, err)
				}
				r.Sinks = append(r.Sinks, rendered)
			}
			out[i] = append(out[i], r)
		}
	}
	return out, nil
}

func (s *Session) renderSink(h nxyaml.Host, sink hooks.Sink) (hooks.Sink, error) {
	render := func(v string) (string, error) {
		if v == "" {
			return "", nil
		}
		b, err := renderString(h, "hook", v, s)
		return string(b), err
	}
	var err error
	out := hooks.Sink{Name: sink.Name}
	if out.Webhook, err = render(sink.Webhook); err != nil {
		return out, err
	}
	if out.Ntfy, err = render(sink.Ntfy); err != nil {
		return out, err
	}
	if out.Slack, err = render(sink.Slack); err != nil {
		return out, err
	}
	for _, a := range sink.Command {
		r, err := render(a)
		if err != nil {
			return out, err
		}
		out.Command = append(out.Command, r)
	}
	return out, nil
}

// renderString renders v as a template of the state for h.
func renderString(h nxyaml.Host, name, v string, s *Session) ([]byte, error) {
	return templating.Render(context.Background(), name, []byte(v), nil, TemplateHost(h), s.secrets)
}
