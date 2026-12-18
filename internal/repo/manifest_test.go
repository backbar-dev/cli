package repo

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestManifestReplacement(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "original")
	write(t, original, "name: notices\n")
	checked, err := os.Lstat(original)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"file", "symlink", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(dir, kind)
			switch kind {
			case "file":
				write(t, path, "name: other\n")
			case "symlink":
				if err := os.Symlink(original, path); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
			// The path changed after Lstat. Keep the original inode alive.
			done := make(chan error, 1)
			go func() {
				f, err := openCheckedManifest(path, checked)
				if f != nil {
					f.Close()
				}
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil {
					t.Fatalf("accepted replacement %s", kind)
				}
			case <-time.After(3 * time.Second):
				// Release a blocked reader if nonblocking open regresses.
				if kind == "fifo" {
					if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
						f.Close()
					}
				}
				t.Fatal("opening a replacement blocked")
			}
		})
	}
}
