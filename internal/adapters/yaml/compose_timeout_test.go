package yaml_test

import (
	"strings"
	"testing"
	"time"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func TestLoadStateComposeTimeout(t *testing.T) {
	for body, want := range map[string]time.Duration{
		repoStackState:                          0, // default, applied by the module
		repoStackState + "    timeout: 45m\n":   45 * time.Minute,
		repoStackState + "    timeout: 1h30m\n": 90 * time.Minute,
	} {
		res, err := nxyaml.LoadState(write(t, body), nil, templating.Host{})
		if err != nil {
			t.Fatal(err)
		}
		if s := res[len(res)-1].(modules.ComposeStack); s.Timeout != want {
			t.Fatalf("timeout = %v, want %v", s.Timeout, want)
		}
	}
}

func TestLoadStateComposeTimeoutErrors(t *testing.T) {
	for value, want := range map[string]string{
		"45":   `compose stack "notes": timeout "45" is not a duration (like 45m or 1h)`,
		"soon": `compose stack "notes": timeout "soon" is not a duration (like 45m or 1h)`,
		"0s":   `compose stack "notes": timeout must be more than 0`,
		"-5m":  `compose stack "notes": timeout must be more than 0`,
	} {
		_, err := nxyaml.LoadState(write(t, repoStackState+"    timeout: "+value+"\n"), nil, templating.Host{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("timeout %s: err = %v, want %q", value, err, want)
		}
	}
}
