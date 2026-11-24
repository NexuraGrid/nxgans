package yaml_test

import (
	"strings"
	"testing"

	nxyaml "github.com/NexuraGrid/nxgans/internal/adapters/yaml"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

func ignoreState(prefix string) string {
	return `
env_files:
  - path: ` + prefix + `.env
    set: {A: '1'}
    ignore: [B, C]
blocks:
  - path: ` + prefix + `.htaccess
    name: cache
    content: "x\n"
    ignore: [RewriteEngine On]
  - path: ` + prefix + `.htaccess
    name: other
    content: "y\n"
    ignore: ["Options -Indexes"]
`
}

func TestLoadStatePassesIgnoreAndReportsBlockLinesOncePerFile(t *testing.T) {
	for name, tc := range map[string]struct {
		prefix string
		host   templating.Host
	}{
		"linux":   {"/srv/shop/", templating.Host{}},
		"windows": {`C:\shop\`, templating.Host{OS: nxyaml.OSWindows}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := nxyaml.LoadState(write(t, ignoreState(tc.prefix)), nil, tc.host)
			if err != nil {
				t.Fatal(err)
			}
			var env modules.EnvFile
			var blocks []modules.Block
			for _, r := range res {
				switch x := r.(type) {
				case modules.EnvFile:
					env = x
				case modules.Block:
					blocks = append(blocks, x)
				}
			}
			if strings.Join(env.Ignore, ",") != "B,C" {
				t.Fatalf("env ignore = %q", env.Ignore)
			}
			if len(blocks) != 2 || !blocks[0].Report || blocks[1].Report {
				t.Fatalf("only the first block of a file reports its lines: %+v", blocks)
			}
			if strings.Join(blocks[0].Ignore, ",") != "RewriteEngine On,Options -Indexes" {
				t.Fatalf("the first block gets the ignore lists of every block of its file: %q", blocks[0].Ignore)
			}
		})
	}
}

func TestLoadStateRefusesAVariableBothSetAndIgnored(t *testing.T) {
	body := "env_files:\n  - path: /srv/shop/.env\n    set: {A: '1'}\n    ignore: [A]\n"
	_, err := nxyaml.LoadState(write(t, body), nil, templating.Host{})
	if err == nil || !strings.Contains(err.Error(), "env_files /srv/shop/.env: A is in both set and ignore") {
		t.Fatalf("err = %v", err)
	}
}
