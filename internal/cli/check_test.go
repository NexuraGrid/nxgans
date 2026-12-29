package cli_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func TestValidateChecksFilesWithoutConnecting(t *testing.T) {
	inv, state := files(t)

	code, out, dialed := run(t, porttest.NewFake(), "validate", "-i", inv, "-s", state)

	if code != 0 || !strings.Contains(out, "ok: 2 host(s)") || len(dialed) != 0 {
		t.Fatalf("code=%d dialed=%v out=%s", code, dialed, out)
	}
}

func TestValidateReportsAnInvalidState(t *testing.T) {
	inv, state := files(t)
	os.WriteFile(state, []byte("fiels: []\n"), 0o600)

	code, out, dialed := run(t, porttest.NewFake(), "validate", "-i", inv, "-s", state)

	if code != 1 || !strings.Contains(out, "fiels") || len(dialed) != 0 {
		t.Fatalf("code=%d dialed=%v out=%s", code, dialed, out)
	}
}

func TestDoctorReportsEveryHostWithAHint(t *testing.T) {
	inv, _ := files(t)
	fake := porttest.NewFake().On("true", ports.Output{})
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		switch h.Name {
		case "web1":
			return nil, errors.New("ssh handshake 10.0.0.5:22: ssh: handshake failed: knownhosts: key is unknown")
		default:
			return fake, nil
		}
	}
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"doctor", "-i", inv}, &out, &errOut, dial)

	got := out.String()
	if code != 1 || !strings.Contains(got, "ssh-keyscan") || !strings.Contains(got, "== web2 (10.0.0.6)\n  ok:") {
		t.Fatalf("code=%d out=%s%s", code, got, errOut.String())
	}
}

func TestDoctorHintsAtTheSudoPassword(t *testing.T) {
	inv, _ := files(t)
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return nil, become.ErrAuth }
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"doctor", "-i", inv, "--host", "web1"}, &out, &errOut, dial)

	if code != 1 || !strings.Contains(out.String(), "--ask-become-pass") {
		t.Fatalf("code=%d out=%s%s", code, out.String(), errOut.String())
	}
}

func TestValidateChecksEveryEntry(t *testing.T) {
	for name, yaml := range map[string]string{
		"package name":  "packages:\n  - name: \"bad name;x\"\n",
		"state value":   "packages:\n  - name: curl\n    state: nope\n",
		"relative path": "files:\n  - path: srv/app\n    owner: root\n",
	} {
		inv, state := files(t)
		os.WriteFile(state, []byte(yaml), 0o600)

		code, out, dialed := run(t, porttest.NewFake(), "validate", "-i", inv, "-s", state)

		if code != 1 || len(dialed) != 0 {
			t.Errorf("%s: code=%d out=%s", name, code, out)
		}
	}
}

func TestDoctorNamesThePortWhenTheHostKeyChanged(t *testing.T) {
	inv, _ := files(t)
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n    port: 2222\n"), 0o600)
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) {
		return nil, errors.New("knownhosts: key mismatch")
	}
	var out, errOut bytes.Buffer

	cli.Run(context.Background(), []string{"doctor", "-i", inv}, &out, &errOut, dial)

	if !strings.Contains(out.String(), "-R '[10.0.0.5]:2222'") {
		t.Fatal(out.String())
	}
}

// A stray argument would silently drop it and every flag after it.
func TestValidateAndDoctorRefuseArguments(t *testing.T) {
	inv, state := files(t)
	for _, args := range [][]string{{"doctor", "-i", inv, "web1"}, {"validate", "-i", inv, "-s", state, "extra", "--host", "web2"}} {
		code, out, dialed := run(t, porttest.NewFake(), args...)

		if code != 2 || len(dialed) != 0 || !strings.Contains(out, "unexpected argument") {
			t.Errorf("%v: code=%d dialed=%v out=%s", args, code, dialed, out)
		}
	}
}

// The fingerprint is seen before the key is trusted, and another port is used
// by the commands the hints give.
func TestDoctorHintsAreSafeToCopy(t *testing.T) {
	inv, _ := files(t)
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n    port: 2222\n"), 0o600)
	for cause, want := range map[string][]string{
		"knownhosts: key is unknown":  {"ssh-keyscan -p 2222 10.0.0.5 > nxgans.hostkey && ssh-keygen -lf nxgans.hostkey", "then: cat nxgans.hostkey >> "},
		"ssh: unable to authenticate": {"ssh-copy-id -p 2222 -i "},
	} {
		dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return nil, errors.New(cause) }
		var out, errOut bytes.Buffer

		cli.Run(context.Background(), []string{"doctor", "-i", inv}, &out, &errOut, dial)

		for _, w := range want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("%s: missing %q in %s", cause, w, out.String())
			}
		}
	}
}
