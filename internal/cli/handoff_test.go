package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/backbar/declaration"
)

// Mark execution even if the CLI suppresses the command's output.
func executableApp(t *testing.T, dir string) {
	t.Helper()
	write(t, filepath.Join(dir, "go.mod"), "module example.invalid/app\n", 0644)
	write(t, filepath.Join(dir, "Makefile"), "ci:\n\ttouch ran\n", 0644)
	write(t, filepath.Join(dir, "scripts/init.sh"), "touch ran\n", 0755)
}

func refusedHandoff(t *testing.T, root, dir string) {
	t.Helper()
	code, lint, raw := cli(t, "lint", "--dir", root)
	message, _ := get(lint, "error", "message").(string)
	if code != 1 || errCode(lint) != "CHECKS_FAILED" || message == "" {
		t.Fatal(raw)
	}
	for _, cmd := range []string{"check", "init", "init --plan"} {
		args := append(strings.Fields(cmd), "--dir", dir)
		code, env, raw := cli(t, args...)
		if code != 1 || errCode(env) != "CHECKS_FAILED" || get(env, "error", "message") != message {
			t.Errorf("%s did not report lint's error: %s", cmd, raw)
		}
		if cmd == "check" {
			if steps, ok := get(env, "result", "steps").([]any); !ok || len(steps) != 0 {
				t.Errorf("expected an empty step list: %s", raw)
			}
		} else if get(env, "result", "action") != "none" {
			t.Errorf("expected no handoff: %s", raw)
		}
		var out bytes.Buffer
		if Main(args, &out, &out) != 1 || !strings.Contains(out.String(), message) {
			t.Errorf("%s: %s", cmd, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "ran")); !os.IsNotExist(err) {
		t.Fatal("the CLI ran project code despite lint refusing the declaration")
	}
}

func TestInvalidDeclarationStopsProjectCommands(t *testing.T) {
	for name, body := range map[string]string{
		"uninitialised": "name: starterapp\n",
		"syntax":        "name: roster\nsite: [\n",
		"retired":       standaloneApp + "browser: own\n",
		"size":          standaloneApp + strings.Repeat("#", declaration.MaxFileBytes),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			executableApp(t, dir)
			write(t, filepath.Join(dir, "backbar.yaml"), body, 0644)
			refusedHandoff(t, dir, dir)
		})
	}
}

func TestDeclarationAtGitBoundary(t *testing.T) {
	parent := t.TempDir()
	executableApp(t, parent)
	write(t, filepath.Join(parent, "backbar.yaml"), "name: starterapp\n", 0644)
	child := filepath.Join(parent, "child")
	initRepo(t, child)
	write(t, filepath.Join(child, "file"), "", 0644)
	for _, cmd := range []string{"init", "check"} {
		if code, env, raw := cli(t, cmd, "--dir", child); code != 2 || errCode(env) != "WRONG_REPO_KIND" {
			t.Fatal(raw)
		}
	}
	if _, err := os.Stat(filepath.Join(parent, "ran")); !os.IsNotExist(err) {
		t.Fatal("executed a command above the Git root")
	}

	executableApp(t, child)
	write(t, filepath.Join(child, "backbar.yaml"), "name: starterapp\n", 0644)
	commitAll(t, child, "a project with a partial declaration")
	wt := filepath.Join(t.TempDir(), "worktree")
	run(t, child, "git", "worktree", "add", "--detach", wt, "HEAD")
	refusedHandoff(t, wt, filepath.Join(wt, "scripts"))
}

func TestDeclarationPathVariants(t *testing.T) {
	for _, kind := range []string{"directory", "linked", "loop", "missing target", "case app", "case backbar", "legacy folder", "legacy link"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			executableApp(t, dir)
			current := filepath.Join(dir, "backbar.yaml")
			legacy := filepath.Join(dir, "app.yaml")
			link := func(target, file string) {
				t.Helper()
				if err := os.Symlink(target, file); err != nil {
					t.Skip(err)
				}
			}
			switch kind {
			case "directory":
				if err := os.Mkdir(current, 0755); err != nil {
					t.Fatal(err)
				}
			case "linked", "legacy link":
				target := filepath.Join(t.TempDir(), "linked.yaml")
				write(t, target, standaloneApp, 0644)
				if kind == "linked" {
					link(target, current)
				} else {
					link(target, legacy)
					write(t, current, standaloneApp, 0644)
				}
			case "loop", "missing target":
				target := "backbar.yaml"
				if kind == "missing target" {
					target = "missing.yaml"
				}
				link(target, current)
				write(t, legacy, "name: starterapp\n", 0644)
			case "case app", "case backbar":
				variant, other := "APP.YAML", current
				if kind == "case backbar" {
					variant, other = "Backbar.yaml", legacy
				}
				write(t, filepath.Join(dir, variant), standaloneApp, 0644)
				write(t, other, standaloneApp, 0644)
				if _, err := os.Stat(filepath.Join(dir, strings.ToLower(variant))); os.IsNotExist(err) {
					t.Skip("the filesystem treats these as different names")
				}
			case "legacy folder":
				write(t, current, standaloneApp, 0644)
				if err := os.Mkdir(legacy, 0755); err != nil {
					t.Fatal(err)
				}
			}
			refusedHandoff(t, dir, dir)
		})
	}
}

// Circuit treats a dangling legacy sibling as absent. Neither that case nor
// an app still using its legacy file should disable a valid handoff.
func TestHandoffWithOneDeclaration(t *testing.T) {
	for _, kind := range []string{"current", "legacy", "dangling", "invalid with dangling"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			executableApp(t, dir)
			legacy := filepath.Join(dir, "app.yaml")
			switch kind {
			case "legacy":
				write(t, legacy, "name: starterapp\n", 0644)
			default:
				if strings.Contains(kind, "dangling") {
					if err := os.Symlink("missing.yaml", legacy); err != nil {
						t.Skip(err)
					}
				}
				if kind == "invalid with dangling" {
					write(t, filepath.Join(dir, "backbar.yaml"), "name: starterapp\n", 0644)
					refusedHandoff(t, dir, dir)
					return
				}
				write(t, filepath.Join(dir, "backbar.yaml"), starterDeclaration("starterapp"), 0644)
			}
			for _, cmd := range []string{"init", "check"} {
				code, _, raw := cli(t, cmd, "--dir", dir)
				if code != 0 {
					t.Fatal(raw)
				}
				if err := os.Remove(filepath.Join(dir, "ran")); err != nil {
					t.Errorf("%s did not run: %v", cmd, err)
				}
			}
		})
	}
}

// With no writer attached, opening the pipe for reading would block.
func TestNamedPipeIsNotADeclaration(t *testing.T) {
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skip("mkfifo is unavailable")
	}
	dir := t.TempDir()
	executableApp(t, dir)
	t.Chdir(dir)
	run(t, dir, "mkfifo", "backbar.yaml")
	for _, cmd := range []string{"lint", "check", "init"} {
		code, env, raw := cli(t, cmd)
		if code != 1 || errCode(env) != "CHECKS_FAILED" || get(env, "error", "message") != "backbar.yaml must be a regular file" {
			t.Fatal(raw)
		}
	}
}
