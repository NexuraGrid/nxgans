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
	docsParents = "stat -c '%U:%G:%a:%n' -- '/' '/home' '/home/inre' '/home/inre/Documentos'"
	inreParents = "root:root:755:/\nroot:root:755:/home\ninre:inre:750:/home/inre\ninre:inre:755:/home/inre/Documentos\n"
	docsEnv     = `p='/home/inre/Documentos/.env'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p" && sha256sum < "$p"; else exit 3; fi`
	inreGroups  = "id -Gn -- 'inre'"
)

var (
	inspectDocsEnv = "runuser -u 'inre' -- sh -c " + shq(docsEnv)
	docsTpl        = modules.Template{Path: "/home/inre/Documentos/.env", Content: []byte("API_TOKEN=s3cret\n"), Source: "app.env.tmpl"}
)

func inreHost(parents string, inspect ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(docsParents, ports.Output{Stdout: parents}).On(inspectDocsEnv, inspect).
		On(inreGroups, ports.Output{Stdout: "inre adm sudo\n"})
}

func TestTemplateInAUsersFolderIsWrittenAsThatUser(t *testing.T) {
	fake := inreHost(inreParents, ports.Output{ExitCode: 3})

	changes, err := docsTpl.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if c.Summary != "create from template app.env.tmpl (17 bytes)" || len(c.Commands) != 0 {
		t.Fatalf("change %+v", c)
	}
	if want := []upload{{"/home/inre/Documentos/.env", 0o600, "inre"}}; !reflect.DeepEqual(uploads(c), want) {
		t.Fatalf("uploads %+v", uploads(c))
	}
	if string(c.Uploads[0].Content) != "API_TOKEN=s3cret\n" {
		t.Fatalf("content %q", c.Uploads[0].Content)
	}
}

func TestTemplateInAUsersFolderSetsGroupAndModeAsThatUser(t *testing.T) {
	tp := docsTpl
	tp.Group, tp.Mode = "adm", "0640"
	fake := inreHost(inreParents, ports.Output{Stdout: "81a4:inre:inre:600\n" + sum(tp.Content) + "  -\n"})

	changes, err := tp.Plan(context.Background(), fake)

	want := []string{"runuser -u 'inre' -- chgrp -h 'adm' -- '/home/inre/Documentos/.env'", "runuser -u 'inre' -- chmod 0640 -- '/home/inre/Documentos/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %q err=%v", commands(changes), err)
	}
}

func TestTemplateInAUsersFolderInDesiredState(t *testing.T) {
	fake := inreHost(inreParents, ports.Output{Stdout: "81a4:inre:inre:600\n" + sum(docsTpl.Content) + "  -\n"})
	if changes, err := docsTpl.Plan(context.Background(), fake); err != nil || len(changes) != 0 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestTemplateInAUsersFolderErrors(t *testing.T) {
	ctx := context.Background()
	other := docsTpl
	other.Owner = "root"
	if _, err := other.Plan(ctx, inreHost(inreParents, ports.Output{ExitCode: 3})); err == nil || err.Error() != "template[/home/inre/Documentos/.env]: owner must be empty or inre (templates in a folder owned by inre are written as that user)" {
		t.Fatalf("owner: err=%v", err)
	}
	group := docsTpl
	group.Group = "www-data"
	if _, err := group.Plan(ctx, inreHost(inreParents, ports.Output{ExitCode: 3})); err == nil || err.Error() != "template[/home/inre/Documentos/.env]: inre is not in group www-data (templates in a folder owned by inre are written as that user, who can only give them its own groups)" {
		t.Fatalf("group: err=%v", err)
	}
	rootFile := inreHost(inreParents, ports.Output{Stdout: "81a4:root:root:600\n" + sum([]byte("x")) + "  -\n"})
	if _, err := docsTpl.Plan(ctx, rootFile); err == nil || err.Error() != "template[/home/inre/Documentos/.env]: owned by root, not inre (templates in a folder owned by inre are written as that user; fix it with chown inre /home/inre/Documentos/.env)" {
		t.Fatalf("root-owned file: err=%v", err)
	}
	link := inreHost(inreParents, ports.Output{Stdout: "a1ff:inre:inre:777\n"})
	if _, err := docsTpl.Plan(ctx, link); err == nil || err.Error() != "template[/home/inre/Documentos/.env]: refusing to overwrite a symbolic link" {
		t.Fatalf("symlink: err=%v", err)
	}
}

// The rules that protect root-owned writes still hold below a user's folder.
func TestUserOwnedParentsStillRefused(t *testing.T) {
	ctx := context.Background()
	cases := map[string]string{
		"root:root:755:/\nroot:root:755:/home\ninre:inre:750:/home/inre\nbob:bob:755:/home/inre/Documentos\n":   "template[/home/inre/Documentos/.env]: refusing: parent directories belong to two users (inre owns /home/inre, bob owns /home/inre/Documentos); below a user's folder nxgans writes only as that user, so every parent must be owned by root or by one user",
		"root:root:755:/\nroot:root:755:/home\ninre:inre:770:/home/inre\ninre:inre:755:/home/inre/Documentos\n": "template[/home/inre/Documentos/.env]: refusing: parent directory /home/inre is writable by group inre",
		"root:root:755:/\nroot:root:777:/home\ninre:inre:750:/home/inre\ninre:inre:755:/home/inre/Documentos\n": "template[/home/inre/Documentos/.env]: refusing: parent directory /home is writable by everyone",
	}
	for parents, want := range cases {
		_, err := docsTpl.Plan(ctx, inreHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{ExitCode: 1}))
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("parents:\n%s\nerr=%v\nwant prefix %s", parents, err, want)
		}
	}
}

func TestFilesInAUsersFolderRunAsThatUser(t *testing.T) {
	ctx := context.Background()
	dirQuery := `p='/home/inre/Documentos'; if [ -e "$p" ] || [ -L "$p" ]; then stat -c '%f:%U:%G:%a' -- "$p"; else exit 4; fi`
	existing := `for d in '/' '/home' '/home/inre'; do if [ -e "$d" ] || [ -L "$d" ]; then stat -c '%U:%G:%a:%n' -- "$d" || exit 1; fi; done`
	parents := ports.Output{Stdout: "root:root:755:/\nroot:root:755:/home\ninre:inre:750:/home/inre\n"}

	missing := porttest.NewFake().On(dirQuery, ports.Output{ExitCode: 4}).On(existing, parents).On(inreGroups, ports.Output{Stdout: "inre adm\n"})
	changes, err := modules.File{Path: "/home/inre/Documentos", State: "directory", Group: "adm", Mode: "0750"}.Plan(ctx, missing)
	want := []string{"runuser -u 'inre' -- mkdir -p -m 0750 -- '/home/inre/Documentos'", "runuser -u 'inre' -- chgrp -h 'adm' -- '/home/inre/Documentos'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("create: got %q err=%v", commands(changes), err)
	}

	present := porttest.NewFake().On(dirQuery, ports.Output{Stdout: "41ed:inre:inre:755\n"}).On(existing, parents)
	changes, err = modules.File{Path: "/home/inre/Documentos", State: "directory", Mode: "0700"}.Plan(ctx, present)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"runuser -u 'inre' -- chmod 0700 -- '/home/inre/Documentos'"}) {
		t.Fatalf("mode: got %q err=%v", commands(changes), err)
	}

	envStat := "stat -c '%f:%U:%G:%a' -- '/home/inre/Documentos/.env'"
	file := porttest.NewFake().On(envStat, ports.Output{Stdout: "81a4:inre:inre:644\n"}).On(docsParents, ports.Output{Stdout: inreParents})
	changes, err = modules.File{Path: "/home/inre/Documentos/.env", Mode: "0600"}.Plan(ctx, file)
	if err != nil || !reflect.DeepEqual(commands(changes), []string{"runuser -u 'inre' -- chmod 0600 -- '/home/inre/Documentos/.env'"}) {
		t.Fatalf("file mode: got %q err=%v", commands(changes), err)
	}
}

func TestFilesInAUsersFolderErrors(t *testing.T) {
	ctx := context.Background()
	envStat := "stat -c '%f:%U:%G:%a' -- '/home/inre/Documentos/.env'"
	host := func(stat string) *porttest.FakeTransport {
		return porttest.NewFake().On(envStat, ports.Output{Stdout: stat}).On(docsParents, ports.Output{Stdout: inreParents}).
			On(inreGroups, ports.Output{Stdout: "inre adm\n"})
	}
	cases := []struct {
		file modules.File
		stat string
		want string
	}{
		{modules.File{Path: "/home/inre/Documentos/.env", Owner: "root"}, "81a4:inre:inre:644\n",
			"file[/home/inre/Documentos/.env]: owner must be empty or inre (files in a folder owned by inre are managed as that user)"},
		{modules.File{Path: "/home/inre/Documentos/.env", Group: "www-data"}, "81a4:inre:inre:644\n",
			"file[/home/inre/Documentos/.env]: inre is not in group www-data (files in a folder owned by inre are managed as that user, who can only give them its own groups)"},
		{modules.File{Path: "/home/inre/Documentos/.env", Mode: "0600"}, "81a4:root:root:644\n",
			"file[/home/inre/Documentos/.env]: owned by root, not inre (files in a folder owned by inre are managed as that user; fix it with chown inre /home/inre/Documentos/.env)"},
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

// privateGroupCheck succeeds when group inre has no members, is inre's own
// primary group, and is no other account's primary group.
const privateGroupCheck = `g=$(getent group 'inre') || exit 1; [ -z "$(printf '%s' "$g" | cut -d: -f4)" ] || exit 1; gid=$(printf '%s' "$g" | cut -d: -f3); [ "$(id -g -- 'inre')" = "$gid" ] || exit 1; [ -z "$(getent passwd | cut -d: -f1,4 | grep -x -e ".*:$gid" | grep -Fxv -e 'inre:'"$gid")" ]`

// On Ubuntu an SSH login has umask 0002, so a folder the user makes in its home
// is 775 with its own private group: that group is the user alone.
func TestTemplateInAUsersFolderAcceptsItsPrivateGroup(t *testing.T) {
	parents := "root:root:755:/\nroot:root:755:/home\ninre:inre:750:/home/inre\ninre:inre:775:/home/inre/Documentos\n"

	private := inreHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{})
	changes, err := docsTpl.Plan(context.Background(), private)
	if err != nil || len(changes) != 1 || changes[0].Uploads[0].User != "inre" {
		t.Fatalf("private group: got %+v err=%v", changes, err)
	}

	shared := inreHost(parents, ports.Output{ExitCode: 3}).On(privateGroupCheck, ports.Output{ExitCode: 1})
	_, err = docsTpl.Plan(context.Background(), shared)
	if err == nil || !strings.Contains(err.Error(), "refusing: parent directory /home/inre/Documentos is writable by group inre") || !strings.Contains(err.Error(), "group inre has other members") {
		t.Fatalf("shared group: err=%v", err)
	}
}
