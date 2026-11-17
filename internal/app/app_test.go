package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/app"
	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	statEnv     = "stat -c '%f:%U:%G:%a' -- '/var/www/app/.env'"
	statParents = "stat -c '%U:%G:%a:%n' -- '/' '/var' '/var/www' '/var/www/app'"
	safeParents = "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n"
)

func files(t *testing.T, state string) app.Options {
	t.Helper()
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	st := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("groups:\n  web: {}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n    groups: [web]\n  - name: db1\n    address: 10.0.0.6\n"), 0o600)
	os.WriteFile(st, []byte(state), 0o600)
	return app.Options{Inventory: inv, State: st}
}

const envState = "files:\n  - path: /var/www/app/.env\n    owner: root\n    mode: \"0640\"\n"

func envFake() *porttest.FakeTransport {
	return porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents}).
		On("chown -h 'root' -- '/var/www/app/.env'", ports.Output{}).
		On("chmod 0640 -- '/var/www/app/.env'", ports.Output{})
}

func TestOpenLoadsEveryInventoryHost(t *testing.T) {
	s, err := app.Open(files(t, envState))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Hosts) != 2 || s.Hosts[0].Name != "web1" || s.Hosts[1].Name != "db1" {
		t.Fatalf("hosts = %+v", s.Hosts)
	}
}

func TestOpenReportsInvalidFiles(t *testing.T) {
	tests := []struct {
		name string
		edit func(o *app.Options)
	}{
		{"missing inventory", func(o *app.Options) { o.Inventory = filepath.Join(t.TempDir(), "nope.yaml") }},
		{"missing state", func(o *app.Options) { o.State = filepath.Join(t.TempDir(), "nope.yaml") }},
		{"missing secrets file", func(o *app.Options) { o.SecretFiles = []string{filepath.Join(t.TempDir(), "nope.yaml")} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := files(t, envState)
			tt.edit(&o)
			if _, err := app.Open(o); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestSelectHosts(t *testing.T) {
	s, err := app.Open(files(t, envState))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, host, group string
		want              string
		wantErr           string
	}{
		{name: "all", want: "web1,db1"},
		{name: "one host", host: "db1", want: "db1"},
		{name: "group", group: "web", want: "web1"},
		{name: "unknown host", host: "x", wantErr: `host "x" not found in inventory`},
		{name: "empty group", group: "db", wantErr: `no host in group "db"`},
		{name: "both", host: "db1", group: "web", wantErr: "--host and --group cannot be combined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := app.SelectHosts(s.Hosts, tt.host, tt.group)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			var names []string
			for _, h := range got {
				names = append(names, h.Name)
			}
			if err != nil || strings.Join(names, ",") != tt.want {
				t.Fatalf("got %v err %v, want %s", names, err, tt.want)
			}
		})
	}
}

func TestRenderNamesTheFailingHost(t *testing.T) {
	o := files(t, "templates:\n  - path: /etc/x\n    src: t.tmpl\n")
	os.WriteFile(filepath.Join(filepath.Dir(o.State), "t.tmpl"), []byte(`{{ secret "db.password" }}`), 0o600)
	s, err := app.Open(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Render(s.Hosts); err == nil || !strings.HasPrefix(err.Error(), "host web1: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestExecuteRunsEveryHostAndReportsEvents(t *testing.T) {
	s, err := app.Open(files(t, envState))
	if err != nil {
		t.Fatal(err)
	}
	states, err := s.Render(s.Hosts)
	if err != nil {
		t.Fatal(err)
	}
	fake := envFake()
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if h.Name == "db1" {
			return nil, errors.New("refused")
		}
		return fake, nil
	}
	var events []string
	ev := app.Events{
		HostStart: func(h nxyaml.Host) { events = append(events, "start "+h.Name) },
		Resource:  func(h nxyaml.Host, rr domain.ResourceReport) { events = append(events, h.Name+" "+rr.Resource) },
		HostDone:  func(r app.HostResult) { events = append(events, "done "+r.Host.Name) },
	}

	results := app.Execute(context.Background(), app.Apply, s.Hosts, states, dial, ev)

	if got := strings.Join(events, ","); got != "start web1,web1 file[/var/www/app/.env],done web1,start db1,done db1" {
		t.Fatalf("events = %s", got)
	}
	if len(results) != 2 || results[0].Failed() || !results[0].Report.Resources[0].Applied {
		t.Fatalf("web1 = %+v", results[0])
	}
	if !results[1].Failed() || results[1].DialErr == nil || results[1].DialErr.Error() != "refused" {
		t.Fatalf("db1 = %+v", results[1])
	}
}

func TestExecutePlanDoesNotApply(t *testing.T) {
	s, err := app.Open(files(t, envState))
	if err != nil {
		t.Fatal(err)
	}
	hosts := s.Hosts[:1]
	states, err := s.Render(hosts)
	if err != nil {
		t.Fatal(err)
	}
	fake := envFake()
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return fake, nil }

	results := app.Execute(context.Background(), app.Plan, hosts, states, dial, app.Events{})

	if len(fake.Ran) != 2 || results[0].Report.Resources[0].Applied || len(results[0].Report.Resources[0].Changes) != 2 {
		t.Fatalf("ran %v, result %+v", fake.Ran, results[0])
	}
}
