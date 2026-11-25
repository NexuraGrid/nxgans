package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/agecrypt"
	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	statEnv     = "stat -c '%f:%U:%G:%a' -- '/var/www/app/.env'"
	statParents = "stat -c '%U:%G:%a:%n' -- '/' '/var' '/var/www' '/var/www/app'"
	safeParents = "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\nroot:root:755:/var/www/app\n"
)

func files(t *testing.T) (inv, state string) {
	dir := t.TempDir()
	inv = filepath.Join(dir, "inventory.yaml")
	state = filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n  - name: web2\n    address: 10.0.0.6\n"), 0o600)
	os.WriteFile(state, []byte("files:\n  - path: /var/www/app/.env\n    owner: root\n    mode: \"0640\"\n"), 0o600)
	return inv, state
}

func run(t *testing.T, fake *porttest.FakeTransport, args ...string) (int, string, []string) {
	var out, errOut bytes.Buffer
	var dialed []string
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		dialed = append(dialed, h.Name)
		return fake, nil
	}
	code := cli.Run(context.Background(), args, &out, &errOut, dial)
	return code, out.String() + errOut.String(), dialed
}

func TestPlanShowsChangesWithoutApplying(t *testing.T) {
	inv, state := files(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents})

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--host", "web1")

	if code != 0 || !strings.Contains(out, "~ file[/var/www/app/.env]: owner juan -> root") || !strings.Contains(out, "2 change(s) pending") {
		t.Fatalf("code=%d out=%s", code, out)
	}
	if len(fake.Ran) != 2 {
		t.Fatalf("plan must only inspect, ran %v", fake.Ran)
	}
}

func TestApplyRunsChangesAndReportsThem(t *testing.T) {
	inv, state := files(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:juan:juan:664\n"}).On(statParents, ports.Output{Stdout: safeParents}).
		On("chown -h 'root' -- '/var/www/app/.env'", ports.Output{}).
		On("chmod 0640 -- '/var/www/app/.env'", ports.Output{})

	code, out, _ := run(t, fake, "apply", "-i", inv, "-s", state, "--host", "web1")

	if code != 0 || !strings.Contains(out, "2 change(s) applied") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestHostFlagSelectsHostAndDefaultIsAll(t *testing.T) {
	inv, state := files(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "81a4:root:juan:640\n"}).On(statParents, ports.Output{Stdout: safeParents})

	_, out1, one := run(t, fake, "plan", "-i", inv, "-s", state, "--host", "web2")
	_, _, all := run(t, fake, "plan", "-i", inv, "-s", state)

	if len(one) != 1 || one[0] != "web2" || len(all) != 2 || !strings.Contains(out1, "no changes") {
		t.Fatalf("one=%v all=%v out=%s", one, all, out1)
	}
}

func TestFailuresExitNonZero(t *testing.T) {
	inv, state := files(t)
	fake := porttest.NewFake() // stat is unexpected -> error

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--host", "web1")

	if code != 1 || !strings.Contains(out, "! file[/var/www/app/.env]") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	inv, state := files(t)
	for _, args := range [][]string{{}, {"destroy"}, {"plan"}, {"plan", "-i", inv, "-s", state, "--host", "nope"}} {
		if code, _, _ := run(t, porttest.NewFake(), args...); code != 2 {
			t.Fatalf("args %v: want exit 2, got %d", args, code)
		}
	}
}

func TestFailureMessageDoesNotRepeatResourceName(t *testing.T) {
	inv, state := files(t)
	fake := porttest.NewFake().On(statEnv, ports.Output{Stdout: "a1ff:root:root:777\n"})

	_, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--host", "web1")

	if strings.Count(out, "file[/var/www/app/.env]") != 1 {
		t.Fatalf("resource name repeated: %s", out)
	}
}

func TestVerbosePrintsUploadsWithoutContent(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
	os.WriteFile(state, []byte("containers:\n  - name: web\n    image: nginx:1.27\n    env: {DB_PASSWORD: s3cret}\n"), 0o600)
	fake := porttest.NewFake().On("docker container ls -a --filter 'name=^/web$' --format '{{.Label \"nxgans.spec\"}}|{{.State}}'", ports.Output{})

	_, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "-v")

	if !strings.Contains(out, "upload /etc/nxgans/containers/web.env (19 bytes, mode 0600)") || strings.Contains(out, "s3cret") {
		t.Fatalf("out=%s", out)
	}
}

func TestSecretsFlagFeedsTemplatesAndCanRepeat(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte(`{{ secret "a" }}-{{ secret "b" }}`), 0o600)
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)
	base := filepath.Join(dir, "base.secrets.yaml")
	prod := filepath.Join(dir, "prod.secrets.yaml")
	os.WriteFile(base, []byte("a: 1\nb: base\n"), 0o600)
	os.WriteFile(prod, []byte("b: prod\n"), 0o600)
	fake := porttest.NewFake().
		On("stat -c '%U:%G:%a:%n' -- '/' '/etc'", ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\n"}).
		On("if [ -e '/etc/x' ]; then stat -c '%f' -- '/etc/x' && sha256sum < '/etc/x'; else exit 3; fi", ports.Output{ExitCode: 3})

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--secrets", base, "--secrets", prod, "-v")

	if code != 0 || !strings.Contains(out, "upload /etc/x (6 bytes, mode 0600)") {
		t.Fatalf("code=%d out=%s", code, out) // "1-prod" is 6 bytes
	}
}

func TestTemplateSecretWithoutSecretsFlagIsUsageError(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte(`{{ secret "a" }}`), 0o600)
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)

	code, out, _ := run(t, porttest.NewFake(), "plan", "-i", inv, "-s", state)

	if code != 2 || !strings.Contains(out, "--secrets") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func hostVarsFiles(t *testing.T, web2Vars string) (inv, state string) {
	dir := t.TempDir()
	inv = filepath.Join(dir, "inventory.yaml")
	state = filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n    vars: {server_name: a}\n  - name: web2\n    address: 10.0.0.6\n"+web2Vars), 0o600)
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte("{{ .Host.Vars.server_name }}"), 0o600)
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)
	return inv, state
}

func TestTemplatesAreRenderedPerHost(t *testing.T) {
	inv, state := hostVarsFiles(t, "    vars: {server_name: bbbb}\n")
	fake := porttest.NewFake().
		On("stat -c '%U:%G:%a:%n' -- '/' '/etc'", ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\n"}).
		On("if [ -e '/etc/x' ]; then stat -c '%f' -- '/etc/x' && sha256sum < '/etc/x'; else exit 3; fi", ports.Output{ExitCode: 3})

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "-v")

	if code != 0 || !strings.Contains(out, "upload /etc/x (1 bytes") || !strings.Contains(out, "upload /etc/x (4 bytes") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestMissingHostVarFailsBeforeConnectingToAnyHost(t *testing.T) {
	inv, state := hostVarsFiles(t, "")

	code, out, dialed := run(t, porttest.NewFake(), "plan", "-i", inv, "-s", state)

	if code != 2 || len(dialed) != 0 || !strings.Contains(out, "web2") || !strings.Contains(out, "server_name") {
		t.Fatalf("code=%d dialed=%v out=%s", code, dialed, out)
	}
}

// encryptedSecretsSetup writes inventory, a template using secret "a", an
// encrypted secrets file and returns the key path.
func encryptedSecretsSetup(t *testing.T, keyPath string) (inv, state, enc string, fake *porttest.FakeTransport) {
	dir := t.TempDir()
	inv = filepath.Join(dir, "inventory.yaml")
	state = filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: web1\n    address: 10.0.0.5\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte(`{{ secret "a" }}`), 0o600)
	os.WriteFile(state, []byte("templates:\n  - path: /etc/x\n    src: t.tmpl\n"), 0o600)
	os.MkdirAll(filepath.Dir(keyPath), 0o700)
	recipient, err := agecrypt.WriteNewIdentity(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := agecrypt.Encrypt([]byte("a: from-encrypted\n"), []string{recipient})
	enc = filepath.Join(dir, "prod.secrets.yaml.age")
	os.WriteFile(enc, data, 0o644)
	fake = porttest.NewFake().
		On("stat -c '%U:%G:%a:%n' -- '/' '/etc'", ports.Output{Stdout: "root:root:755:/\nroot:root:755:/etc\n"}).
		On("if [ -e '/etc/x' ]; then stat -c '%f' -- '/etc/x' && sha256sum < '/etc/x'; else exit 3; fi", ports.Output{ExitCode: 3})
	return inv, state, enc, fake
}

func TestEncryptedSecretsWithAgeKeyFlag(t *testing.T) {
	key := filepath.Join(t.TempDir(), "age.key")
	inv, state, enc, fake := encryptedSecretsSetup(t, key)
	t.Setenv("NXGANS_AGE_KEY_FILE", "")
	t.Setenv("HOME", t.TempDir())

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--secrets", enc, "--age-key", key, "-v")

	if code != 0 || !strings.Contains(out, "upload /etc/x (14 bytes") { // "from-encrypted"
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestEncryptedSecretsWithEnvKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "age.key")
	inv, state, enc, fake := encryptedSecretsSetup(t, key)
	t.Setenv("NXGANS_AGE_KEY_FILE", key)
	t.Setenv("HOME", t.TempDir())

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--secrets", enc)

	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestEncryptedSecretsWithDefaultKeyPath(t *testing.T) {
	home := t.TempDir()
	inv, state, enc, fake := encryptedSecretsSetup(t, filepath.Join(home, ".config", "nxgans", "age.key"))
	t.Setenv("NXGANS_AGE_KEY_FILE", "")
	t.Setenv("HOME", home)

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--secrets", enc)

	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestEncryptedSecretsWithoutAnyKeyIsUsageError(t *testing.T) {
	inv, state, enc, fake := encryptedSecretsSetup(t, filepath.Join(t.TempDir(), "age.key"))
	t.Setenv("NXGANS_AGE_KEY_FILE", "")
	t.Setenv("HOME", t.TempDir())

	code, out, _ := run(t, fake, "plan", "-i", inv, "-s", state, "--secrets", enc)

	if code != 2 || !strings.Contains(out, "--age-key") {
		t.Fatalf("code=%d out=%s", code, out)
	}
}

func TestHelpListsFlagsOnce(t *testing.T) {
	_, out, _ := run(t, porttest.NewFake(), "plan", "-h")
	if strings.Count(out, "Flags:") != 1 || !strings.Contains(out, "-age-key") || !strings.Contains(out, "-group") || !strings.Contains(out, "edit|rekey") {
		t.Fatalf("out=%s", out)
	}
}

func TestStateErrorsKeepBaselineFormatAndOrder(t *testing.T) {
	inv, _ := files(t)
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	os.WriteFile(bad, []byte("bad: [\n"), 0o600)

	_, out, _ := run(t, porttest.NewFake(), "plan", "-i", inv, "-s", bad)
	if !strings.HasPrefix(out, "error: "+bad+": yaml:") {
		t.Fatalf("host-independent state errors must not be prefixed with a host: %s", out)
	}

	_, out, _ = run(t, porttest.NewFake(), "plan", "-i", inv, "-s", "nope.yaml", "--host", "zzz")
	if !strings.Contains(out, "nope.yaml") {
		t.Fatalf("state file errors are reported before host selection: %s", out)
	}
}

func groupsInventory(t *testing.T) (inv, state string) {
	dir := t.TempDir()
	inv = filepath.Join(dir, "inventory.yaml")
	state = filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("groups:\n  web: {}\n  db: {}\nhosts:\n  - name: web1\n    address: 10.0.0.5\n    groups: [web]\n  - name: web2\n    address: 10.0.0.6\n    groups: [web]\n  - name: db1\n    address: 10.0.0.7\n    groups: [db]\n"), 0o600)
	os.WriteFile(state, []byte("users:\n  - name: juan\n"), 0o600)
	return inv, state
}

func TestGroupFlagSelectsHostsOfTheGroup(t *testing.T) {
	inv, state := groupsInventory(t)
	fake := porttest.NewFake().On("getent passwd 'juan'", ports.Output{Stdout: "juan:x:1:1::/home/juan:/bin/bash\n"})

	code, out, dialed := run(t, fake, "plan", "-i", inv, "-s", state, "--group", "web")

	if code != 0 || len(dialed) != 2 || dialed[0] != "web1" || dialed[1] != "web2" {
		t.Fatalf("code=%d dialed=%v out=%s", code, dialed, out)
	}
}

func TestGroupFlagErrors(t *testing.T) {
	inv, state := groupsInventory(t)
	for name, args := range map[string][]string{
		"unknown group": {"--group", "cache"},
		"with --host":   {"--group", "web", "--host", "web1"},
	} {
		code, out, dialed := run(t, porttest.NewFake(), append([]string{"plan", "-i", inv, "-s", state}, args...)...)
		if code != 2 || len(dialed) != 0 {
			t.Fatalf("%s: code=%d dialed=%v out=%s", name, code, dialed, out)
		}
	}
}

// winHost answers every inspection script with a missing file in an existing folder.
type winHost struct{}

func (winHost) Run(context.Context, string) (ports.Output, error) {
	return ports.Output{Stdout: "missing|||||yes\r\n"}, nil
}
func (h winHost) RunInput(ctx context.Context, cmd string, _ []byte) (ports.Output, error) {
	return h.Run(ctx, cmd)
}
func (winHost) Close() error { return nil }

func TestVerbosePlanShowsWindowsUploadsWithoutAMode(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	state := filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte("hosts:\n  - name: win1\n    address: 10.0.0.7\n    os: windows\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "t.tmpl"), []byte("hello\n"), 0o600)
	os.WriteFile(state, []byte("templates:\n  - path: C:/app/x.ini\n    src: t.tmpl\n"), 0o600)
	var out, errOut bytes.Buffer
	dial := func(context.Context, nxyaml.Host) (ports.Transport, error) { return winHost{}, nil }

	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", state, "-v"}, &out, &errOut, dial)

	if code != 0 || !strings.Contains(out.String(), "upload C:\\app\\x.ini (6 bytes)\n") || strings.Contains(out.String(), "mode 0000") {
		t.Fatalf("code=%d out=%s%s", code, out.String(), errOut.String())
	}
}

func TestVersionFlagPrintsVersion(t *testing.T) {
	for _, arg := range []string{"-V", "-version", "--version", "version"} {
		code, out, _ := run(t, porttest.NewFake(), arg)
		if code != cli.ExitOK || !strings.HasPrefix(out, "nxgans ") || !strings.HasSuffix(out, "\n") {
			t.Fatalf("%s: code=%d out=%q", arg, code, out)
		}
	}
}

func TestLowercaseVIsNotVersion(t *testing.T) {
	code, out, _ := run(t, porttest.NewFake(), "-v")
	if code != cli.ExitUsage || strings.HasPrefix(out, "nxgans ") {
		t.Fatalf("-v alone must not print the version: code=%d out=%q", code, out)
	}
}
