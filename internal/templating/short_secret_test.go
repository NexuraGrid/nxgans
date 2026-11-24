package templating_test

import (
	"context"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/templating"
)

func render(t *testing.T, src string, host templating.Host, secrets mapSecrets) (string, error) {
	t.Helper()
	out, err := templating.Render(context.Background(), "t", []byte(src), nil, host, secrets)
	return string(out), err
}

func TestHostSecretIsTheSecretOfTheHostKey(t *testing.T) {
	secrets := mapSecrets{"prod.MAIL_PORT": "587", "prod.shop-b.MAIL_PORT": "2525"}
	host := templating.Host{Name: "prod"}
	for src, want := range map[string]string{
		`{{ hostSecret "MAIL_PORT" }}`:        "587",
		`{{ hostSecret "shop-b.MAIL_PORT" }}`: "2525", // a key may hold dots
	} {
		got, err := render(t, src, host, secrets)
		if err != nil || got != want {
			t.Fatalf("%s: got %q err=%v, want %q", src, got, err, want)
		}
		long := strings.Replace(src, `hostSecret "`, `secret (printf "%s.`, 1)
		long = strings.Replace(long, `" }}`, `" .Host.Name) }}`, 1)
		if same, err := render(t, long, host, secrets); err != nil || same != got {
			t.Fatalf("%s: printf form gives %q err=%v, want %q", long, same, err, got)
		}
	}
}

func TestProjectSecretUsesTheStateFileName(t *testing.T) {
	secrets := mapSecrets{"prod.shop-b.MAIL_PORT": "2525", "prod.shop-b.mail.PORT": "25"}
	host := templating.Host{Name: "prod"}.WithStateFile("states/shop-b.yaml")
	for src, want := range map[string]string{
		`{{ projectSecret "MAIL_PORT" }}`: "2525",
		`{{ projectSecret "mail.PORT" }}`: "25",
	} {
		if got, err := render(t, src, host, secrets); err != nil || got != want {
			t.Fatalf("%s: got %q err=%v, want %q", src, got, err, want)
		}
	}
}

func TestProjectSecretRefusesAStateFileNameThatIsNotAProject(t *testing.T) {
	host := templating.Host{Name: "prod"}.WithStateFile("states/shop b.yaml")
	_, err := render(t, `{{ projectSecret "MAIL_PORT" }}`, host, mapSecrets{"prod.shop b.MAIL_PORT": "x"})
	if err == nil || !strings.Contains(err.Error(), "states/shop b.yaml") || !strings.Contains(err.Error(), "letters, digits, _ and -") {
		t.Fatalf("got %v", err)
	}
	// The file name only matters when projectSecret is used.
	if got, err := render(t, `{{ hostSecret "K" }}`, host, mapSecrets{"prod.K": "v"}); err != nil || got != "v" {
		t.Fatalf("hostSecret: got %q err=%v", got, err)
	}
}

func TestProjectSecretWithoutStateFileFails(t *testing.T) {
	_, err := render(t, `{{ projectSecret "K" }}`, templating.Host{Name: "prod"}, mapSecrets{})
	if err == nil || !strings.Contains(err.Error(), "projectSecret") {
		t.Fatalf("got %v", err)
	}
}

func TestShortSecretsWithoutSecretsFileExplainFlag(t *testing.T) {
	host := templating.Host{Name: "prod"}.WithStateFile("shop.yaml")
	for _, src := range []string{`{{ hostSecret "k" }}`, `{{ projectSecret "k" }}`} {
		_, err := templating.Render(context.Background(), "t", []byte(src), nil, host, nil)
		if err == nil || !strings.Contains(err.Error(), "--secrets") {
			t.Fatalf("%s: got %v", src, err)
		}
	}
}

func TestCheckAcceptsShortSecretsAndCatchesSyntaxErrors(t *testing.T) {
	if err := templating.Check("t", []byte(`{{ hostSecret "A" }} {{ projectSecret "B" }}`)); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if err := templating.Check("t", []byte(`{{ hostSecret "A" }`)); err == nil {
		t.Fatal("Check accepted a syntax error")
	}
}

func TestStateFileIsNotVisibleToTemplates(t *testing.T) {
	host := templating.Host{Name: "prod"}.WithStateFile("shop.yaml")
	if _, err := render(t, `{{ .Host.StateFile }}`, host, nil); err == nil {
		t.Fatal("templates see the state file")
	}
	if got, err := render(t, `{{ .Host.Name }}`, host, nil); err != nil || got != "prod" {
		t.Fatalf("got %q err=%v", got, err)
	}
}

// The state file is never part of what templates see: printing the whole
// .Host gives what it gave before projectSecret existed.
func TestPrintingTheHostDoesNotShowTheStateFile(t *testing.T) {
	h := templating.Host{Name: "h1", Address: "10.0.0.1", OS: "linux", ContainerRuntime: "docker"}
	src := []byte(`{{ .Host }} {{ printf "%+v" .Host }}`)
	want := "{h1 10.0.0.1 map[] [] linux docker} {Name:h1 Address:10.0.0.1 Vars:map[] Groups:[] OS:linux ContainerRuntime:docker}"
	got, err := templating.Render(context.Background(), "t", src, nil, h.WithStateFile("shop.yaml"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
