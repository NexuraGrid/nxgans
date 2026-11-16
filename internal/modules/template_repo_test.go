package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

const (
	shopTree = `p='/srv/shop'; if [ -L "$p" ]; then exit 5; fi; if [ ! -d "$p" ]; then exit 4; fi`
	shopEnv  = `p='/srv/shop/.env'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
)

var (
	inspectShopEnv = "runuser -u 'deploy' -- sh -c " + shq(shopEnv)
	lsShopEnv      = "runuser -u 'deploy' -- git -C '/srv/shop' ls-files -- ':(literal).env'"
	shopGroups     = "id -Gn -- 'deploy'"
	shopTpl        = modules.Template{Path: "/srv/shop/.env", Group: "www-data", Mode: "0640", Content: []byte("DB_PASSWORD=s3cret\n"), Source: "shop.env.tmpl", Repo: "/srv/shop", RepoOwner: "deploy"}
)

func shopTplHost(inspect ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(shopParents, safeParent).On(shopTree, ports.Output{}).On(inspectShopEnv, inspect).
		On(lsShopEnv, ports.Output{}).On(shopGroups, ports.Output{Stdout: "deploy www-data\n"})
}

func TestTemplateInRepoIsWrittenAsTheRepoOwner(t *testing.T) {
	changes, err := shopTpl.Plan(context.Background(), shopTplHost(ports.Output{ExitCode: 3}))

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if len(c.Uploads) != 1 || c.Uploads[0].User != "deploy" || c.Uploads[0].Path != "/srv/shop/.env" || c.Uploads[0].Mode != 0o640 {
		t.Fatalf("unexpected upload %+v", c.Uploads)
	}
	if want := []string{"runuser -u 'deploy' -- chgrp -h 'www-data' -- '/srv/shop/.env'"}; !reflect.DeepEqual(c.Commands, want) {
		t.Fatalf("got %q", c.Commands)
	}
	if strings.Contains(c.Summary, "s3cret") || !strings.Contains(c.Summary, "shop.env.tmpl") {
		t.Fatalf("summary %q", c.Summary)
	}
}

func TestTemplateInRepoNotClonedYetIsCreated(t *testing.T) {
	fake := porttest.NewFake().On(shopParents, safeParent).On(shopTree, ports.Output{ExitCode: 4})

	changes, err := shopTpl.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 || changes[0].Uploads[0].User != "deploy" {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestTemplateInRepoSameContentFixesModeAsOwner(t *testing.T) {
	fake := shopTplHost(ports.Output{Stdout: "81a4:deploy:www-data:600\n" + sum(shopTpl.Content) + "  -\n"})

	changes, err := shopTpl.Plan(context.Background(), fake)

	want := []string{"runuser -u 'deploy' -- chmod 0640 -- '/srv/shop/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) || len(changes[0].Uploads) != 0 {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestTemplateInRepoInDesiredStateHasNoChanges(t *testing.T) {
	fake := shopTplHost(ports.Output{Stdout: "81a4:deploy:www-data:640\n" + sum(shopTpl.Content) + "  -\n"})
	changes, err := shopTpl.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %q err=%v", commands(changes), err)
	}
}

func TestTemplateInRepoErrors(t *testing.T) {
	cases := []struct {
		name string
		tpl  func(modules.Template) modules.Template
		host *porttest.FakeTransport
		want string
	}{
		{"other owner", func(t modules.Template) modules.Template { t.Owner = "root"; return t }, shopTplHost(ports.Output{ExitCode: 3}), "owner must be empty or deploy"},
		{"inside .git", func(t modules.Template) modules.Template { t.Path = "/srv/shop/.git/hooks/post-checkout"; return t }, shopTplHost(ports.Output{ExitCode: 3}), "inside .git"},
		{"file of another user", nil, shopTplHost(ports.Output{Stdout: "81a4:root:root:600\n" + sum(nil) + "  -\n"}), "owned by root, not deploy"},
		{"symlink", nil, shopTplHost(ports.Output{Stdout: "a1ff:deploy:deploy:777\n"}), "symbolic link"},
		{"repo is a symlink", nil, porttest.NewFake().On(shopParents, safeParent).On(shopTree, ports.Output{ExitCode: 5}), "symbolic link"},
		{"tracked by the repo", nil, shopTplHost(ports.Output{ExitCode: 3}).On(lsShopEnv, ports.Output{Stdout: ".env\n"}), ".env is tracked by repo /srv/shop"},
		{"group of another user", nil, shopTplHost(ports.Output{ExitCode: 3}).On(shopGroups, ports.Output{Stdout: "deploy\n"}), "deploy is not in group www-data"},
		{"unsafe parents above the repo", nil, porttest.NewFake().On(shopParents, ports.Output{Stdout: "root:root:755:/\njuan:juan:755:/srv\n"}), "writable by user juan"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tpl := shopTpl
			if c.tpl != nil {
				tpl = c.tpl(tpl)
			}
			if _, err := tpl.Plan(context.Background(), c.host); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("expected %q, got %v", c.want, err)
			}
		})
	}
}

func TestTemplateInRepoFixesGroupAndMode(t *testing.T) {
	fake := shopTplHost(ports.Output{Stdout: "81a4:deploy:deploy:600\n" + sum(shopTpl.Content) + "  -\n"})

	changes, err := shopTpl.Plan(context.Background(), fake)

	want := []string{"runuser -u 'deploy' -- chgrp -h 'www-data' -- '/srv/shop/.env'", "runuser -u 'deploy' -- chmod 0640 -- '/srv/shop/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}
