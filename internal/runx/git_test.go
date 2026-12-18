package runx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupportedGit(t *testing.T) {
	for _, v := range []string{"git version 2.36.0", "git version 2.36.0.windows.1", "git version 2.54.0 (Apple Git-157)", "git version 3.0.0"} {
		if !SupportedGit(v) {
			t.Errorf("refused %q", v)
		}
	}
	for _, v := range []string{"", "git version 2.35.9", "git version 2.35.9 (Apple Git-1)", "git version 2.36.0.rc1", "git version 1.99.9", "git version 2.36", "git version 2.36.bad", "git version 2.40.1\nanother line"} {
		if SupportedGit(v) {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestGitTipUsesIsolatedTransport(t *testing.T) {
	bin, project := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_SSH_COMMAND", "from-environment")
	t.Setenv("GIT_DIR", project)
	t.Setenv("TIP", strings.Repeat("a", 40))
	t.Setenv("PROJECT", project)
	const script = `#!/bin/sh
set -eu
test "$GIT_CONFIG_NOSYSTEM" = 1
test "$GIT_CONFIG_GLOBAL" = /dev/null
test -z "${GIT_CONFIG_COUNT-}"
case "$*" in
 *--version) echo 'git version 2.36.0' ;;
 *remote.origin.url) printf '%s\n' "$REMOTE" ;;
 *ls-remote*)
   test "$PWD" != "$PROJECT"
   test -z "${GIT_DIR-}"
   case "$REMOTE" in
    https:*) test "$GIT_ALLOW_PROTOCOL" = https ;;
    *) test "$GIT_ALLOW_PROTOCOL" = ssh; test "$GIT_SSH_COMMAND" != from-environment ;;
   esac
   printf '%s\trefs/heads/main\n' "$TIP" ;;
 *) exit 3 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://github.com/org/project.git", "ssh://git@github.com/org/project", "git@github.com:org/project.git"} {
		t.Setenv("REMOTE", url)
		if tip, ok := GitTip(t.Context(), project, "main"); !ok || tip != os.Getenv("TIP") {
			t.Fatalf("failed valid remote %q: %q", url, tip)
		}
		if _, ok := GitTip(t.Context(), project, "other"); ok {
			t.Fatal("accepted answer for another branch")
		}
	}
	for _, url := range []string{"ext::example", "https://notgithub.com/org/project", "https://github.com/org/..", "https://github.com/org/project\nhttps://github.com/org/other"} {
		t.Setenv("REMOTE", url)
		if _, ok := GitTip(t.Context(), project, "main"); ok {
			t.Fatalf("accepted %q", url)
		}
	}
}
