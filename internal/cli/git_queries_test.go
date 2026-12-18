package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/cli/internal/repo"
)

// Record the queries without relying on a particular installed Git version.
func TestLocalQueriesDisableGitHooksAndMonitor(t *testing.T) {
	bin, project := t.TempDir(), t.TempDir()
	calls := filepath.Join(bin, "calls")
	t.Setenv("QUERY_LOG", calls)
	t.Setenv("PATH", bin)
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
printf '%s\n' "$*" >> "$QUERY_LOG"
case "$*" in
  *--show-toplevel) pwd ;;
  *--porcelain=v1) printf '?? example\n' ;;
esac
`, 0755)
	info, err := repo.Detect(t.Context(), project)
	if err != nil || !info.IsGit {
		t.Fatalf("discovery: %+v %v", info, err)
	}
	if got := readLocal(t.Context(), info, "main", true).DirtyFiles; got != 1 {
		t.Fatalf("dirty files = %d", got)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.HasPrefix(call, "-c core.fsmonitor=false -c core.hooksPath="+os.DevNull+" ") {
			t.Errorf("unexpected git query %q", call)
		}
	}
}
