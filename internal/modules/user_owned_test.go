package modules_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const (
	docsParents  = "stat -c '%U:%G:%a:%n' -- '/' '/home' '/home/lucia' '/home/lucia/Documentos'"
	luciaParents = "root:root:755:/\nroot:root:755:/home\nlucia:lucia:750:/home/lucia\nlucia:lucia:755:/home/lucia/Documentos\n"
	docsEnv      = `p='/home/lucia/Documentos/.env'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
	luciaGroups  = "id -Gn -- 'lucia'"
)

var (
	inspectDocsEnv = "runuser -u 'lucia' -- sh -c " + shq(docsEnv)
	docsTpl        = modules.Template{Path: "/home/lucia/Documentos/.env", Content: []byte("API_TOKEN=s3cret\n"), Source: "app.env.tmpl"}
)

func luciaHost(parents string, inspect ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(docsParents, ports.Output{Stdout: parents}).On(inspectDocsEnv, inspect).
		On(luciaGroups, ports.Output{Stdout: "lucia adm sudo\n"})
}

func TestTemplateInAUsersFolderIsWrittenAsThatUser(t *testing.T) {
	fake := luciaHost(luciaParents, ports.Output{ExitCode: 3})

	changes, err := docsTpl.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if c.Summary != "create from template app.env.tmpl (17 bytes)" || len(c.Commands) != 0 {
		t.Fatalf("change %+v", c)
	}
	if want := []upload{{"/home/lucia/Documentos/.env", 0o600, "lucia"}}; !reflect.DeepEqual(uploads(c), want) {
		t.Fatalf("uploads %+v", uploads(c))
	}
	if string(c.Uploads[0].Content) != "API_TOKEN=s3cret\n" {
		t.Fatalf("content %q", c.Uploads[0].Content)
	}
}

func TestTemplateInAUsersFolderSetsGroupAndModeAsThatUser(t *testing.T) {
	tp := docsTpl
	tp.Group, tp.Mode = "adm", "0640"
	fake := luciaHost(luciaParents, ports.Output{Stdout: "81a4:lucia:lucia:600\n" + sum(tp.Content) + "  -\n"})

	changes, err := tp.Plan(context.Background(), fake)

	want := []string{"runuser -u 'lucia' -- chgrp -h 'adm' -- '/home/lucia/Documentos/.env'", "runuser -u 'lucia' -- chmod 0640 -- '/home/lucia/Documentos/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestTemplateInAUsersFolderInDesiredState(t *testing.T) {
	fake := luciaHost(luciaParents, ports.Output{Stdout: "81a4:lucia:lucia:600\n" + sum(docsTpl.Content) + "  -\n"})
	if changes, err := docsTpl.Plan(context.Background(), fake); err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestTemplateInAUsersFolderErrors(t *testing.T) {
	ctx := context.Background()
	other := docsTpl
	other.Owner = "root"
	if _, err := other.Plan(ctx, luciaHost(luciaParents, ports.Output{ExitCode: 3})); err == nil || err.Error() != "template[/home/lucia/Documentos/.env]: owner must be empty or lucia (templates in a folder owned by lucia are written as that user)" {
		t.Fatalf("owner: err=%v", err)
	}
	group := docsTpl
	group.Group = "www-data"
	if _, err := group.Plan(ctx, luciaHost(luciaParents, ports.Output{ExitCode: 3})); err == nil || err.Error() != "template[/home/lucia/Documentos/.env]: lucia is not in group www-data (templates in a folder owned by lucia are written as that user, who can only give them its own groups)" {
		t.Fatalf("group: err=%v", err)
	}
	rootFile := luciaHost(luciaParents, ports.Output{Stdout: "81a4:root:root:600\n" + sum([]byte("x")) + "  -\n"})
	if _, err := docsTpl.Plan(ctx, rootFile); err == nil || err.Error() != "template[/home/lucia/Documentos/.env]: owned by root, not lucia (templates in a folder owned by lucia are written as that user; fix it with chown lucia /home/lucia/Documentos/.env)" {
		t.Fatalf("root-owned file: err=%v", err)
	}
	link := luciaHost(luciaParents, ports.Output{Stdout: "a1ff:lucia:lucia:777\n"})
	if _, err := docsTpl.Plan(ctx, link); err == nil || err.Error() != "template[/home/lucia/Documentos/.env]: refusing to overwrite a symbolic link" {
		t.Fatalf("symlink: err=%v", err)
	}
}

// The rules that protect root-owned writes still hold below a user's folder.
func TestUserOwnedParentsStillRefused(t *testing.T) {
	ctx := context.Background()
	cases := map[string]string{
		"root:root:755:/\nroot:root:755:/home\nlucia:lucia:750:/home/lucia\nbob:bob:755:/home/lucia/Documentos\n":     "template[/home/lucia/Documentos/.env]: refusing: parent directories belong to two users (lucia owns /home/lucia, bob owns /home/lucia/Documentos); below a user's folder nxgans writes only as that user, so every parent must be owned by root or by one user",
		"root:root:755:/\nroot:root:755:/home\nlucia:lucia:770:/home/lucia\nlucia:lucia:755:/home/lucia/Documentos\n": "template[/home/lucia/Documentos/.env]: refusing: parent directory /home/lucia is writable by group lucia",
		"root:root:755:/\nroot:root:777:/home\nlucia:lucia:750:/home/lucia\nlucia:lucia:755:/home/lucia/Documentos\n": "template[/home/lucia/Documentos/.env]: refusing: parent directory /home is writable by everyone",
	}
	for parents, want := range cases {
		_, err := docsTpl.Plan(ctx, luciaHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{ExitCode: 1}))
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("parents:\n%s\nerr=%v\nwant prefix %s", parents, err, want)
		}
	}
}

func TestFilesInAUsersFolderRunAsThatUser(t *testing.T) {
	ctx := context.Background()
	dirQuery := `p='/home/lucia/Documentos'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`
	existing := `for d in '/' '/home' '/home/lucia'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	parents := ports.Output{Stdout: "root:root:755:/\nroot:root:755:/home\nlucia:lucia:750:/home/lucia\n"}

	missing := porttest.NewFake().On(dirQuery, ports.Output{ExitCode: 4}).On(existing, parents).On(luciaGroups, ports.Output{Stdout: "lucia adm\n"})
	changes, err := modules.File{Path: "/home/lucia/Documentos", State: "directory", Group: "adm", Mode: "0750"}.Plan(ctx, missing)
	want := []string{"runuser -u 'lucia' -- mkdir -p -m 0750 -- '/home/lucia/Documentos'", "runuser -u 'lucia' -- chgrp -h 'adm' -- '/home/lucia/Documentos'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("create: got %q err=%v", commands(changes), err)
	}

	present := porttest.NewFake().On(dirQuery, ports.Output{Stdout: "41ed:lucia:lucia:755\n"}).On(existing, parents)
	changes, err = modules.File{Path: "/home/lucia/Documentos", State: "directory", Mode: "0700"}.Plan(ctx, present)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"runuser -u 'lucia' -- chmod 0700 -- '/home/lucia/Documentos'"}) {
		t.Fatalf("mode: got %q err=%v", commands(changes), err)
	}

	envStat := "stat -c '%f:%U:%G:%a' -- '/home/lucia/Documentos/.env'"
	file := porttest.NewFake().On(envStat, ports.Output{Stdout: "81a4:lucia:lucia:644\n"}).On(docsParents, ports.Output{Stdout: luciaParents})
	changes, err = modules.File{Path: "/home/lucia/Documentos/.env", Mode: "0600"}.Plan(ctx, file)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"runuser -u 'lucia' -- chmod 0600 -- '/home/lucia/Documentos/.env'"}) {
		t.Fatalf("file mode: got %q err=%v", commands(changes), err)
	}
}

func TestFilesInAUsersFolderErrors(t *testing.T) {
	ctx := context.Background()
	envStat := "stat -c '%f:%U:%G:%a' -- '/home/lucia/Documentos/.env'"
	host := func(stat string) *porttest.FakeTransport {
		return porttest.NewFake().On(envStat, ports.Output{Stdout: stat}).On(docsParents, ports.Output{Stdout: luciaParents}).
			On(luciaGroups, ports.Output{Stdout: "lucia adm\n"})
	}
	cases := []struct {
		file modules.File
		stat string
		want string
	}{
		{modules.File{Path: "/home/lucia/Documentos/.env", Owner: "root"}, "81a4:lucia:lucia:644\n",
			"file[/home/lucia/Documentos/.env]: owner must be empty or lucia (files in a folder owned by lucia are managed as that user)"},
		{modules.File{Path: "/home/lucia/Documentos/.env", Group: "www-data"}, "81a4:lucia:lucia:644\n",
			"file[/home/lucia/Documentos/.env]: lucia is not in group www-data (files in a folder owned by lucia are managed as that user, who can only give them its own groups)"},
		{modules.File{Path: "/home/lucia/Documentos/.env", Mode: "0600"}, "81a4:root:root:644\n",
			"file[/home/lucia/Documentos/.env]: owned by root, not lucia (files in a folder owned by lucia are managed as that user; fix it with chown lucia /home/lucia/Documentos/.env)"},
	}
	for _, c := range cases {
		_, err := c.file.Plan(ctx, host(c.stat))
		if err == nil || err.Error() != c.want {
			t.Errorf("%+v: err=%v\nwant %s", c.file, err, c.want)
		}
	}
}

type upload struct {
	Path string
	Mode uint32
	User string
}

func uploads(c domain.Change) []upload {
	var out []upload
	for _, u := range c.Uploads {
		out = append(out, upload{u.Path, u.Mode, u.User})
	}
	return out
}

// privateGroupCheck succeeds when lucia's primary group is the only group with
// its gid, is named lucia, has no members, and is no other account's primary group.
const privateGroupCheck = `gid=$(id -g -- 'lucia') || exit 1; [ "$(getent group | cut -d: -f1,3,4 | grep -e "^[^:]*:$gid:")" = 'lucia:'"$gid:" ] || exit 1; [ -z "$(getent passwd | cut -d: -f1,4 | grep -x -e ".*:$gid" | grep -Fxv -e 'lucia:'"$gid")" ]`

// On Ubuntu an SSH login has umask 0002, so a folder the user makes in its home
// is 775 with its own private group: that group is the user alone.
func TestTemplateInAUsersFolderAcceptsItsPrivateGroup(t *testing.T) {
	parents := "root:root:755:/\nroot:root:755:/home\nlucia:lucia:750:/home/lucia\nlucia:lucia:775:/home/lucia/Documentos\n"

	private := luciaHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{})
	changes, err := docsTpl.Plan(context.Background(), private)
	if err != nil || len(changes) != 1 || changes[0].Uploads[0].User != "lucia" {
		t.Fatalf("private group: got %+v err=%v", changes, err)
	}

	shared := luciaHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{ExitCode: 1})
	_, err = docsTpl.Plan(context.Background(), shared)
	if err == nil || !strings.Contains(err.Error(), "refusing: parent directory /home/lucia/Documentos is writable by group lucia") || !strings.Contains(err.Error(), "group lucia has other members") {
		t.Fatalf("shared group: err=%v", err)
	}
}
