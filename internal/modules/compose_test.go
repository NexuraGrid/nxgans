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

const (
	shopDir      = "'/opt/nxgans/compose/shop'"
	readShopSpec = "if [ -d '/opt/nxgans/compose/shop' ]; then cat -- '/opt/nxgans/compose/shop/.nxgans-spec' 2>/dev/null; exit 0; else exit 3; fi"
	shopCompose  = "docker compose -p 'shop' -f '/opt/nxgans/compose/shop/compose.yaml'"
)

var shop = modules.ComposeStack{
	Name:    "shop",
	Compose: []byte("services:\n  web:\n    image: nginx:1.27\n  db:\n    image: postgres:16\n"),
	Env:     map[string]string{"POSTGRES_PASSWORD": "s3cret"},
}

func TestComposeMissingStackIsUploadedAndStarted(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})

	changes, err := shop.Plan(context.Background(), fake)

	if err != nil || len(changes) != 1 {
		t.Fatalf("got %+v err=%v", changes, err)
	}
	c := changes[0]
	wantCmds := []string{
		up10(shopCompose + " up -d --remove-orphans"),
		"printf '%s' '" + shop.SpecHash() + "' > '/opt/nxgans/compose/shop/.nxgans-spec'",
	}
	if !reflect.DeepEqual(c.Commands, wantCmds) {
		t.Fatalf("got %v", c.Commands)
	}
	if len(c.Uploads) != 2 || c.Uploads[0].Path != "/opt/nxgans/compose/shop/compose.yaml" ||
		c.Uploads[1].Path != "/opt/nxgans/compose/shop/.env" || string(c.Uploads[1].Content) != "POSTGRES_PASSWORD='s3cret'\n" ||
		c.Uploads[1].Mode != 0o600 {
		t.Fatalf("unexpected uploads: %+v", c.Uploads)
	}
	if strings.Contains(c.Summary+strings.Join(c.Commands, " "), "s3cret") {
		t.Fatal("secret leaked")
	}
}

func TestComposeChangedSpecIsReapplied(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "oldhash"})
	changes, _ := shop.Plan(context.Background(), fake)
	if len(changes) != 1 || !strings.Contains(changes[0].Summary, "update") {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeUpToDateAndRunningHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: shop.SpecHash()}).
		On(shopCompose+" config --services", ports.Output{Stdout: "web\ndb\n"}).
		On(shopCompose+" ps --services --status running", ports.Output{Stdout: "db\nweb\n"})
	changes, err := shop.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestComposeStoppedServiceIsStarted(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: shop.SpecHash()}).
		On(shopCompose+" config --services", ports.Output{Stdout: "web\ndb\n"}).
		On(shopCompose+" ps --services --status running", ports.Output{Stdout: "web\n"})

	changes, _ := shop.Plan(context.Background(), fake)

	if !reflect.DeepEqual(commands(changes), []string{up10(shopCompose + " up -d --remove-orphans")}) || !strings.Contains(changes[0].Summary, "db") {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeWithoutEnvRemovesStaleEnvFile(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})
	s := shop
	s.Env = nil
	changes, _ := s.Plan(context.Background(), fake)
	if len(changes[0].Uploads) != 1 || changes[0].Commands[0] != "rm -f -- '/opt/nxgans/compose/shop/.env'" {
		t.Fatalf("got %+v", changes)
	}
}

func TestComposeAbsentIsBroughtDownAndRemoved(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{Stdout: "x"})
	changes, _ := modules.ComposeStack{Name: "shop", State: "absent"}.Plan(context.Background(), fake)
	want := []string{shopCompose + " down --remove-orphans", "rm -rf -- " + shopDir}
	if !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestComposeAbsentAndMissingHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})
	changes, _ := modules.ComposeStack{Name: "shop", State: "absent"}.Plan(context.Background(), fake)
	if len(changes) != 0 {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestComposeRejectsInvalidStack(t *testing.T) {
	bad := []modules.ComposeStack{
		{Name: "Shop", Compose: []byte("services: {}")},
		{Name: "shop"},
		{Name: "shop", Compose: []byte("services: {}"), Env: map[string]string{"A": "x\ny"}},
	}
	for _, s := range bad {
		if _, err := s.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Fatalf("expected validation error for %+v", s)
		}
	}
}

func TestComposeEnvIsSingleQuotedSoComposeKeepsItLiteral(t *testing.T) {
	fake := porttest.NewFake().On(readShopSpec, ports.Output{ExitCode: 3})
	s := shop
	s.Env = map[string]string{"A": "pa$word #x", "B": "it's", "C": `back\slash`, "D": "  spaced  "}

	changes, err := s.Plan(context.Background(), fake)

	want := "A='pa$word #x'\nB='it\\'s'\nC='back\\slash'\nD='  spaced  '\n"
	if err != nil || string(changes[0].Uploads[1].Content) != want {
		t.Fatalf("got %q err=%v, want %q", changes[0].Uploads[1].Content, err, want)
	}
}

func TestComposeRejectsEnvValuesComposeCannotRepresent(t *testing.T) {
	for _, v := range []string{`ends\`, `a\'b`} {
		s := shop
		s.Env = map[string]string{"A": v}
		_, err := s.Plan(context.Background(), porttest.NewFake())
		if err == nil || !strings.Contains(err.Error(), "cannot be written to a compose .env") {
			t.Fatalf("expected %q to be rejected as unrepresentable, got %v", v, err)
		}
	}
}
