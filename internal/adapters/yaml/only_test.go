package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func onlyState(prefix string) string {
	return `
env_files:
  - path: ` + prefix + `.env
    set: {APP_ENV: production, MAIL_PORT: '587'}
    ignore: [DEBUG]
    only: {MAIL_PORT: [prod]}
  - path: ` + prefix + `api.env
    set: {MAIL_PORT: '587'}
    only: {MAIL_PORT: [prod]}
blocks:
  - path: ` + prefix + `.htaccess
    name: cache
    content: "x\n"
    ignore: [Options -Indexes]
  - path: ` + prefix + `.htaccess
    name: adopted
    content: "RewriteEngine On\n"
    position: in-place
    only: [prod, staging]
    ignore: [SetEnv APP_MODE]
`
}

func edits(res []ports.Resource) (envs []modules.EnvFile, blocks []modules.Block) {
	for _, r := range res {
		switch x := r.(type) {
		case modules.EnvFile:
			envs = append(envs, x)
		case modules.Block:
			blocks = append(blocks, x)
		}
	}
	return envs, blocks
}

var onlyHosts = map[string]struct {
	prefix string
	os     string
}{
	"linux":   {"/srv/shop/", ""},
	"windows": {`C:\shop\`, nxyaml.OSWindows},
}

func TestLoadStateOnlyKeepsTheVariablesAndBlocksOfTheListedHosts(t *testing.T) {
	for name, tc := range onlyHosts {
		t.Run(name, func(t *testing.T) {
			res, err := nxyaml.LoadState(write(t, onlyState(tc.prefix)), nil, templating.Host{Name: "prod", OS: tc.os})
			if err != nil {
				t.Fatal(err)
			}
			envs, blocks := edits(res)
			if len(envs) != 2 || len(envs[0].Set) != 2 || strings.Join(envs[0].Ignore, ",") != "DEBUG" || len(envs[1].Set) != 1 {
				t.Fatalf("a listed host keeps every variable: %+v", envs)
			}
			if len(blocks) != 2 || blocks[0].InPlace || !blocks[1].InPlace || blocks[1].Top {
				t.Fatalf("a listed host keeps the block, in place: %+v", blocks)
			}
			// The in-place block's lines count as managed for the file's note.
			if strings.Join(blocks[0].Ignore, ",") != "Options -Indexes,SetEnv APP_MODE,RewriteEngine On" {
				t.Fatalf("ignore of the file = %q", blocks[0].Ignore)
			}
		})
	}
}

func TestLoadStateOnlyLeavesThemOutOnOtherHosts(t *testing.T) {
	for name, tc := range onlyHosts {
		t.Run(name, func(t *testing.T) {
			res, err := nxyaml.LoadState(write(t, onlyState(tc.prefix)), nil, templating.Host{Name: "dev", OS: tc.os})
			if err != nil {
				t.Fatal(err)
			}
			envs, blocks := edits(res)
			// The second entry sets nothing on dev: it is left out.
			if len(envs) != 1 || len(envs[0].Set) != 1 || envs[0].Set["APP_ENV"] != "production" {
				t.Fatalf("set on another host = %+v", envs)
			}
			if strings.Join(envs[0].Ignore, ",") != "DEBUG,MAIL_PORT" {
				t.Fatalf("a variable for other hosts is ignored, so it is not reported: %q", envs[0].Ignore)
			}
			if len(blocks) != 1 || blocks[0].Name != "cache" || !blocks[0].Report {
				t.Fatalf("blocks on another host = %+v", blocks)
			}
			if strings.Join(blocks[0].Ignore, ",") != "Options -Indexes,SetEnv APP_MODE" {
				t.Fatalf("the ignore list of a block left out still counts: %q", blocks[0].Ignore)
			}
		})
	}
}

func TestLoadStateOnlyErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		entry, want string
	}{
		"a variable not in set": {"env_files:\n  - path: /a/.env\n    set: {A: '1'}\n    only: {MAIL_PORT: [prod]}\n",
			"env_files /a/.env: only MAIL_PORT is not in set"},
		"a variable without hosts": {"env_files:\n  - path: /a/.env\n    set: {A: '1'}\n    only: {A: []}\n",
			"env_files /a/.env: only A has no hosts"},
		"an empty host of a variable": {"env_files:\n  - path: /a/.env\n    set: {A: '1'}\n    only: {A: [prod, '']}\n",
			"env_files /a/.env: only A has an empty host name"},
		"a block without hosts": {"blocks:\n  - path: /a/.htaccess\n    name: x\n    content: \"y\\n\"\n    only: []\n",
			"blocks /a/.htaccess: only has no hosts"},
		"an empty host of a block": {"blocks:\n  - path: /a/.htaccess\n    name: x\n    content: \"y\\n\"\n    only: ['']\n",
			"blocks /a/.htaccess: only has an empty host name"},
		"an unknown position": {"blocks:\n  - path: /a/.htaccess\n    name: x\n    content: \"y\\n\"\n    position: middle\n",
			`blocks /a/.htaccess: position must be top, bottom or in-place, got "middle"`},
	} {
		t.Run(name, func(t *testing.T) {
			p := write(t, tc.entry)
			if err := nxyaml.CheckState(p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckState err = %v, want %q", err, tc.want)
			}
			for _, os := range []string{"", nxyaml.OSWindows} {
				body := tc.entry
				if os != "" {
					body = strings.ReplaceAll(body, "/a/", `C:\a\`)
				}
				_, err := nxyaml.LoadState(write(t, body), nil, templating.Host{Name: "prod", OS: os})
				want := tc.want
				if os != "" {
					want = strings.ReplaceAll(want, "/a/", `C:\a\`)
				}
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("LoadState (%q) err = %v, want %q", os, err, want)
				}
			}
		})
	}
}

func TestLoadStateWithoutOnlyKeepsEveryEntry(t *testing.T) {
	body := "env_files:\n  - path: /a/.env\n    set: {A: '1'}\nblocks:\n  - path: /a/.htaccess\n    name: x\n    content: \"y\\n\"\n    position: top\n"
	res, err := nxyaml.LoadState(write(t, body), nil, templating.Host{Name: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	envs, blocks := edits(res)
	if len(envs) != 1 || envs[0].Set["A"] != "1" || len(envs[0].Ignore) != 0 || len(blocks) != 1 || !blocks[0].Top || blocks[0].InPlace {
		t.Fatalf("envs=%+v blocks=%+v", envs, blocks)
	}
}

func TestLoadStateOnlyDoesNotRenderWhatOtherHostsGet(t *testing.T) {
	state := "env_files:\n  - path: /srv/app/.env\n    set:\n      A: '1'\n      DB_PASS: '{{ secret (printf \"%s.DB_PASS\" .Host.Name) }}'\n    only: {DB_PASS: [prod]}\n" +
		"blocks:\n  - path: /srv/app/.htaccess\n    name: cache\n    content: \"ExpiresActive On\\n\"\n" +
		"  - path: /srv/app/.htaccess\n    name: adopted\n    only: [prod]\n    ignore: [Options -Indexes]\n    content: |\n      SetEnv APP_MODE {{ secret (printf \"%s.APP_MODE\" .Host.Name) }}\n"
	p := write(t, state)
	secrets := fakeSecrets{"prod.DB_PASS": "x", "prod.APP_MODE": "live"}

	// staging has neither secret: what only prod gets is not rendered there.
	res, err := nxyaml.LoadState(p, secrets, templating.Host{Name: "staging"})
	if err != nil || len(res) != 2 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if e := res[0].(modules.EnvFile); len(e.Set) != 1 || e.Set["A"] != "1" {
		t.Fatalf("env = %+v", e)
	}
	if b := res[1].(modules.Block); b.Name != "cache" || strings.Join(b.Ignore, "|") != "Options -Indexes" {
		t.Fatalf("block = %+v", b)
	}
	res, err = nxyaml.LoadState(p, secrets, templating.Host{Name: "prod"})
	if err != nil || res[0].(modules.EnvFile).Set["DB_PASS"] != "x" || res[2].(modules.Block).Content != "SetEnv APP_MODE live\n" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	// Syntax is still checked for every host.
	bad := write(t, strings.Replace(state, "{{ secret (printf \"%s.DB_PASS\" .Host.Name) }}", "{{ secret", 1))
	if err := nxyaml.CheckState(bad); err == nil {
		t.Fatal("CheckState accepted a broken template")
	}
}
