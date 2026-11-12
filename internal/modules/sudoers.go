package modules

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

const sudoersDir = "/etc/sudoers.d"

var ruleName = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

// Sudoers manages one drop-in file /etc/sudoers.d/nxgans-<name> granting a user
// or a group the right to run specific commands as root. The file is validated
// with visudo before it is installed, so a bad rule can never lock sudo out.
type Sudoers struct {
	Name     string
	State    string
	User     string
	Group    string
	Commands []string // absolute paths, optionally with arguments
	NoPasswd bool
}

func (s Sudoers) ID() string { return "sudoers[" + s.Name + "]" }

func (s Sudoers) path() string    { return path.Join(sudoersDir, "nxgans-"+s.Name) }
func (s Sudoers) tmpPath() string { return path.Join(sudoersDir, ".nxgans-"+s.Name+".tmp") } // sudo ignores files with a dot

// Render returns the exact content of the drop-in file.
func (s Sudoers) Render() string {
	who := s.User
	if s.Group != "" {
		who = "%" + s.Group
	}
	tag := ""
	if s.NoPasswd {
		tag = "NOPASSWD: "
	}
	cmds := make([]string, len(s.Commands))
	for i, c := range s.Commands {
		cmds[i] = escapeSudoers(c)
	}
	return "# Managed by nxgans. Do not edit by hand.\n" + who + " ALL=(root) " + tag + strings.Join(cmds, ", ") + "\n"
}

func (s Sudoers) Plan(ctx context.Context, t ports.Transport) ([]domain.Change, error) {
	state, err := s.validate()
	if err != nil {
		return nil, err
	}
	p := q(s.path())
	out, err := run(ctx, t, "if [ -e "+p+" ]; then cat -- "+p+"; else exit 3; fi", 3)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0

	if state == StateAbsent {
		if !exists {
			return nil, nil
		}
		return []domain.Change{{Resource: s.ID(), Summary: "remove sudo rule", Commands: []string{"rm -f -- " + p}}}, nil
	}
	content := s.Render()
	if exists && out.Stdout == content {
		return nil, nil
	}
	summary := "create sudo rule"
	if exists {
		summary = "update sudo rule"
	}
	tmp := q(s.tmpPath())
	return []domain.Change{{
		Resource: s.ID(),
		Summary:  summary + ": " + strings.TrimSpace(strings.SplitN(content, "\n", 2)[1]),
		Commands: []string{
			"printf '%s' " + q(base64.StdEncoding.EncodeToString([]byte(content))) + " | base64 -d > " + tmp,
			"chown root:root " + tmp + " && chmod 0440 " + tmp,
			"visudo -cf " + tmp + " || { rm -f " + tmp + "; exit 1; }",
			"mv -f " + tmp + " " + p,
		},
	}}, nil
}

func (s Sudoers) validate() (string, error) {
	if !ruleName.MatchString(s.Name) {
		return "", fmt.Errorf("invalid sudoers rule name %q (use a-z, 0-9, _ and -)", s.Name)
	}
	state, err := validState(s.State)
	if err != nil || state == StateAbsent {
		return state, err
	}
	if (s.User == "") == (s.Group == "") {
		return "", fmt.Errorf("%s: set exactly one of user or group", s.ID())
	}
	if s.User != "" {
		if err := validName("user", s.User); err != nil {
			return "", fmt.Errorf("%s: %w", s.ID(), err)
		}
	} else if err := validName("group", s.Group); err != nil {
		return "", fmt.Errorf("%s: %w", s.ID(), err)
	}
	if len(s.Commands) == 0 {
		return "", fmt.Errorf("%s: at least one command is required", s.ID())
	}
	for _, c := range s.Commands {
		if !strings.HasPrefix(c, "/") || strings.ContainsAny(c, "\n\r\x00") {
			return "", fmt.Errorf("%s: command %q must be an absolute path on a single line", s.ID(), c)
		}
	}
	return state, nil
}

// escapeSudoers escapes the characters sudoers treats specially inside a
// command. An unescaped '#' starts a comment and would silently turn
// "/bin/x --ref #a" into "/bin/x" with any arguments.
func escapeSudoers(cmd string) string {
	r := strings.NewReplacer(`\`, `\\`, `,`, `\,`, `:`, `\:`, `=`, `\=`, `#`, `\#`)
	return r.Replace(cmd)
}
