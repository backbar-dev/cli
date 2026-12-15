package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestStarterChoices(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		cmd  string
		exit int
	}{{"guide", 0}, {"init", 3}} {
		args := []string{tc.cmd, "--dir", dir}
		code, env, raw := cli(t, args...)
		choices, ok := get(env, "result", "starters").([]any)
		if code != tc.exit || !ok || len(choices) != 3 {
			t.Fatal(raw)
		}
		if tc.cmd == "init" && (get(env, "result", "step") != nil || get(env, "result", "action") != "needs_person") {
			t.Fatal(raw)
		}
		var out bytes.Buffer
		if Main(args, &out, &out) != tc.exit {
			t.Fatal(out.String())
		}
		for i, pair := range [][2]string{{"app", "gas"}, {"site", "block"}, {"server", "theatre"}} {
			choice := choices[i].(map[string]any)
			url := "https://github.com/backbar-dev/" + pair[1]
			if choice["project_type"] != pair[0] || choice["url"] != url || !strings.Contains(out.String(), url) {
				t.Fatal(raw, out.String())
			}
		}
		for _, want := range []string{"fictional", "reopen", "--recurse-submodules", "backbar init --plan"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out.String())
			}
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal("changed the empty directory", err)
	}
}

func TestStarterChoiceIsOnlyGuidance(t *testing.T) {
	dir := appFixture(t, true, "")
	_, env, raw := cli(t, "guide", "empty", "--dir", dir)
	if get(env, "result", "project_type") != "app" || len(get(env, "result", "starters").([]any)) != 3 {
		t.Fatal(raw)
	}
	for _, cmd := range []string{"guide", "init"} {
		code, env, raw := cli(t, cmd, "--dir", dir)
		items, ok := get(env, "result", "starters").([]any)
		if code != 0 || !ok || len(items) != 0 {
			t.Fatal(raw)
		}
	}
}
