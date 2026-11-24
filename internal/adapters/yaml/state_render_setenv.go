package yaml

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/ports"
	"github.com/NexuraGrid/nxgans/internal/templating"
)

// setEnvLine is a "SetEnv NAME value" line of a block, as Apache reads it.
var setEnvLine = regexp.MustCompile(`^([ \t]*SetEnv[ \t]+[^ \t]+[ \t]+)([^ \t]+)([ \t]*)$`)

// blockContentField reports whether field is the content of a blocks entry,
// where a secret may be the whole value of a SetEnv line.
func blockContentField(field string) bool {
	return strings.HasPrefix(field, "blocks[") && strings.HasSuffix(field, "].content")
}

// blockContent renders the content of a block. Each {{ secret }} first
// renders as a random placeholder, so the value never enters the template
// (a pipe, printf or if cannot see or change it); then every placeholder must
// be, once, the whole value of a SetEnv line, where it is replaced by the
// value. Errors name the key, never the value.
func (r valueRenderer) blockContent(s, field string) (string, error) {
	if !r.render || !strings.Contains(s, "{{") {
		return r.value(s, field, false)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	id := hex.EncodeToString(nonce)
	p := &placeholders{inner: r.secrets, prefix: "\x00nxgans-secret-" + id + "-"}
	out, err := templating.Render(context.Background(), field, []byte(s), nil, r.host, p)
	if err != nil {
		return "", err
	}
	if len(p.keys) == 0 {
		return string(out), nil
	}
	misplaced := fmt.Errorf("%s: a secret can only be the whole value of a SetEnv line (SetEnv NAME {{ secret \"key\" }})", field)
	used := map[string]bool{}
	lines := strings.SplitAfter(string(out), "\n")
	for i, line := range lines {
		if !strings.Contains(line, p.prefix) {
			continue
		}
		body := strings.TrimSuffix(line, "\n")
		m := setEnvLine.FindStringSubmatch(body)
		if m == nil || strings.Contains(m[1], p.prefix) {
			return "", misplaced
		}
		n, ok := p.index[m[2]]
		if !ok || used[m[2]] {
			return "", misplaced
		}
		used[m[2]] = true
		v, err := setEnvValue(p.keys[n], p.values[n])
		if err != nil {
			return "", fmt.Errorf("%s: %w", field, err)
		}
		lines[i] = m[1] + v + m[3] + line[len(body):]
	}
	if len(used) != len(p.keys) {
		return "", misplaced // a secret used in logic or not written at all
	}
	joined := strings.Join(lines, "")
	if strings.Contains(joined, id) {
		return "", misplaced // a piece of a placeholder (slice, printf "%.5s")
	}
	return joined, nil
}

// setEnvValue writes v as one SetEnv argument: as it is when it has no space
// and does not start with a quote, else in double quotes. Apache has no
// escape that works for every value: a \ is refused (at the end of a line it
// joins the next line to the directive), and so is " in a value that needs
// quotes, like a line break or a control character.
func setEnvValue(key, v string) (string, error) {
	for _, c := range v {
		if c < 0x20 || c == 0x7f {
			return "", fmt.Errorf("the value of secret %s has a line break or a control character; SetEnv takes one line", key)
		}
	}
	if strings.Contains(v, `\`) {
		return "", errors.New(`the value of secret ` + key + ` has \, which Apache reads as an escape or as a line continuation; SetEnv cannot hold it`)
	}
	if v != "" && !strings.Contains(v, " ") && v[0] != '"' && v[0] != '\'' {
		return v, nil
	}
	if strings.Contains(v, `"`) {
		return "", errors.New(`the value of secret ` + key + ` needs quotes (it has a space or starts with a quote) and has "; SetEnv cannot hold it`)
	}
	return `"` + v + `"`, nil
}

// placeholders resolves each secret from inner and returns a placeholder for
// it instead of the value.
type placeholders struct {
	inner  ports.Secrets
	prefix string
	keys   []string
	values []string
	index  map[string]int
}

func (p *placeholders) Secret(ctx context.Context, key string) (string, error) {
	if p.inner == nil {
		return "", errors.New("template uses secrets but no secrets file was given (use --secrets)")
	}
	v, err := p.inner.Secret(ctx, key)
	if err != nil {
		return "", err
	}
	if p.index == nil {
		p.index = map[string]int{}
	}
	ph := fmt.Sprintf("%s%d\x00", p.prefix, len(p.keys))
	p.index[ph] = len(p.keys)
	p.keys, p.values = append(p.keys, key), append(p.values, v)
	return ph, nil
}
