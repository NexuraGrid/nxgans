//go:build windows

package jobkey

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// take checks the key, opens it and checks that the open file is the file
// checked (a reparse point or a swap in between is refused), so the file
// checked is the file read. A key that fails a check is deleted too: a key
// is never used twice nor left behind. Who can read key.dpapi is decided by
// the job directory's ACL (the launcher sets it).
func take(jobDir, _ string) (string, error) {
	p := filepath.Join(jobDir, WindowsFile)
	data, checkErr := read(p)
	if errors.Is(checkErr, ErrGone) {
		return "", checkErr
	}
	if err := os.Remove(p); err != nil && checkErr == nil {
		return "", fmt.Errorf("job key: cannot delete it before use: %w", err)
	}
	if checkErr != nil {
		return "", checkErr
	}
	plain, err := unprotect(data)
	if err != nil {
		return "", fmt.Errorf("job key %s: %w", p, err)
	}
	return strings.TrimSpace(string(plain)), nil
}

func read(p string) ([]byte, error) {
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", p, ErrGone)
	}
	if err != nil {
		return nil, fmt.Errorf("job key: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("job key %s is not a regular file", p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("job key: %w", err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("job key: %w", err)
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("job key %s changed while it was opened", p)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxKeySize+1))
	if err != nil {
		return nil, fmt.Errorf("job key: %w", err)
	}
	if len(data) > MaxKeySize {
		return nil, fmt.Errorf("job key %s is longer than %d bytes", p, MaxKeySize)
	}
	return data, nil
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
