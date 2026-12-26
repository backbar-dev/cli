package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFeatureSearch(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "capabilities.yaml"), "schema: 1\n", 0644)
	bin := t.TempDir()
	write(t, filepath.Join(bin, "kitregister"), `#!/bin/sh
test -f capabilities.yaml || exit 1
test "$1 $2 $3 $4 $5" = 'find -json -n 1 --' || exit 1
case "$6" in
 'room hire') echo '[{"kind":"capability","id":"club.room","title":"Room hire","text":"Compare times","source":"club:capabilities.yaml","score":1.5,"status":{"Implementation":"present","Verification":"tested","FirstRelease":"v0.5.0","LatestChange":"v0.13.0","Deployed":"unknown"}}]' ;;
 guide) echo '[{"kind":"decision","id":"guide.md","status":{"status":"accepted","date":"2026-12-01"}}]' ;;
 '-other') echo '[]' ;;
 partial) echo "unread source" >&2; echo '[]' ;;
 failed) exit 1 ;;
 *) echo null ;;
esac
`, 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := []string{"find", "--dir", dir, "--limit", "1"}
	var out bytes.Buffer
	if code := Main(append(args, "room", "hire"), &out, &out); code != 0 || !strings.Contains(out.String(), "club.room") || !strings.Contains(out.String(), "Deployed: unknown") {
		t.Fatal(out.String())
	}
	for _, text := range []string{"First release v0.5.0", "Latest change v0.13.0"} {
		if !strings.Contains(out.String(), text) {
			t.Fatalf("missing %q in %s", text, out.String())
		}
	}
	code, env, raw := cli(t, append(args, "room", "hire")...)
	if code != 0 || get(env, "result", "query") != "room hire" || !strings.Contains(raw, `"implementation": "present"`) {
		t.Fatal(raw)
	}
	match := get(env, "result", "matches").([]any)[0].(map[string]any)
	if get(match, "status", "first_release") != "v0.5.0" || get(match, "status", "latest_change") != "v0.13.0" || get(match, "status", "deployed") != "unknown" {
		t.Fatal(raw)
	}
	out.Reset()
	if code := Main(append(args, "guide"), &out, &out); code != 0 || !strings.Contains(out.String(), "guide.md") || strings.Contains(out.String(), "First release") {
		t.Fatal(out.String())
	}
	code, env, raw = cli(t, append(args, "--", "-other")...)
	if code != 0 || len(get(env, "result", "matches").([]any)) != 0 || get(env, "result", "note") == "" {
		t.Fatal(raw)
	}
	for _, word := range []string{"partial", "failed", "null"} {
		if code, env, raw := cli(t, append(args, word)...); code != 5 || errCode(env) != "INTERNAL" {
			t.Fatal(raw)
		}
	}
}

func TestFindPrerequisites(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"find"}, {"find", "word", "--limit", "0"}, {"find", "word"}} {
		if code, _, raw := cli(t, append(args, "--dir", dir)...); code != 2 {
			t.Fatal(raw)
		}
	}
	write(t, filepath.Join(dir, "capabilities.yaml"), "schema: 1\n", 0644)
	t.Setenv("PATH", t.TempDir())
	if code, env, raw := cli(t, "find", "word", "--dir", dir); code != 5 || errCode(env) != "PREREQ_MISSING" {
		t.Fatal(raw)
	}
}
