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
		for _, want := range []string{"fictional", "reopen", "--recurse-submodules", "backbar init --plan", "backbar declare", "backbar lint"} {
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

func TestSetupGuidanceMatchesProject(t *testing.T) {
	site := t.TempDir()
	write(t, site+"/site.yaml", "slug: example-site\n", 0644)
	write(t, site+"/hugo.toml", "", 0644)
	write(t, site+"/scripts/init.sh", "exit 9\n", 0755)
	for _, tc := range []struct{ dir, want, avoid string }{
		{appFixture(t, false, ""), "--contact-email", "--cms"},
		{site, "--cms", "--data-class"},
	} {
		code, env, raw := cli(t, "init", "--dir", tc.dir, "--plan")
		if code != 0 || get(env, "result", "step", "status") != "skipped" || !strings.Contains(raw, tc.want) || strings.Contains(raw, tc.avoid) || !strings.Contains(raw, "--codeowner") {
			t.Fatal(raw)
		}
		var out bytes.Buffer
		if Main([]string{"init", "--plan", "--dir", tc.dir}, &out, &out) != 0 || !strings.Contains(out.String(), tc.want) || !strings.Contains(out.String(), "will not ask questions") {
			t.Fatal(out.String())
		}
	}
}

func TestNewServerGuide(t *testing.T) {
	const link = "https://github.com/backbar-dev/theatre/blob/main/SETTING-UP.md"
	dir := t.TempDir()
	for _, args := range [][]string{{"guide", "empty"}, {"init"}, {"guide", "server"}} {
		args = append(args, "--dir", dir)
		_, env, raw := cli(t, args...)
		var out bytes.Buffer
		Main(args, &out, &out)
		if !strings.Contains(raw, link) || !strings.Contains(out.String(), link) {
			t.Fatal(args, raw, out.String())
		}
		if args[1] == "server" {
			before, after, ok := strings.Cut(get(env, "result", "text").(string), link)
			if !ok || strings.Contains(before, "backbar doctor") || !strings.Contains(after, "backbar doctor") {
				t.Fatal(raw)
			}
			// A named topic also works before the person has a checkout.
			if strings.Contains(before, "CLAUDE.md") || !strings.Contains(after, "scaffold/docs/16-working-on-a-server.md") {
				t.Fatal(raw)
			}
		}
	}
}
