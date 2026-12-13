package main

import (
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestBinary builds the real binary and checks the process contract: an
// envelope on stdout and the catalogue's exit code.
func TestBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "backbar")
	b := exec.Command("go", "build", "-o", bin, ".")
	b.Env = append(b.Environ(), "CGO_ENABLED=0")
	if out, err := b.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, c := range []struct {
		args []string
		exit int
	}{
		{[]string{"--json", "version"}, 0},
		{[]string{"--json", "nonsense"}, 2},
		{[]string{"--json", "init", "--dir", t.TempDir()}, 3},
	} {
		out, err := exec.Command(bin, c.args...).Output()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != c.exit {
			t.Errorf("%v: exit %d, want %d", c.args, code, c.exit)
		}
		var env map[string]any
		if json.Unmarshal(out, &env) != nil || env["schema_version"] == nil {
			t.Errorf("%v: stdout is not an envelope: %s", c.args, out)
		}
	}
}
