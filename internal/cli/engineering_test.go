package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuideOrigins(t *testing.T) {
	for origin, want := range map[string]string{
		"https://github.com/backbar-dev/gas.git":               "gas",
		"git@github.com:backbar-dev/block.git":                 "block",
		"ssh://git@github.com/backbar-dev/label":               "label",
		"https://github.com/backbar-dev/cli":                   "induction",
		"https://github.com/backbar-dev/engineering":           "engineering",
		"https://github.com/backbar-dev/machine/":              "machine",
		"https://github.com/backbar-dev/monitor":               "monitor",
		"https://github.com/backbar-dev/monitor-collector.git": "monitor",
		"https://github.com/backbar-dev/examples":              "examples",
		"https://github.com/fork/block":                        "",
		"https://github.com/backbar-dev/gas-copy":              "",
		"https://example.org/backbar-dev/gas":                  "",
		"/repos/backbar-dev/label":                             "",
	} {
		if got := originTopic(origin); got != want {
			t.Errorf("%s selects %q, want %q", origin, got, want)
		}
	}
	for name, topic := range componentTopics {
		if guides[topic] == "" || (topic != "engineering" && !strings.Contains(guides[topic], "backbar guide engineering")) {
			t.Errorf("%s missing shared workflow in %q", name, topic)
		}
	}
}

func TestGuideSelection(t *testing.T) {
	app := appFixture(t, true, "ci:\n\ttrue\n")
	declared := appFixture(t, true, "ci: check\ncheck:\nserve:\n")
	write(t, filepath.Join(declared, "site.yaml"), "slug: club\n", 0644)
	write(t, filepath.Join(declared, "hugo.toml"), "", 0644)
	site := t.TempDir()
	initRepo(t, site)
	write(t, filepath.Join(site, "site.yaml"), "slug: club\n", 0644)
	write(t, filepath.Join(site, "hugo.toml"), "", 0644)
	component := t.TempDir()
	initRepo(t, component)
	write(t, filepath.Join(component, "README.md"), "fixture", 0644)
	for _, tc := range []struct{ dir, origin, explicit, kind, topic string }{
		{app, "backbar-dev/gas", "", "app", "gas"},
		{app, "backbar-dev/gas", "app", "app", "app"},
		{app, "backbar-dev/monitor", "", "app", "monitor"},
		{app, "club/gas", "", "app", "app"},
		{declared, "club/handbook", "", "app", "site"},
		{declared, "club/handbook", "site", "app", "site"},
		{declared, "club/handbook", "app", "app", "app"},
		{declared, "backbar-dev/block", "", "app", "block"},
		{site, "backbar-dev/block", "", "site", "block"},
		{site, "club/block", "", "site", "site"},
		{site, "club/block", "engineering", "site", "engineering"},
		{component, "backbar-dev/label", "", "unknown", "label"},
		{component, "club/label", "", "unknown", "overview"},
		{component, "club/label", "label", "unknown", "label"},
	} {
		run(t, tc.dir, "git", "config", "remote.origin.url", "git@github.com:"+tc.origin+".git")
		args := []string{"guide", "--dir", tc.dir}
		if tc.explicit != "" {
			args = append(args, tc.explicit)
		}
		code, env, raw := cli(t, args...)
		if code != 0 || get(env, "result", "topic") != tc.topic || get(env, "result", "project_type") != tc.kind || strings.Contains(raw, tc.origin) {
			t.Fatalf("%+v returned %s", tc, raw)
		}
		var out, stderr bytes.Buffer
		if Main(args, &out, &stderr) != 0 || out.String() != get(env, "result", "text").(string)+"\n" {
			t.Fatalf("%+v inconsistent text output: %s", tc, stderr.String())
		}
		if tc.topic == "site" {
			text := out.String()
			if !strings.Contains(text, "make serve") || !strings.Contains(text, "make build to refresh public/") ||
				strings.Contains(text, "docs/STANDALONE.md") ||
				strings.Contains(text, "make snippet") != (tc.dir == site) ||
				strings.Contains(text, "image reference pinned by digest") != (tc.dir == declared) {
				t.Fatalf("%+v incorrect site guidance: %s", tc, text)
			}
		}
	}
}

func TestLabelGuide(t *testing.T) {
	text := strings.Join(strings.Fields(guides["label"]), " ")
	for _, want := range []string{"examples/records", "make check-examples", "make pack", "make generate", "make brands", "keyboard focus"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing Label guidance %q", want)
		}
	}
}

func TestEngineeringDecisions(t *testing.T) {
	text := strings.Join(strings.Fields(guides["engineering"]), " ")
	for _, rule := range []string{"decision tiers", "removing the decision", "configured automatic merge", "required pre-push checks", "gh pr merge <number> --auto --squash", "Keep independent work ready"} {
		if !strings.Contains(text, rule) {
			t.Errorf("missing guidance %q", rule)
		}
	}
}
