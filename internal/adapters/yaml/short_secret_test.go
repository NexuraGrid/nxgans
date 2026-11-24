package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// shortSecretState uses ref (a secret reference) in every place a secret is
// allowed: env_files set, container env, a template file and a SetEnv value.
func shortSecretState(ref string) map[string]string {
	return map[string]string{
		"state.yaml": `
env_files:
  - path: /srv/app/.env
    set:
      MAIL_PORT: '` + ref + `'
containers:
  - name: api
    image: img
    env:
      MAIL_PORT: '` + ref + `'
templates:
  - path: /srv/app/mail.conf
    src: mail.conf.tmpl
blocks:
  - path: /srv/app/.htaccess
    name: app
    content: |
      SetEnv MAIL_PORT ` + ref + `
`,
		"mail.conf.tmpl": "port=" + ref + "\n",
	}
}

// secretUses returns, in order, the value each place of shortSecretState got.
func secretUses(t *testing.T, res []ports.Resource) []string {
	t.Helper()
	var got []string
	for _, r := range res {
		switch v := r.(type) {
		case modules.EnvFile:
			got = append(got, "env_files="+v.Set["MAIL_PORT"])
		case modules.Container:
			got = append(got, "container="+v.Env["MAIL_PORT"])
		case modules.Template:
			got = append(got, "template="+string(v.Content))
		case modules.WinTemplate:
			got = append(got, "template="+string(v.Content))
		case modules.Block:
			got = append(got, "block="+v.Content)
		}
	}
	return got
}

func TestHostSecretEqualsThePrintfForm(t *testing.T) {
	secrets := fakeSecrets{"prod.MAIL_PORT": "587"}
	host := templating.Host{Name: "prod"}
	short, err := nxyaml.LoadState(writeTree(t, shortSecretState(`{{ hostSecret "MAIL_PORT" }}`)), secrets, host)
	if err != nil {
		t.Fatal(err)
	}
	long, err := nxyaml.LoadState(writeTree(t, shortSecretState(`{{ secret (printf "%s.MAIL_PORT" .Host.Name) }}`)), secrets, host)
	if err != nil {
		t.Fatal(err)
	}
	got, want := strings.Join(secretUses(t, short), "|"), strings.Join(secretUses(t, long), "|")
	if got != want {
		t.Fatalf("hostSecret: %q\nprintf:     %q", got, want)
	}
	for _, use := range []string{"container=587", "template=port=587\n", "env_files=587", "block=SetEnv MAIL_PORT 587\n"} {
		if !strings.Contains(got, use) {
			t.Fatalf("missing %q in %q", use, got)
		}
	}
}

func TestHostSecretOnWindowsHosts(t *testing.T) {
	ref := `{{ hostSecret "MAIL_PORT" }}`
	state := writeTree(t, map[string]string{
		"state.yaml": `
env_files:
  - path: 'C:\app\.env'
    set:
      MAIL_PORT: '` + ref + `'
templates:
  - path: 'C:\app\mail.conf'
    src: mail.conf.tmpl
blocks:
  - path: 'C:\app\.htaccess'
    name: app
    content: |
      SetEnv MAIL_PORT ` + ref + `
`,
		"mail.conf.tmpl": "port=" + ref + "\n",
	})
	res, err := nxyaml.LoadState(state, fakeSecrets{"win1.MAIL_PORT": "587"}, templating.Host{Name: "win1", OS: nxyaml.OSWindows})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(secretUses(t, res), "|")
	if got != "template=port=587\n|env_files=587|block=SetEnv MAIL_PORT 587\n" {
		t.Fatalf("got %q", got)
	}
}

func TestProjectSecretInEachStateOfAProject(t *testing.T) {
	ref := `{{ projectSecret "MAIL_PORT" }}`
	files := shortSecretState(ref)
	secrets := fakeSecrets{"prod.shop.MAIL_PORT": "587", "prod.shop-b.MAIL_PORT": "2525"}
	for project, port := range map[string]string{"shop": "587", "shop-b": "2525"} {
		tree := map[string]string{project + ".yaml": files["state.yaml"], "mail.conf.tmpl": files["mail.conf.tmpl"]}
		dir := strings.TrimSuffix(writeTree(t, tree), "state.yaml")
		res, err := nxyaml.LoadState(dir+project+".yaml", secrets, templating.Host{Name: "prod"})
		if err != nil {
			t.Fatalf("%s: %v", project, err)
		}
		got := strings.Join(secretUses(t, res), "|")
		want := "template=port=" + port + "\n|env_files=" + port + "|block=SetEnv MAIL_PORT " + port + "\n|container=" + port
		if got != want {
			t.Fatalf("%s: got %q, want %q", project, got, want)
		}
	}
}

func TestProjectSecretInOneStateIncludingTwoProjects(t *testing.T) {
	ref := `{{ projectSecret "MAIL_PORT" }}`
	project := func(name string) string {
		return `
env_files:
  - path: /srv/` + name + `/.env
    set:
      MAIL_PORT: '` + ref + `'
templates:
  - path: /srv/` + name + `/mail.conf
    src: mail.conf.tmpl
blocks:
  - path: /srv/` + name + `/.htaccess
    name: app
    content: |
      SetEnv MAIL_PORT ` + ref + `
`
	}
	// Both project files hold the same lines (paths aside); each gets its own key.
	state := writeTree(t, map[string]string{
		"state.yaml": "include: [projects/shop.yaml, projects/shop-b.yaml]\n" +
			"env_files:\n  - path: /srv/main/.env\n    set:\n      MAIL_PORT: '" + ref + "'\n",
		"projects/shop.yaml":      project("shop"),
		"projects/shop-b.yaml":    project("shop-b"),
		"projects/mail.conf.tmpl": "port=" + ref + "\n",
	})
	secrets := fakeSecrets{"prod.state.MAIL_PORT": "1", "prod.shop.MAIL_PORT": "587", "prod.shop-b.MAIL_PORT": "2525"}
	res, err := nxyaml.LoadState(state, secrets, templating.Host{Name: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res {
		switch v := r.(type) {
		case modules.EnvFile:
			got = append(got, v.Path+"="+v.Set["MAIL_PORT"])
		case modules.Template:
			got = append(got, v.Path+"="+string(v.Content))
		case modules.Block:
			got = append(got, v.Path+"="+v.Content)
		}
	}
	want := "/srv/shop/mail.conf=port=587\n|/srv/shop-b/mail.conf=port=2525\n|" +
		"/srv/main/.env=1|/srv/shop/.env=587|/srv/shop-b/.env=2525|" +
		"/srv/shop/.htaccess=SetEnv MAIL_PORT 587\n|/srv/shop-b/.htaccess=SetEnv MAIL_PORT 2525\n"
	if s := strings.Join(got, "|"); s != want {
		t.Fatalf("got  %q\nwant %q", s, want)
	}
	if err := nxyaml.CheckState(state); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
}

func TestProjectSecretRefusesAStateFileNameThatIsNotAProject(t *testing.T) {
	dir := strings.TrimSuffix(writeTree(t, map[string]string{
		"shop.prod.yaml": "include: [shop b.yaml]\npackages:\n  - name: git\n",
		"shop b.yaml":    "env_files:\n  - path: /srv/app/.env\n    set:\n      MAIL_PORT: '{{ hostSecret \"MAIL_PORT\" }}'\n",
	}), "state.yaml")
	secrets := fakeSecrets{"prod.MAIL_PORT": "587"}
	// The names only matter where projectSecret is used.
	if _, err := nxyaml.LoadState(dir+"shop.prod.yaml", secrets, templating.Host{Name: "prod"}); err != nil {
		t.Fatalf("without projectSecret: %v", err)
	}
	for file, body := range map[string]string{
		"shop.prod.yaml": "env_files:\n  - path: /srv/app/.env\n    set:\n      MAIL_PORT: '{{ projectSecret \"MAIL_PORT\" }}'\n",
		"shop b.yaml":    "env_files:\n  - path: /srv/app/.env\n    set:\n      MAIL_PORT: '{{ projectSecret \"MAIL_PORT\" }}'\n",
	} {
		tree := map[string]string{"shop.prod.yaml": "include: [shop b.yaml]\n", "shop b.yaml": "packages:\n  - name: git\n"}
		tree[file] = body
		if file == "shop.prod.yaml" {
			tree[file] = "include: [shop b.yaml]\n" + body
		}
		root := strings.TrimSuffix(writeTree(t, tree), "state.yaml") + "shop.prod.yaml"
		_, err := nxyaml.LoadState(root, secrets, templating.Host{Name: "prod"})
		if err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "letters, digits, _ and -") {
			t.Fatalf("%s: got %v", file, err)
		}
	}
}

func TestShortSecretsAreRefusedWhereSecretIs(t *testing.T) {
	for _, ref := range []string{`{{ secret "prod.K" }}`, `{{ hostSecret "K" }}`, `{{ projectSecret "K" }}`} {
		for _, body := range []string{
			"containers:\n  - name: api\n    image: 'img:" + ref + "'\n",
			"users:\n  - name: '" + ref + "'\n",
			"env_files:\n  - path: '/srv/" + ref + "'\n    set: {A: b}\n",
		} {
			_, err := nxyaml.LoadState(writeState(t, body), fakeSecrets{"prod.K": "x", "prod.state.K": "x"}, templating.Host{Name: "prod"})
			if err == nil || !strings.Contains(err.Error(), "secrets are only allowed in env values (other fields are shown in plan and commands)") {
				t.Fatalf("%s: expected refusal, got %v", body, err)
			}
		}
		_, err := loadBlock(t, blockState("Header set X "+ref+"\n"), mapSecrets{"prod.K": "x", "prod.f.K": "x"}, templating.Host{Name: "prod"})
		if err == nil || !strings.Contains(err.Error(), "a secret can only be the whole value of a SetEnv line") {
			t.Fatalf("%s in a block: got %v", ref, err)
		}
	}
}

func TestCheckStateAcceptsShortSecretsAndCatchesSyntaxErrors(t *testing.T) {
	ok := shortSecretState(`{{ projectSecret "A" }} {{ hostSecret "B" }}`)
	if err := nxyaml.CheckState(writeTree(t, ok)); err != nil {
		t.Fatalf("CheckState: %v", err)
	}
	bad := writeState(t, "env_files:\n  - path: /srv/.env\n    set:\n      A: '{{ hostSecret \"A\" }'\n")
	if err := nxyaml.CheckState(bad); err == nil {
		t.Fatal("CheckState accepted a syntax error")
	}
}
