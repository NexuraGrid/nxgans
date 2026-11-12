package modules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/NexuraGrid/nxgans/internal/domain"
	"github.com/NexuraGrid/nxgans/internal/ports"
)

// Template writes already-rendered content (e.g. an app .env or an Apache
// .htaccess built from a template and secrets) to a file on the host.
//
// The content travels over stdin, is compared by SHA-256 so it is never shown,
// and is written root-owned with Mode (default 0600) before being handed to
// Owner/Group. The same parent-directory rule as File applies, so the write
// cannot be redirected through a symlink.
type Template struct {
	Path    string
	Owner   string
	Group   string
	Mode    string // octal, default "0600"
	Content []byte
	Source  string // local template path, shown in summaries
}

func (t Template) ID() string { return "template[" + t.Path + "]" }

func (t Template) file() File {
	mode := t.Mode
	if mode == "" {
		mode = "0600"
	}
	return File{Path: t.Path, Owner: t.Owner, Group: t.Group, Mode: mode}
}

func (t Template) Plan(ctx context.Context, tr ports.Transport) ([]domain.Change, error) {
	f := t.file()
	if err := f.validateFields(); err != nil {
		return nil, fmt.Errorf("%s: %w", t.ID(), stripID(err, f.ID()))
	}
	if err := f.checkParents(ctx, tr); err != nil {
		return nil, fmt.Errorf("%s: %w", t.ID(), stripID(err, f.ID()))
	}
	p := q(t.Path)
	out, err := run(ctx, tr, "if [ -e "+p+" ]; then stat -c '%F' -- "+p+" && sha256sum < "+p+"; else exit 3; fi", 3)
	if err != nil {
		return nil, err
	}
	exists := out.ExitCode == 0
	if exists {
		lines := strings.SplitN(strings.TrimSpace(out.Stdout), "\n", 2)
		if lines[0] != "regular file" && lines[0] != "regular empty file" {
			return nil, fmt.Errorf("%s: refusing to overwrite a %s", t.ID(), lines[0])
		}
		current := ""
		if len(lines) == 2 {
			current, _, _ = strings.Cut(lines[1], " ")
		}
		if current == hashHex(t.Content) {
			changes, err := f.Plan(ctx, tr) // content is right: only owner/group/mode may differ
			for i := range changes {
				changes[i].Resource = t.ID()
			}
			return changes, err
		}
	}

	mode, _ := strconv.ParseUint(f.Mode, 8, 32)
	summary := "create from template " + t.Source
	if exists {
		summary = "update content from template " + t.Source
	}
	ch := domain.Change{
		Resource: t.ID(),
		Summary:  fmt.Sprintf("%s (%d bytes)", summary, len(t.Content)),
		Uploads:  []domain.Upload{{Path: t.Path, Content: t.Content, Mode: uint32(mode)}},
	}
	switch {
	case t.Owner != "" && t.Group != "":
		ch.Commands = []string{"chown -h " + q(t.Owner) + ":" + q(t.Group) + " -- " + p}
	case t.Owner != "":
		ch.Commands = []string{"chown -h " + q(t.Owner) + " -- " + p}
	case t.Group != "":
		ch.Commands = []string{"chgrp -h " + q(t.Group) + " -- " + p}
	}
	if len(ch.Commands) > 0 && mode&0o7000 != 0 {
		// chown clears setuid/setgid: set the mode again afterwards.
		ch.Commands = append(ch.Commands, fmt.Sprintf("chmod %04o -- %s", mode, p))
	}
	return []domain.Change{ch}, nil
}

func hashHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// stripID removes a "<id>: " prefix so errors are not prefixed twice.
func stripID(err error, id string) error {
	return fmt.Errorf("%s", strings.TrimPrefix(err.Error(), id+": "))
}
