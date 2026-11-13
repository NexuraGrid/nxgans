package become_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NexuraGrid/nxgans/internal/adapters/become"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// fakeSudo is a sudo stand-in: "-S -p ” -v" reads a password line and
// records a timestamp when it matches FAKE_SUDO_PASS; "-n <cmd>" runs cmd only
// with a timestamp or FAKE_SUDO_NOPASS=1. Every argv is logged.
const fakeSudo = `#!/bin/sh
echo "$*" >> "$FAKE_SUDO_DIR/argv.log"
ts="$FAKE_SUDO_DIR/ts"
case "$1" in
  -S)
    [ "$FAKE_SUDO_NOPASS" = 1 ] && { : > "$ts"; exit 0; }
    IFS= read -r pw
    [ "$pw" = "$FAKE_SUDO_PASS" ] && { : > "$ts"; exit 0; }
    echo "Sorry, try again." >&2; exit 1 ;;
  -n)
    shift
    if [ "$FAKE_SUDO_NOPASS" != 1 ] && [ ! -e "$ts" ]; then echo "sudo: a password is required" >&2; exit 1; fi
    exec "$@" ;;
esac
echo "unexpected sudo usage: $*" >&2; exit 99
`

// local runs commands with /bin/sh and a PATH where sudo is fakeSudo.
type local struct {
	dir string
	env []string
	ran []string
}

func newLocal(t *testing.T, env ...string) *local {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "sudo"), []byte(fakeSudo), 0o755)
	return &local{dir: dir, env: append(os.Environ(), append(env, "FAKE_SUDO_DIR="+dir, "PATH="+dir+":"+os.Getenv("PATH"))...)}
}

func (l *local) Run(ctx context.Context, cmd string) (ports.Output, error) {
	return l.RunInput(ctx, cmd, nil)
}

func (l *local) RunInput(_ context.Context, cmd string, stdin []byte) (ports.Output, error) {
	l.ran = append(l.ran, cmd)
	c := exec.Command("/bin/sh", "-c", cmd)
	c.Env, c.Dir = l.env, l.dir
	c.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	err := c.Run()
	res := ports.Output{Stdout: out.String(), Stderr: errOut.String()}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		err = nil
	}
	return res, err
}

func (l *local) Close() error { return nil }

func (l *local) argv(t *testing.T) string {
	b, _ := os.ReadFile(filepath.Join(l.dir, "argv.log"))
	return string(b)
}

func TestPasswordUnlocksSudoAndNeverReachesTheCommand(t *testing.T) {
	l := newLocal(t, "FAKE_SUDO_PASS=s3cret pw")
	s := become.Sudo{Inner: l, Password: "s3cret pw"}

	_, err := s.RunInput(context.Background(), "cat > uploaded", []byte("file content\n"))

	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(l.dir, "uploaded")); string(got) != "file content\n" {
		t.Fatalf("uploaded content must not include the password, got %q", got)
	}
	for _, cmd := range append(l.ran, l.argv(t)) {
		if strings.Contains(cmd, "s3cret") {
			t.Fatalf("password leaked into a command line: %q", cmd)
		}
	}
}

func TestPasswordWithNopasswdRuleDoesNotLeakIntoStdin(t *testing.T) {
	l := newLocal(t, "FAKE_SUDO_NOPASS=1")
	s := become.Sudo{Inner: l, Password: "s3cret"}

	s.RunInput(context.Background(), "cat > uploaded", []byte("only this"))

	if got, _ := os.ReadFile(filepath.Join(l.dir, "uploaded")); string(got) != "only this" {
		t.Fatalf("got %q", got)
	}
}

func TestWrongPasswordIsAnErrorNotAnExitCode(t *testing.T) {
	l := newLocal(t, "FAKE_SUDO_PASS=right")
	_, err := become.Sudo{Inner: l, Password: "wrong"}.Run(context.Background(), "true")
	if !errors.Is(err, become.ErrAuth) || !strings.Contains(err.Error(), "password") {
		t.Fatalf("got %v", err)
	}
}

func TestWithoutPasswordWhenSudoNeedsOneExplainsTheFlag(t *testing.T) {
	l := newLocal(t, "FAKE_SUDO_PASS=x")
	_, err := become.Sudo{Inner: l}.Run(context.Background(), "true")
	if !errors.Is(err, become.ErrAuth) || !strings.Contains(err.Error(), "--ask-become-pass") {
		t.Fatalf("got %v", err)
	}
}

func TestExitCodesAndOutputPassThrough(t *testing.T) {
	for name, s := range map[string]become.Sudo{
		"nopasswd": {Inner: newLocal(t, "FAKE_SUDO_NOPASS=1")},
		"password": {Inner: newLocal(t, "FAKE_SUDO_PASS=pw"), Password: "pw"},
	} {
		out, err := s.Run(context.Background(), `printf '%s' "it's"; echo err >&2; exit 3`)
		if err != nil || out.ExitCode != 3 || out.Stdout != "it's" || !strings.Contains(out.Stderr, "err") {
			t.Fatalf("%s: got %+v err=%v", name, out, err)
		}
	}
}

func TestPasswordWithNewlineIsRejected(t *testing.T) {
	_, err := become.Sudo{Inner: newLocal(t), Password: "a\nb"}.Run(context.Background(), "true")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestVerifyChecksTheCredentialsWithASingleSudoAttempt(t *testing.T) {
	l := newLocal(t, "FAKE_SUDO_PASS=right")

	err := become.Sudo{Inner: l, Password: "wrong"}.Verify(context.Background())

	if !errors.Is(err, become.ErrAuth) || strings.Count(l.argv(t), "-S -p  -v") != 1 {
		t.Fatalf("err=%v sudo calls:\n%s", err, l.argv(t))
	}
	if err := (become.Sudo{Inner: newLocal(t, "FAKE_SUDO_PASS=right"), Password: "right"}).Verify(context.Background()); err != nil {
		t.Fatalf("right password: %v", err)
	}
}

func TestCommandsRunWithCLocale(t *testing.T) {
	for name, s := range map[string]become.Sudo{
		"nopasswd": {Inner: newLocal(t, "FAKE_SUDO_NOPASS=1", "LC_ALL=es_ES.UTF-8")},
		"password": {Inner: newLocal(t, "FAKE_SUDO_PASS=pw", "LC_ALL=es_ES.UTF-8"), Password: "pw"},
	} {
		out, err := s.Run(context.Background(), `printf '%s' "$LC_ALL"`)
		if err != nil || out.Stdout != "C" {
			t.Fatalf("%s: localized output would break parsing, got %+v err=%v", name, out, err)
		}
	}
}
