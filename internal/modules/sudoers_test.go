package modules_test

import (
	"context"
	"encoding/base64"
	"reflect"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/modules"
	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/ports/porttest"
)

const readRule = "if [ -e '/etc/sudoers.d/nxgans-restart-nginx' ]; then cat -- '/etc/sudoers.d/nxgans-restart-nginx'; else exit 3; fi"

var restartRule = modules.Sudoers{Name: "restart-nginx", User: "juan", NoPasswd: true, Commands: []string{"/usr/bin/systemctl restart nginx"}}

const restartContent = "# Managed by nxgans. Do not edit by hand.\njuan ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx\n"

func TestSudoersRendersRule(t *testing.T) {
	if got := restartRule.Render(); got != restartContent {
		t.Fatalf("got %q", got)
	}
}

func TestSudoersRendersGroupAndEscapesSpecialChars(t *testing.T) {
	r := modules.Sudoers{Name: "x", Group: "devs", Commands: []string{"/bin/a", "/bin/b x=1,y"}}
	want := "# Managed by nxgans. Do not edit by hand.\n%devs ALL=(root) /bin/a, /bin/b x\\=1\\,y\n"
	if got := r.Render(); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestSudoersMissingRuleIsValidatedThenInstalled(t *testing.T) {
	fake := porttest.NewFake().On(readRule, ports.Output{ExitCode: 3})

	changes, err := restartRule.Plan(context.Background(), fake)

	tmp := "'/etc/sudoers.d/.nxgans-restart-nginx.tmp'"
	want := []string{
		"printf '%s' '" + base64.StdEncoding.EncodeToString([]byte(restartContent)) + "' | base64 -d > " + tmp,
		"chown root:root " + tmp + " && chmod 0440 " + tmp,
		"visudo -cf " + tmp + " || { rm -f " + tmp + "; exit 1; }",
		"mv -f " + tmp + " '/etc/sudoers.d/nxgans-restart-nginx'",
	}
	if err != nil || !reflect.DeepEqual(commands(changes), want) {
		t.Fatalf("got %v err=%v", commands(changes), err)
	}
}

func TestSudoersUpToDateHasNoChanges(t *testing.T) {
	fake := porttest.NewFake().On(readRule, ports.Output{Stdout: restartContent})
	changes, err := restartRule.Plan(context.Background(), fake)
	if err != nil || len(changes) != 0 {
		t.Fatalf("expected no changes, got %v err=%v", commands(changes), err)
	}
}

func TestSudoersAbsentRemovesExistingRule(t *testing.T) {
	fake := porttest.NewFake().On(readRule, ports.Output{Stdout: restartContent})
	r := restartRule
	r.State = "absent"
	changes, _ := r.Plan(context.Background(), fake)
	if !reflect.DeepEqual(commands(changes), []string{"rm -f -- '/etc/sudoers.d/nxgans-restart-nginx'"}) {
		t.Fatalf("got %v", commands(changes))
	}
}

func TestSudoersRejectsInvalidRules(t *testing.T) {
	bad := []modules.Sudoers{
		{Name: "x", Commands: []string{"/bin/a"}},                                // no user or group
		{Name: "x", User: "a", Group: "b", Commands: []string{"/bin/a"}},         // both
		{Name: "x", User: "a"},                                                   // no commands
		{Name: "x", User: "a", Commands: []string{"systemctl"}},                  // relative
		{Name: "x", User: "a", Commands: []string{"/bin/a\njuan ALL=(ALL) ALL"}}, // injection
		{Name: "Bad.Name", User: "a", Commands: []string{"/bin/a"}},
	}
	for _, r := range bad {
		if _, err := r.Plan(context.Background(), porttest.NewFake()); err == nil {
			t.Fatalf("expected validation error for %+v", r)
		}
	}
}

func TestSudoersEscapesHashSoArgumentsAreNotTruncated(t *testing.T) {
	r := modules.Sudoers{Name: "x", User: "juan", Commands: []string{"/usr/local/bin/deploy --ref #stable"}}
	want := "# Managed by nxgans. Do not edit by hand.\njuan ALL=(root) /usr/local/bin/deploy --ref \\#stable\n"
	if got := r.Render(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
