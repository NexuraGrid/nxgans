package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/cli"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const adoptInventory = "hosts:\n  - name: prod\n    address: 10.0.0.1\n  - name: staging\n    address: 10.0.0.2\n"

const adoptState = `# app state
env_files:
  - path: /srv/app/.env
    set:
      APP_ENV: production   # kept
blocks:
  - path: /srv/app/.htaccess
    name: cache
    content: |
      ExpiresActive On
`

const cacheBlock = "# BEGIN nxgans cache\nExpiresActive On\n# END nxgans cache\n"

// fileRead is the command an env_files or blocks entry reads its file with.
func fileRead(p string) string {
	return fmt.Sprintf(`p='%s'; if [ -L "$p" ]; then exit 5; fi; if [ ! -e "$p" ]; then exit 3; fi; if [ ! -f "$p" ]; then exit 6; fi; stat -c '%%f:%%U:%%G' -- "$p" && cat -- "$p"`, p)
}

// hostFiles is a host where each file of files exists, owned by root under
// root-owned folders.
func hostFiles(files map[string]string) *porttest.FakeTransport {
	fake := porttest.NewFake()
	for p, content := range files {
		var dirs []string
		for d := path.Dir(p); d != "/"; d = path.Dir(d) {
			dirs = append([]string{d}, dirs...)
		}
		dirs = append([]string{"/"}, dirs...)
		var q, out []string
		for _, d := range dirs {
			q = append(q, "'"+d+"'")
			out = append(out, "root:root:755:"+d)
		}
		fake.On("stat -c '%U:%G:%a:%n' -- "+strings.Join(q, " "), ports.Output{Stdout: strings.Join(out, "\n") + "\n"})
		fake.On(fileRead(p), ports.Output{Stdout: "81a4:root:root\n" + content})
	}
	return fake
}

type adoptRun struct {
	code           int
	stdout, stderr string
	asked          []string // hidden prompts
}

// runAdoptWith runs nxgans with a terminal on stdin holding answers, hidden
// values from values, and one fake transport per host (a missing host fails
// to connect).
func runAdoptWith(t *testing.T, hosts map[string]*porttest.FakeTransport, answers string, values []string, args ...string) adoptRun {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(answers)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()
	defer cli.SetTerminal(func() bool { return true })()
	var res adoptRun
	defer cli.SetPasswordPrompt(func(prompt string) (string, error) {
		res.asked = append(res.asked, prompt)
		if len(values) == 0 {
			return "", errors.New("no more values")
		}
		v := values[0]
		values = values[1:]
		return v, nil
	})()
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) {
		if f, ok := hosts[h.Name]; ok {
			return f, nil
		}
		return nil, errors.New("connection refused")
	}
	var out, errOut bytes.Buffer
	res.code = cli.Run(context.Background(), args, &out, &errOut, dial)
	res.stdout, res.stderr = out.String(), errOut.String()
	return res
}

func adoptFiles(t *testing.T, state string) (dir, inv, st string) {
	t.Helper()
	dir = t.TempDir()
	inv, st = filepath.Join(dir, "inventory.yaml"), filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte(adoptInventory), 0o600)
	os.WriteFile(st, []byte(state), 0o640)
	return dir, inv, st
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func noValues(t *testing.T, r adoptRun, values ...string) {
	t.Helper()
	for _, v := range values {
		if strings.Contains(r.stdout+r.stderr+strings.Join(r.asked, ""), v) {
			t.Errorf("output shows the value %q:\n%s%s", v, r.stdout, r.stderr)
		}
	}
}

func twoHosts() map[string]*porttest.FakeTransport {
	return map[string]*porttest.FakeTransport{
		"prod": hostFiles(map[string]string{
			"/srv/app/.env":      "APP_ENV=production\nMAIL_PORT=mp-prod\nDB_PASS=s3cret-prod\n",
			"/srv/app/.htaccess": cacheBlock + "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\nSetEnv APP_MODE mode-prod\n",
		}),
		"staging": hostFiles(map[string]string{
			"/srv/app/.env":      "APP_ENV=production\nMAIL_PORT=mp-stg\n",
			"/srv/app/.htaccess": cacheBlock + "RewriteEngine On\nRewriteRule ^api/(.*)$ index.php [L]\nSetEnv APP_MODE mode-stg\n",
		}),
	}
}

var secretValues = []string{"mp-prod", "mp-stg", "s3cret-prod", "mode-prod", "mode-stg"}

func TestAdoptManagesVariablesAndLinesOfEveryHost(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	hosts := twoHosts()

	// MAIL_PORT: manage; DB_PASS (prod only): only prod; three .htaccess lines: manage.
	r := runAdoptWith(t, hosts, "m\no\nm\nm\nm\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	wantState := `# app state
env_files:
  - path: /srv/app/.env
    set:
      APP_ENV: production   # kept
      MAIL_PORT: '{{ hostSecret "MAIL_PORT" }}'
      DB_PASS: '{{ hostSecret "DB_PASS" }}'
    only:
      DB_PASS: [prod]
blocks:
  - path: /srv/app/.htaccess
    name: cache
    content: |
      ExpiresActive On
  - path: /srv/app/.htaccess
    name: adopted
    position: in-place
    content: |
      RewriteEngine On
      RewriteRule ^api/(.*)$ index.php [L]
      SetEnv APP_MODE {{ hostSecret "APP_MODE" }}
`
	if got := readFile(t, st); got != wantState {
		t.Fatalf("state:\n%s\nwant:\n%s", got, wantState)
	}
	secrets := filepath.Join(dir, "secrets.yaml")
	wantSecrets := "prod:\n  MAIL_PORT: \"mp-prod\"\n  DB_PASS: \"s3cret-prod\"\n  APP_MODE: \"mode-prod\"\nstaging:\n  MAIL_PORT: \"mp-stg\"\n  APP_MODE: \"mode-stg\"\n"
	if got := readFile(t, secrets); got != wantSecrets {
		t.Fatalf("secrets:\n%s\nwant:\n%s", got, wantSecrets)
	}
	if info, _ := os.Stat(secrets); info.Mode().Perm() != 0o600 {
		t.Fatalf("secrets mode = %v", info.Mode().Perm())
	}
	for _, want := range []string{
		"MAIL_PORT on prod, staging, values differ",
		"DB_PASS on prod only (not on staging)",
		"every host, only prod, ignore or skip? [e/o/i/s]",
		`line "RewriteEngine On" on prod, staging`,
		"SetEnv APP_MODE on prod, staging, values differ",
		"/srv/app/.env: set MAIL_PORT on every host (key <host>.MAIL_PORT)",
		"/srv/app/.env: set DB_PASS only on prod (key <host>.DB_PASS)",
		"/srv/app/.htaccess: add block adopted in place, 3 lines, on every host: RewriteEngine, RewriteRule, SetEnv APP_MODE",
		"add 5 keys: prod.MAIL_PORT, staging.MAIL_PORT, prod.DB_PASS, prod.APP_MODE, staging.APP_MODE",
		"Write these changes? [y/N]",
		"Wrote " + secrets + " (5 keys added).",
		"Wrote " + st + ".",
		"Pass " + secrets + " with --secrets to plan and apply.",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}
	noValues(t, r, secretValues...)

	// The next plan wraps the lines where they are, sets no variable (the
	// values are the same) and notes nothing: what adopt chose is managed.
	var out, errOut bytes.Buffer
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) { return hosts[h.Name], nil }
	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", st, "--secrets", secrets}, &out, &errOut, dial)
	if code != 0 || strings.Count(out.String(), "~ block[/srv/app/.htaccess#adopted]: wrap 3 lines in block adopted") != 2 ||
		strings.Contains(out.String(), "env-file") || strings.Contains(out.String(), "not managed") {
		t.Fatalf("plan: code=%d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestAdoptAnswersForAnItemOnOneHostOnly(t *testing.T) {
	dir, inv, st := adoptFiles(t, "env_files:\n  - path: /srv/app/.env\n    set:\n      APP_ENV: production\n")
	hosts := map[string]*porttest.FakeTransport{
		"prod":    hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\nA1=v1-prod\nA2=v2-prod\nA3=v3-prod\nA4=v4-prod\n"}),
		"staging": hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n"}),
	}

	r := runAdoptWith(t, hosts, "every host\no\ni\ns\ny\n", []string{"v1-stg"}, "adopt", "-i", inv, "-s", st)

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	want := "env_files:\n  - path: /srv/app/.env\n    set:\n      APP_ENV: production\n" +
		"      A1: '{{ hostSecret \"A1\" }}'\n      A2: '{{ hostSecret \"A2\" }}'\n" +
		"    only:\n      A2: [prod]\n    ignore:\n      - A3\n"
	if got := readFile(t, st); got != want {
		t.Fatalf("state:\n%s\nwant:\n%s", got, want)
	}
	if got := readFile(t, filepath.Join(dir, "secrets.yaml")); got != "prod:\n  A1: \"v1-prod\"\n  A2: \"v2-prod\"\nstaging:\n  A1: \"v1-stg\"\n" {
		t.Fatalf("secrets:\n%s", got)
	}
	if len(r.asked) != 1 || !strings.Contains(r.asked[0], "value of A1 for staging (hidden)") {
		t.Fatalf("asked %q", r.asked)
	}
	if !strings.Contains(r.stdout, "/srv/app/.env: ignore A3") || strings.Contains(r.stdout, "A4:") {
		t.Fatalf("stdout:\n%s", r.stdout)
	}
	noValues(t, r, "v1-prod", "v2-prod", "v3-prod", "v4-prod", "v1-stg")
}

func TestAdoptWritesNothingWithoutYes(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)

	r := runAdoptWith(t, twoHosts(), "m\no\nm\nm\nm\nN\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 0 || !strings.Contains(r.stdout, "Nothing was written.") || readFile(t, st) != adoptState {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.yaml")); !os.IsNotExist(err) {
		t.Fatalf("secrets file written: %v", err)
	}
}

func TestAdoptStopsWhenAHostCannotBeRead(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	hosts := twoHosts()
	delete(hosts, "staging")

	r := runAdoptWith(t, hosts, "m\nm\nm\nm\nm\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stderr, "error: host staging: connection failed: connection refused") ||
		!strings.Contains(r.stderr, "nothing was written") || strings.Contains(r.stdout, "manage") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if readFile(t, st) != adoptState {
		t.Fatal("state changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.yaml")); !os.IsNotExist(err) {
		t.Fatalf("secrets file written: %v", err)
	}
}

func TestAdoptRefusesAKeyThatHasAnotherValue(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	secrets := filepath.Join(dir, "secrets.yaml")
	os.WriteFile(secrets, []byte("prod:\n  MAIL_PORT: \"old-port\"\n"), 0o600)

	r := runAdoptWith(t, twoHosts(), "m\ns\ns\ns\ns\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stderr, "key prod.MAIL_PORT already exists in "+secrets+" with another value; nothing was written") ||
		strings.Contains(r.stdout, "Write these changes") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if readFile(t, st) != adoptState || readFile(t, secrets) != "prod:\n  MAIL_PORT: \"old-port\"\n" {
		t.Fatal("a file was written")
	}
	noValues(t, r, append(secretValues, "old-port")...)
}

func TestAdoptRefusesLinesThatAreNotTogetherOnEveryHost(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	hosts := twoHosts()
	hosts["staging"] = hostFiles(map[string]string{
		"/srv/app/.env":      "APP_ENV=production\n",
		"/srv/app/.htaccess": cacheBlock + "RewriteRule ^api/(.*)$ index.php [L]\nRewriteEngine On\n",
	})

	r := runAdoptWith(t, hosts, "s\ns\nm\nm\ns\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stderr, "/srv/app/.htaccess: the chosen lines are not together and in the same order on prod and staging") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if readFile(t, st) != adoptState {
		t.Fatal("state changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.yaml")); !os.IsNotExist(err) {
		t.Fatal("secrets file written")
	}
}

func TestAdoptProjectLevel(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)

	r := runAdoptWith(t, twoHosts(), "m\ns\ns\ns\ns\ny\n", nil, "adopt", "-i", inv, "-s", st, "--project", "shop")

	if r.code != 0 || !strings.Contains(readFile(t, st), `MAIL_PORT: '{{ hostSecret "shop.MAIL_PORT" }}'`) {
		t.Fatalf("code=%d\n%s%s\n%s", r.code, r.stdout, r.stderr, readFile(t, st))
	}
	if got := readFile(t, filepath.Join(dir, "secrets.yaml")); got != "prod:\n  shop:\n    MAIL_PORT: \"mp-prod\"\nstaging:\n  shop:\n    MAIL_PORT: \"mp-stg\"\n" {
		t.Fatalf("secrets:\n%s", got)
	}
	r = runAdoptWith(t, twoHosts(), "", nil, "adopt", "-i", inv, "-s", st, "--project", "a.b")
	if r.code != 2 || !strings.Contains(r.stderr, `--project "a.b": use letters, digits, _ and - only`) {
		t.Fatalf("code=%d\n%s", r.code, r.stderr)
	}
}

func TestAdoptProjectPerFileEditsTheIncludedFiles(t *testing.T) {
	dir, inv, st := adoptFiles(t, "# both projects\ninclude: [shop.yaml, shop-b.yaml]\n")
	shop, shopB := filepath.Join(dir, "shop.yaml"), filepath.Join(dir, "shop-b.yaml")
	os.WriteFile(shop, []byte("env_files:\n  - path: /srv/shop/.env\n    set: {APP_ENV: production}\n"), 0o640)
	os.WriteFile(shopB, []byte("env_files:\n  - path: /srv/shop-b/.env\n    set: {APP_ENV: production}\n"), 0o640)
	host := func(a, b string) *porttest.FakeTransport {
		return hostFiles(map[string]string{"/srv/shop/.env": "APP_ENV=production\nMAIL_PORT=" + a + "\n", "/srv/shop-b/.env": "APP_ENV=production\nMAIL_PORT=" + b + "\n"})
	}
	hosts := map[string]*porttest.FakeTransport{"prod": host("pa", "pb"), "staging": host("sa", "sb")}

	r := runAdoptWith(t, hosts, "m\nm\ny\n", nil, "adopt", "-i", inv, "-s", st, "--project-per-file")

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, shop); got != "env_files:\n  - path: /srv/shop/.env\n    set: {APP_ENV: production, MAIL_PORT: '{{ projectSecret \"MAIL_PORT\" }}'}\n" {
		t.Fatalf("shop.yaml:\n%s", got)
	}
	if got := readFile(t, shopB); !strings.Contains(got, `{{ projectSecret "MAIL_PORT" }}`) {
		t.Fatalf("shop-b.yaml:\n%s", got)
	}
	if readFile(t, st) != "# both projects\ninclude: [shop.yaml, shop-b.yaml]\n" {
		t.Fatal("root state changed")
	}
	want := "prod:\n  shop:\n    MAIL_PORT: \"pa\"\n  shop-b:\n    MAIL_PORT: \"pb\"\nstaging:\n  shop:\n    MAIL_PORT: \"sa\"\n  shop-b:\n    MAIL_PORT: \"sb\"\n"
	if got := readFile(t, filepath.Join(dir, "secrets.yaml")); got != want {
		t.Fatalf("secrets:\n%s", got)
	}
	planHasNoEnvChange(t, hosts, inv, st, filepath.Join(dir, "secrets.yaml"))
}

// planHasNoEnvChange runs plan after adopt: the references written resolve to
// the values the hosts have, so no env file changes.
func planHasNoEnvChange(t *testing.T, hosts map[string]*porttest.FakeTransport, inv, st, secrets string) {
	t.Helper()
	var out, errOut bytes.Buffer
	dial := func(_ context.Context, h nxyaml.Host) (ports.Transport, error) { return hosts[h.Name], nil }
	code := cli.Run(context.Background(), []string{"plan", "-i", inv, "-s", st, "--secrets", secrets}, &out, &errOut, dial)
	if code != 0 || strings.Contains(out.String(), "env-file") || strings.Contains(out.String(), "not managed") {
		t.Fatalf("plan: code=%d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestAdoptProjectPerFileKeepsTheFolderInsideTheKey(t *testing.T) {
	state := "env_files:\n  - path: /srv/shop/api/.env\n    set: {APP_ENV: production}\n  - path: /srv/shop/web/.env\n    set: {APP_ENV: production}\n"
	dir, inv, st := adoptFiles(t, state)
	host := func(api, web string) *porttest.FakeTransport {
		return hostFiles(map[string]string{
			"/srv/shop/api/.env": "APP_ENV=production\nDB_PASSWORD=" + api + "\n",
			"/srv/shop/web/.env": "APP_ENV=production\nDB_PASSWORD=" + web + "\n",
		})
	}
	hosts := map[string]*porttest.FakeTransport{"prod": host("pw-api", "pw-web"), "staging": host("st", "st")}

	r := runAdoptWith(t, hosts, "m\nm\ny\n", nil, "adopt", "-i", inv, "-s", st, "--project-per-file")

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	got := readFile(t, st)
	for _, want := range []string{`{{ projectSecret "api.DB_PASSWORD" }}`, `{{ projectSecret "web.DB_PASSWORD" }}`} {
		if !strings.Contains(got, want) {
			t.Errorf("state lacks %s:\n%s", want, got)
		}
	}
	want := "prod:\n  state:\n    api:\n      DB_PASSWORD: \"pw-api\"\n    web:\n      DB_PASSWORD: \"pw-web\"\n" +
		"staging:\n  state:\n    api:\n      DB_PASSWORD: \"st\"\n    web:\n      DB_PASSWORD: \"st\"\n"
	if s := readFile(t, filepath.Join(dir, "secrets.yaml")); s != want {
		t.Fatalf("secrets:\n%s\nwant:\n%s", s, want)
	}
	planHasNoEnvChange(t, hosts, inv, st, filepath.Join(dir, "secrets.yaml"))
	noValues(t, r, "pw-api", "pw-web")
}

func TestAdoptAddsTheFolderOnlyWhenTwoFilesOfAProjectDiffer(t *testing.T) {
	state := "env_files:\n  - path: /srv/shop/api/.env\n    set: {APP_ENV: production}\n  - path: /srv/shop/web/.env\n    set: {APP_ENV: production}\n"
	dir, inv, st := adoptFiles(t, state)
	host := func(api, web string) *porttest.FakeTransport {
		return hostFiles(map[string]string{
			"/srv/shop/api/.env": "APP_ENV=production\nDB_PASSWORD=" + api + "\nMAIL_PORT=587\n",
			"/srv/shop/web/.env": "APP_ENV=production\nDB_PASSWORD=" + web + "\nMAIL_PORT=587\n",
		})
	}
	hosts := map[string]*porttest.FakeTransport{"prod": host("pw-api", "pw-web"), "staging": host("st", "st")}

	r := runAdoptWith(t, hosts, "m\nm\nm\nm\ny\n", nil, "adopt", "-i", inv, "-s", st, "--project", "shop")

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	got := readFile(t, st)
	for _, want := range []string{`{{ hostSecret "shop.api.DB_PASSWORD" }}`, `{{ hostSecret "shop.web.DB_PASSWORD" }}`, `{{ hostSecret "shop.MAIL_PORT" }}`} {
		if !strings.Contains(got, want) {
			t.Errorf("state lacks %s:\n%s", want, got)
		}
	}
	want := "prod:\n  shop:\n    api:\n      DB_PASSWORD: \"pw-api\"\n    MAIL_PORT: \"587\"\n    web:\n      DB_PASSWORD: \"pw-web\"\n" +
		"staging:\n  shop:\n    api:\n      DB_PASSWORD: \"st\"\n    MAIL_PORT: \"587\"\n    web:\n      DB_PASSWORD: \"st\"\n"
	if s := readFile(t, filepath.Join(dir, "secrets.yaml")); s != want {
		t.Fatalf("secrets:\n%s\nwant:\n%s", s, want)
	}
	planHasNoEnvChange(t, hosts, inv, st, filepath.Join(dir, "secrets.yaml"))
	noValues(t, r, "pw-api", "pw-web")
}

func TestAdoptRefusesAKeyThatStillCollides(t *testing.T) {
	state := "env_files:\n  - path: /srv/a/api/.env\n    set: {APP_ENV: production}\n  - path: /srv/b/api/.env\n    set: {APP_ENV: production}\n"
	dir, inv, st := adoptFiles(t, state)
	host := func(a, b string) *porttest.FakeTransport {
		return hostFiles(map[string]string{"/srv/a/api/.env": "APP_ENV=production\nDB_PASSWORD=" + a + "\n", "/srv/b/api/.env": "APP_ENV=production\nDB_PASSWORD=" + b + "\n"})
	}
	hosts := map[string]*porttest.FakeTransport{"prod": host("pw-one", "pw-two"), "staging": host("x", "x")}

	r := runAdoptWith(t, hosts, "m\nm\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stderr, "secret key prod.api.DB_PASSWORD would hold two different values (/srv/a/api/.env and /srv/b/api/.env)") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if readFile(t, st) != state {
		t.Fatal("state changed")
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.yaml")); !os.IsNotExist(err) {
		t.Fatal("secrets file written")
	}
	noValues(t, r, "pw-one", "pw-two")
}

func TestAdoptNonContiguousLinesMakeTwoBlocksAndIgnoresByName(t *testing.T) {
	_, inv, st := adoptFiles(t, adoptState)
	htaccess := cacheBlock + "RewriteEngine On\nOptions -Indexes\nRewriteRule ^api/(.*)$ index.php [L]\nSetEnv DB_PASS a\\b\n"
	hosts := map[string]*porttest.FakeTransport{
		"prod":    hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": htaccess}),
		"staging": hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": htaccess}),
	}

	// RewriteEngine: manage; Options: ignore; RewriteRule: manage; SetEnv
	// DB_PASS (a value with \): it cannot be managed, so "m" is asked again.
	r := runAdoptWith(t, hosts, "m\ni\nm\nm\ni\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	want := `# app state
env_files:
  - path: /srv/app/.env
    set:
      APP_ENV: production   # kept
blocks:
  - path: /srv/app/.htaccess
    name: cache
    content: |
      ExpiresActive On
    ignore:
      - Options -Indexes
      - SetEnv DB_PASS
  - path: /srv/app/.htaccess
    name: adopted
    position: in-place
    content: |
      RewriteEngine On
  - path: /srv/app/.htaccess
    name: adopted-2
    position: in-place
    content: |
      RewriteRule ^api/(.*)$ index.php [L]
`
	if got := readFile(t, st); got != want {
		t.Fatalf("state:\n%s\nwant:\n%s", got, want)
	}
	for _, s := range []string{"it cannot be managed: its value on prod cannot be written back as a secret", "ignore or skip? [i/s]", "please answer i or s"} {
		if !strings.Contains(r.stdout, s) {
			t.Errorf("stdout lacks %q:\n%s", s, r.stdout)
		}
	}
	noValues(t, r, `a\b`)
}

func TestAdoptAddsToAnAgeEncryptedSecretsFile(t *testing.T) {
	dir, key, enc := encryptedRepo(t, "prod:\n  OLD: \"x\"\n")
	inv, st := filepath.Join(dir, "inventory.yaml"), filepath.Join(dir, "state.yaml")
	os.WriteFile(inv, []byte(adoptInventory), 0o600)
	os.WriteFile(st, []byte(adoptState), 0o640)

	r := runAdoptWith(t, twoHosts(), "m\ns\ns\ns\ns\ny\n", nil, "adopt", "-i", inv, "-s", st, "--secrets", enc, "--age-key", key)

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := decrypt(t, key, enc); got != "prod:\n  OLD: \"x\"\n  MAIL_PORT: \"mp-prod\"\nstaging:\n  MAIL_PORT: \"mp-stg\"\n" {
		t.Fatalf("decrypted:\n%s", got)
	}
	if strings.Contains(readFile(t, enc), "mp-prod") {
		t.Fatal("written in clear")
	}
}

func TestAdoptRefusesAnAgeOutputWithoutRecipients(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	out := filepath.Join(dir, "prod.secrets.yaml.age")

	r := runAdoptWith(t, twoHosts(), "", nil, "adopt", "-i", inv, "-s", st, "--secrets-out", out)

	if r.code != 2 || !strings.Contains(r.stderr, "no recipients to encrypt it again for (create .age-recipients next to it)") || strings.Contains(r.stdout, "reading") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestAdoptNeedsATerminal(t *testing.T) {
	_, inv, st := adoptFiles(t, adoptState)
	defer cli.SetTerminal(func() bool { return false })()
	var out, errOut bytes.Buffer

	code := cli.Run(context.Background(), []string{"adopt", "-i", inv, "-s", st}, &out, &errOut, nil)

	if code != 2 || errOut.String() != "error: nxgans adopt asks questions; run it in a terminal\n" || out.Len() != 0 {
		t.Fatalf("code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestAdoptStopsAtTheEndOfInput(t *testing.T) {
	_, inv, st := adoptFiles(t, adoptState)

	r := runAdoptWith(t, twoHosts(), "x\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stdout, "please answer m, i or s") || !strings.Contains(r.stderr, "no answer (end of input); nothing was written") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if readFile(t, st) != adoptState {
		t.Fatal("state changed")
	}
}

func TestUsageListsAdopt(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := cli.Run(context.Background(), nil, &out, &errOut, nil); code != 2 || !strings.Contains(errOut.String(), "nxgans adopt -i <inventory.yaml> -s <state.yaml>") {
		t.Fatalf("code=%d err=%s", code, errOut.String())
	}
}

func TestAdoptBlockOnlyOnSomeHostsAndASetEnvValueForAHostThatLacksIt(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)
	hosts := map[string]*porttest.FakeTransport{
		"prod":    hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": cacheBlock + "RewriteEngine On\n\nSetEnv APP_MODE mode-prod\n"}),
		"staging": hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": cacheBlock}),
	}

	// RewriteEngine: only prod; SetEnv APP_MODE: every host, its staging
	// value asked (a value with \ is refused and asked again).
	r := runAdoptWith(t, hosts, "o\ne\ny\n", []string{`bad\value`, "mode stg"}, "adopt", "-i", inv, "-s", st)

	if r.code != 0 {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	got := readFile(t, st)
	want := adoptState + "  - path: /srv/app/.htaccess\n    name: adopted\n    position: in-place\n    only: [prod]\n    content: |\n      RewriteEngine On\n" +
		"  - path: /srv/app/.htaccess\n    name: adopted-2\n    position: in-place\n    content: |\n      SetEnv APP_MODE {{ hostSecret \"APP_MODE\" }}\n"
	if got != want {
		t.Fatalf("state:\n%s\nwant:\n%s", got, want)
	}
	if s := readFile(t, filepath.Join(dir, "secrets.yaml")); s != "prod:\n  APP_MODE: \"mode-prod\"\nstaging:\n  APP_MODE: \"mode stg\"\n" {
		t.Fatalf("secrets:\n%s", s)
	}
	if len(r.asked) != 2 || !strings.Contains(r.stderr, "the value of secret APP_MODE has \\") {
		t.Fatalf("asked=%q stderr=%s", r.asked, r.stderr)
	}
	noValues(t, r, "mode-prod", "mode stg", `bad\value`)
}

func TestAdoptWithOneHostLimitsWhatItManagesToThatHost(t *testing.T) {
	dir, inv, st := adoptFiles(t, adoptState)

	r := runAdoptWith(t, twoHosts(), "m\ns\ns\ns\ns\ny\n", nil, "adopt", "-i", inv, "-s", st, "--host", "prod")

	if r.code != 0 || !strings.Contains(r.stdout, "Note: 1 host of 2 hosts read") || strings.Contains(r.stdout, "reading staging") {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, st); !strings.Contains(got, "    only:\n      MAIL_PORT: [prod]\n") {
		t.Fatalf("state:\n%s", got)
	}
	if s := readFile(t, filepath.Join(dir, "secrets.yaml")); s != "prod:\n  MAIL_PORT: \"mp-prod\"\n" {
		t.Fatalf("secrets:\n%s", s)
	}
}

func TestAdoptRefusesOneRunWithEveryHostAndOnlyAnswers(t *testing.T) {
	_, inv, st := adoptFiles(t, adoptState)
	hosts := map[string]*porttest.FakeTransport{
		"prod":    hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": cacheBlock + "RewriteEngine On\nOptions -Indexes\n"}),
		"staging": hostFiles(map[string]string{"/srv/app/.env": "APP_ENV=production\n", "/srv/app/.htaccess": cacheBlock}),
	}

	r := runAdoptWith(t, hosts, "e\no\ny\n", nil, "adopt", "-i", inv, "-s", st)

	if r.code != 1 || !strings.Contains(r.stderr, "lines next to each other are managed on every host and only on some") || readFile(t, st) != adoptState {
		t.Fatalf("code=%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}
