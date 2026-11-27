//go:build windows

package jobkey

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func take(jobDir, _ string) (string, error) {
	p := filepath.Join(jobDir, WindowsFile)
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", p, ErrGone)
	}
	if err != nil {
		return "", fmt.Errorf("job key: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("job key %s is not a regular file", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("job key: %w", err)
	}
	if err := os.Remove(p); err != nil {
		return "", fmt.Errorf("job key: cannot delete it before use: %w", err)
	}
	plain, err := unprotect(data)
	if err != nil {
		return "", fmt.Errorf("job key %s: %w", p, err)
	}
	return strings.TrimSpace(string(plain)), nil
}

// unprotect opens data protected with DPAPI on this machine.
func unprotect(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty DPAPI blob")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, fmt.Errorf("DPAPI: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
