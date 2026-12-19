package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckServerCopies(t *testing.T) {
	dir := serverFixture(t, "")
	write(t, filepath.Join(dir, "apps/web/backbar.yaml"), "backbar: 1\n", 0644)
	if code, env, raw := cli(t, "check", "--dir", dir); code != 1 || errCode(env) != "CHECKS_FAILED" || get(env, "result", "passed") != false {
		t.Fatalf("reported success for an unchecked copy: %d %s", code, raw)
	}

	const reader = "scaffold/scripts/server/render-backbar-compose.py"
	write(t, filepath.Join(dir, reader), "# local checker\n", 0644)
	tools := t.TempDir()
	write(t, filepath.Join(tools, "python3"), `#!/bin/sh
set -eu
test "$#" = 3
test "$1" = -B
test "$2" = scaffold/scripts/server/render-backbar-compose.py
test "$3" = --check
test "$PWD" = "$SERVER_ROOT"
test -f apps/web/backbar.yaml
echo checked-copies
test -f apps/web/backbar-decisions.yaml
`, 0755)
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The other three checks succeed even while the copy is incomplete.
	code, env, raw := cli(t, "check", "--dir", dir)
	if code != 1 || errCode(env) != "CHECKS_FAILED" || !strings.Contains(raw, "checked-copies") {
		t.Fatalf("unchecked decisions %d %s", code, raw)
	}
	write(t, filepath.Join(dir, "apps/web/backbar-decisions.yaml"), "backbar-decisions: 1\n", 0644)
	code, env, raw = cli(t, "check", "--dir", filepath.Join(dir, "apps/web"))
	if code != 0 || get(env, "result", "passed") != true || strings.Count(raw, "checked-copies") != 1 {
		t.Fatalf("checked copy %d %s", code, raw)
	}
}
