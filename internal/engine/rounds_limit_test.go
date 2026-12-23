package engine_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/engine"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Linux refuses an argument over 128 KiB. sudo quotes the command again, which
// makes every quote four bytes, and ssh sends it as base64.
func TestPlanInRoundsStaysUnderTheArgumentLimitWithSudo(t *testing.T) {
	for _, path := range []string{"/srv/app/config", strings.Repeat("/a'", 12), strings.Repeat("/''''", 12)} {
		host := newShHost(t)
		host.fail = func(string) error { return errors.New("only the size matters") }
		var res []ports.Resource
		for i := range 400 {
			quoted := "'" + strings.ReplaceAll(fmt.Sprint(path, i), "'", `'\''`) + "'"
			res = append(res, reader{id: fmt.Sprint(i), cmds: []string{"stat -- " + quoted}, together: true})
		}
		engine.Plan(context.Background(), "web1", become.Sudo{Inner: host, Password: "x"}, res)
		for _, cmd := range host.ran {
			if n := base64.StdEncoding.EncodedLen(len(cmd)); n > 127<<10 {
				t.Errorf("%s: an argument has %d bytes", path, n)
			}
		}
	}
}
