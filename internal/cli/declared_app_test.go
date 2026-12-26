package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const standaloneApp = `backbar: 1
name: "roster" # project name
title: Roster
site: {}
data: {class: none}
routes: [{path: /, methods: [GET], who: user}]
`

func TestDeclaredAppWithoutGas(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	run(t, dir, "git", "remote", "add", "origin", "https://example.invalid/roster.git")
	write(t, filepath.Join(dir, "backbar.yaml"), standaloneApp, 0644)
	write(t, filepath.Join(dir, "Makefile"), "ci:\nrun:\nimage:\n", 0644)
	write(t, filepath.Join(dir, "scripts/init.sh"), "#!/bin/sh\nexit 1\n", 0755)

	code, env, raw := cli(t, "context", "--dir", dir)
	if code != 0 || get(env, "result", "project_type") != "app" || get(env, "result", "name") != "roster" ||
		get(env, "result", "repo", "kind") != "unknown" || len(get(env, "result", "local_commands").([]any)) != 0 {
		t.Fatal(raw)
	}
	for _, c := range get(env, "result", "capabilities").([]any) {
		if c.(map[string]any)["believed"] != false {
			t.Fatal(raw)
		}
	}
	var human bytes.Buffer
	if Main([]string{"context", "--dir", dir}, &human, &human) != 0 {
		t.Fatal(human.String())
	}
	for _, text := range []string{raw, human.String()} {
		if !strings.Contains(text, "build") || !strings.Contains(text, "digest") || !strings.Contains(text, "backbar.yaml") {
			t.Errorf("missing image handover for an existing app: %s", text)
		}
	}
	for _, topic := range []string{"", "overview", "security"} {
		args := []string{"guide", "--dir", dir}
		if topic != "" {
			args = append(args, topic)
		}
		code, env, raw = cli(t, args...)
		text, _ := get(env, "result", "text").(string)
		want := topic
		if topic == "" {
			want = "overview"
			if !strings.Contains(text, "backbar lint") || !strings.Contains(text, "image reference pinned by digest") {
				t.Fatal(raw)
			}
		} else if text != guides[topic] {
			t.Fatal(raw)
		}
		if code != 0 || get(env, "result", "project_type") != "app" || get(env, "result", "topic") != want {
			t.Fatal(raw)
		}
	}
	for _, args := range [][]string{{"init", "--plan"}, {"check"}} {
		code, env, raw = cli(t, append(args, "--dir", dir)...)
		if code != 2 || errCode(env) != "WRONG_REPO_KIND" || (args[0] == "init" && get(env, "result", "action") != "none") {
			t.Fatal(raw)
		}
		hint, _ := get(env, "error", "remediation").(string)
		if !strings.Contains(hint, "backbar lint") {
			t.Errorf("%s gave no way to check the declaration: %s", args[0], hint)
		}
	}
}

func TestContextAppNameWithAndWithoutGoMod(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name, file, body, standalone, gas string
		linked                            bool
	}{
		{"quoted with comment", "backbar.yaml", standaloneApp, "roster", "roster", false},
		{"escaped", "backbar.yaml", strings.Replace(standaloneApp, `"roster" # project name`, `"ro\u0073ter"`, 1), "roster", "roster", false},
		{"legacy", "app.yaml", "name: rota\n", "", "rota", false},
		{"malformed", "backbar.yaml", "name: workshop\nsite: [\n", "", "workshop", false},
		{"linked valid", "backbar.yaml", standaloneApp, "", "", true},
		{"linked malformed", "backbar.yaml", "name: starterapp\nsite: [\n", "", "", true},
		{"linked legacy", "app.yaml", "name: starterapp\n", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, tc.file)
			if tc.linked {
				outside := filepath.Join(t.TempDir(), tc.file)
				write(t, outside, tc.body, 0644)
				if err := os.Symlink(outside, file); err != nil {
					t.Skip(err)
				}
			} else {
				write(t, file, tc.body, 0644)
			}
			check := func(kind, project, name, topic string) {
				t.Helper()
				code, env, raw := cli(t, "context", "--dir", dir)
				if code != 0 || get(env, "result", "repo", "kind") != kind ||
					get(env, "result", "repo", "initialised") != (kind == "app") ||
					get(env, "result", "project_type") != project || get(env, "result", "name") != name {
					t.Fatal(raw)
				}
				var out bytes.Buffer
				if Main([]string{"context", "--dir", dir}, &out, &out) != 0 ||
					!strings.HasPrefix(out.String(), "Project: "+project+" "+name+" (") {
					t.Fatal(out.String())
				}
				code, env, raw = cli(t, "guide", "--dir", dir)
				if code != 0 || get(env, "result", "project_type") != project || get(env, "result", "topic") != topic {
					t.Fatal(raw)
				}
			}
			project := "unknown"
			if tc.standalone != "" {
				project = "app"
			}
			check("unknown", project, tc.standalone, "overview")
			write(t, filepath.Join(dir, "go.mod"), "module example.invalid/roster\n", 0644)
			check("app", "app", tc.gas, "app")
		})
	}
}

func TestContextNeedsOneValidLocalDeclaration(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{"partial", "retired", "conflict", "symlink", "directory", "valid"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "backbar.yaml")
			kind, project := "unknown", ""
			switch name {
			case "partial":
				write(t, file, "name: roster\n", 0644)
			case "retired":
				write(t, file, standaloneApp+"browser: own\n", 0644)
			case "conflict":
				write(t, file, standaloneApp, 0644)
				write(t, filepath.Join(dir, "app.yaml"), "name: other\n", 0644)
			case "symlink":
				outside := filepath.Join(t.TempDir(), "backbar.yaml")
				write(t, outside, standaloneApp, 0644)
				if err := os.Symlink(outside, file); err != nil {
					t.Skip(err)
				}
			case "directory":
				if err := os.Mkdir(file, 0755); err != nil {
					t.Fatal(err)
				}
			case "valid":
				write(t, file, standaloneApp, 0644)
				kind, project = "app", "roster"
			}
			code, env, raw := cli(t, "context", "--dir", dir)
			if code != 0 || get(env, "result", "project_type") != kind || get(env, "result", "name") != project {
				t.Fatal(raw)
			}
		})
	}
}
