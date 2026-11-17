//go:build !unix

package tui

import "os"

// Owners and hard links are not checked on systems without Unix owners.
var (
	ownerOf = func(string) (int, int, error) { return 0, 0, nil }
	chown   = os.Chown
)

func hardLinks(os.FileInfo) uint64 { return 1 }

func keepOwner(string, string) error { return nil }
