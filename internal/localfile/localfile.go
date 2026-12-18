// Package localfile reads regular files without following a final symlink
// or waiting on a pipe substituted during project discovery.
package localfile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// Open opens only a regular file for project discovery. Check
// the opened file too, in case the directory entry changed after Lstat.
func Open(path string) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", filepath.Base(path))
	}
	return openCheckedFile(path, st)
}

// Read applies the same check when the caller needs the whole file.
func Read(path string) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// A replacement pipe must not wait for a writer. A replacement symlink
// must fail even when it points back to the inode we inspected.
func openCheckedFile(path string, st os.FileInfo) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(st, opened) {
		f.Close()
		return nil, fmt.Errorf("%s changed while the CLI was opening it", filepath.Base(path))
	}
	return f, nil
}
