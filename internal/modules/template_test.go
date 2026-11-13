package modules_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const inspectEnv = "if [ -e '/var/www/app/.env' ]; then stat -c '%f' -- '/var/www/app/.env' && sha256sum < '/var/www/app/.env'; else exit 3; fi"

var envTpl = modules.Template{Path: "/var/www/app/.env", Owner: "root", Group: "www-data", Mode: "0640", Content: []byte("DB_PASSWORD=s3cret\n"), Source: "app.env.tmpl"}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func tplHost(inspect ports.Output) *porttest.FakeTransport {
	return porttest.NewFake().On(statParents, ports.Output{Stdout: safeParents}).On(inspectEnv, inspect)
}

func TestTemplateMissingFileIsUploadedThenOwned(t *testing.T) {
	changes, err := envTpl.Plan(context.Background(), tplHost(ports.Output{ExitCode: 3}))

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	if len(c.Uploads) != 1 || c.Uploads[0].Path != "/var/www/app/.env" || c.Uploads[0].Mode != 0o640 || string(c.Uploads[0].Content) != "DB_PASSWORD=s3cret\n" {
		t.Fatalf("unexpected upload %+v", c.Uploads)
	}
	if !reflect.DeepEqual(c.Commands, []string{"chown -h 'root':'www-data' -- '/var/www/app/.env'"}) {
		t.Fatalf("got %v", c.Commands)
	}
	if strings.Contains(c.Summary+strings.Join(c.Commands, ""), "s3cret") || !strings.Contains(c.Summary, "app.env.tmpl") {
		t.Fatalf("summary %q", c.Summary)
	}
}

func TestTemplateChangedContentIsReuploaded(t *testing.T) {
	changes, _ := envTpl.Plan(context.Background(), tplHost(ports.Output{Stdout: "81a4\n" + sum([]byte("old")) + "  -\n"}))
	if len(changes) != 1 || len(changes[0].Uploads) != 1 || !strings.Contains(changes[0].Summary, "update") {
		t.Fatalf("got %+v", changes)
	}
}

func TestTemplateSameContentOnlyFixesPermissions(t *testing.T) {
	fake := tplHost(ports.Output{Stdout: "81a4\n" + sum(envTpl.Content) + "  -\n"}).
		On(statEnv, ports.Output{Stdout: "81a4:root:root:644\n"})

	changes, err := envTpl.Plan(context.Background(), fake)

	want := []string{"chgrp -h 'www-data' -- '/var/www/app/.env'", "chmod 0640 -- '/var/www/app/.env'"}
	if err != nil || !reflect.DeepEqual(commands(changes), want) || len(changes[0].Uploads) != 0 {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestTemplateInDesiredStateHasNoChanges(t *testing.T) {
	fake := tplHost(ports.Output{Stdout: "81a4\n" + sum(envTpl.Content) + "  -\n"}).
		On(statEnv, ports.Output{Stdout: "81a4:root:www-data:640\n"})
	changes, err := envTpl.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestTemplateDefaultsToRootOwned0600(t *testing.T) {
	tpl := modules.Template{Path: "/var/www/app/.env", Content: []byte("x")}
	changes, _ := tpl.Plan(context.Background(), tplHost(ports.Output{ExitCode: 3}))
	if changes[0].Uploads[0].Mode != 0o600 || len(changes[0].Commands) != 0 {
		t.Fatalf("got %+v", changes[0])
	}
}

func TestTemplateRefusesSymlinkAndUnsafeParents(t *testing.T) {
	link := tplHost(ports.Output{Stdout: "a1ff\n"})
	if _, err := envTpl.Plan(context.Background(), link); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected symlink refusal, got %v", err)
	}
	unsafe := porttest.NewFake().On(statParents, ports.Output{Stdout: "root:root:755:/\nroot:root:755:/var\nroot:root:755:/var/www\njuan:juan:755:/var/www/app\n"})
	if _, err := envTpl.Plan(context.Background(), unsafe); err == nil || !strings.Contains(err.Error(), "writable by user juan") {
		t.Fatalf("expected parent refusal, got %v", err)
	}
}

const inspectEnvStdin = "if [ -e '/var/www/app/.env' ]; then stat -c '%f' -- '/var/www/app/.env' && sha256sum < '/var/www/app/.env'; else exit 3; fi"

func TestTemplateOverwritesExistingEmptyFile(t *testing.T) {
	fake := porttest.NewFake().On(statParents, ports.Output{Stdout: safeParents}).
		On(inspectEnvStdin, ports.Output{Stdout: "81a4\n" + sum(nil) + "  -\n"})
	changes, err := envTpl.Plan(context.Background(), fake)
	if err != nil || len(changes) != 1 || len(changes[0].Uploads) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
}

func TestTemplateReappliesModeAfterChownSoSetgidSurvives(t *testing.T) {
	tpl := envTpl
	tpl.Mode = "2750"
	fake := porttest.NewFake().On(statParents, ports.Output{Stdout: safeParents}).On(inspectEnvStdin, ports.Output{ExitCode: 3})
	changes, _ := tpl.Plan(context.Background(), fake)
	want := []string{"chown -h 'root':'www-data' -- '/var/www/app/.env'", "chmod 2750 -- '/var/www/app/.env'"}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestTemplateRefusesDirectory(t *testing.T) {
	dir := tplHost(ports.Output{Stdout: "41ed\n"})
	if _, err := envTpl.Plan(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "refusing to overwrite a directory") {
		t.Fatalf("expected directory refusal, got %v", err)
	}
}
