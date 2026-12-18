package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/backbar-dev/cli/internal/repo"
)

func isolateGitSettings(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("HOME", t.TempDir())
}
func TestRepositoryQueries(t *testing.T) {
	isolateGitSettings(t)
	script, err := filepath.Abs("testdata/hostile.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"fsmonitor", "filter", "filterproc", "ext", "sshcmd", "uploadpack", "includeif", "pager",
		"diffext", "gpgprog", "replace", "sshcmdgh", "insteadof", "include", "editor", "textconv",
		"altrefs", "cred", "protofile", "hooks", "askpass", "gitfile", "submod", "envs",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			initRepo(t, dir)
			write(t, filepath.Join(dir, "README.md"), "original\n", 0600)
			run(t, dir, "git", "add", "README.md")
			run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
			marker := filepath.Join(t.TempDir(), "called")
			t.Setenv("QUERY_MARKER", marker)
			run(t, dir, "sh", script, name)
			var transportLog string
			switch name {
			case "envs":
				hook := filepath.Join(dir, ".git", "marker")
				other := filepath.Join(filepath.Dir(marker), "other")
				t.Setenv("GIT_DIR", other)
				t.Setenv("GIT_EXEC_PATH", other)
				t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor'='"+hook+"' 'core.pager'='"+hook+"'")
				t.Setenv("GIT_CONFIG_COUNT", "1")
				t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
				t.Setenv("GIT_CONFIG_VALUE_0", hook)
				for _, key := range []string{"GIT_EXTERNAL_DIFF", "GIT_PAGER", "PAGER", "GIT_SSH_COMMAND", "GIT_ASKPASS", "EDITOR"} {
					t.Setenv(key, hook)
				}
			case "askpass", "cred", "sshcmdgh", "insteadof":
				// Keep Git's URL handling, but replace both network transports.
				bin := t.TempDir()
				real, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("REAL_GIT", real)
				t.Setenv("FAKE_TRANSPORTS", bin)
				transportLog = filepath.Join(bin, "log")
				write(t, filepath.Join(bin, "git"), `#!/bin/sh
exec "$REAL_GIT" --exec-path="$FAKE_TRANSPORTS" "$@"
`, 0700)
				// The helper must not see any checkout credential settings.
				write(t, filepath.Join(bin, "git-remote-https"), `#!/bin/sh
echo called >> "$FAKE_TRANSPORTS/log"
if "$REAL_GIT" config --get-regexp '^(credential[.]helper|core[.]askpass)$' >/dev/null; then
  echo leaked >> "$QUERY_MARKER"
fi
exit 1
`, 0700)
				write(t, filepath.Join(bin, "ssh"), `#!/bin/sh
echo called >> "$FAKE_TRANSPORTS/log"
exit 1
`, 0700)
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			case "filter", "filterproc", "gitfile", "submod":
				// Verify ordinary Git would invoke the callback on this fixture.
				control := exec.CommandContext(t.Context(), "git", "status", "--porcelain")
				control.Dir = dir
				control.Env = gitEnv()
				_ = control.Run()
				if err := os.Remove(marker); err != nil {
					t.Fatalf("fixture did not exercise the callback: %v", err)
				}
			}
			sig := "N"
			if name == "gpgprog" {
				sig = "E"
			}
			for _, args := range [][]string{{"status", "--local"}, {"status", "--offline"}, {"status"}, {"context"}, {"doctor", "--local"}} {
				code, env, raw := cli(t, append(args, "--dir", dir)...)
				if get(env, "result", "repo", "is_git") != true || (code != 0 && args[0] != "doctor") {
					t.Fatal(raw)
				}
				if args[0] == "status" {
					local := get(env, "result", "local").(map[string]any)
					if local["branch"] != "main" || local["dirty_files"].(float64) < 1 || local["head_signature"] != sig || local["origin_tip_source"] != "unavailable" {
						t.Fatal(raw)
					}
				}
				if transportLog != "" && args[0] == "status" {
					err := os.Remove(transportLog)
					offline := args[len(args)-1] == "--offline"
					if (offline && !os.IsNotExist(err)) || (!offline && err != nil) {
						t.Fatalf("unexpected stub transport result for %v: %v", args, err)
					}
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("checkout ran a program during %v (%v)", args, err)
				}
			}
		})
	}
}

func TestGitVersionGate(t *testing.T) {
	isolateGitSettings(t)
	bin, project := t.TempDir(), t.TempDir()
	initRepo(t, project)
	write(t, filepath.Join(project, "unfinished"), "work", 0600)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", git)
	t.Setenv("PATH", bin)
	log := filepath.Join(bin, "calls")
	t.Setenv("QUERY_LOG", log)
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
case "$*" in
  *--version) echo warning >&2; printf '%s\n' "$FIXTURE_VERSION" ;;
  *) echo "$*" >> "$QUERY_LOG"; exec "$REAL_GIT" "$@" ;;
esac
`, 0700)
	for _, tc := range []struct {
		version   string
		supported bool
	}{
		{"git version 2.35.1", false}, {"git version 2.35.9", false},
		{"git version 2.35.9 (Apple Git-1)", false}, {"git version 2.36.0.rc1", false},
		{"git version 2.36.0\nextra line", false}, {"git version 2.36", false}, {"git version 1.99.0", false},
		{"git version abc", false}, {"garbage", false}, {"", false},
		{"git version 2.36.0", true}, {"git version 2.36.0.windows.1", true}, {"git version 3.0.0", true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			t.Setenv("FIXTURE_VERSION", tc.version)
			doc, _ := runDoctor(t.Context(), project, "", true)
			want := "fail"
			if tc.supported {
				want = "ok"
			}
			if !slices.ContainsFunc(doc.Checks, func(c Check) bool { return c.Name == "tool:git" && c.Status == want }) || doc.Repo.IsGit != tc.supported {
				t.Fatalf("doctor: %+v", doc)
			}
			code, env, raw := cli(t, "status", "--offline", "--dir", project)
			if tc.supported {
				if code != 0 || get(env, "result", "local", "dirty_files") != float64(1) {
					t.Fatal(raw)
				}
			} else if code == 0 || errCode(env) != "PREREQ_MISSING" {
				t.Fatal(raw)
			}
			err := os.Remove(log)
			if (tc.supported && err != nil) || (!tc.supported && !os.IsNotExist(err)) {
				t.Fatalf("unexpected checkout query result: %v", err)
			}
		})
	}
}

func TestDiscoverySkipsPipes(t *testing.T) {
	for _, name := range []string{"Makefile", "ansible/inventory.yml", "ansible/hosts"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(path, 0600); err != nil {
				t.Fatal(err)
			}
			done := make(chan bool, 1)
			go func() {
				if name == "Makefile" {
					done <- len(makeTargets(dir)) == 0
					return
				}
				_, err := repo.ReadHost(dir)
				done <- err == repo.ErrNoInventory
			}()
			select {
			case ok := <-done:
				if !ok {
					t.Fatal("accepted pipe")
				}
			case <-time.After(3 * time.Second):
				if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					f.Close()
				}
				t.Fatal("discovery blocked on " + name)
			}
		})
	}
}

func TestEffectiveSigningSettings(t *testing.T) {
	dir, conf := t.TempDir(), t.TempDir()
	initRepo(t, dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(conf, "global"))
	t.Setenv("SSH_AUTH_SOCK", "")
	write(t, filepath.Join(conf, "global"), "[include]\n path = signing\n", 0600)
	write(t, filepath.Join(conf, "signing"), "[gpg]\n format = ssh\n[user]\n signingKey = ssh-ed25519 fixture\n[commit]\n gpgSign = true\n", 0600)
	for _, want := range []bool{true, false} {
		if !want {
			run(t, dir, "git", "config", "commit.gpgsign", "false")
		}
		if signingConfigured(t.Context(), dir) != want {
			t.Fatalf("context did not respect signing=%v", want)
		}
		results := make(map[string]string)
		signingChecks(t.Context(), repo.Info{Root: dir, Kind: repo.Server}, func(c Check) { results[c.Name] = c.Status })
		if (results["signing:commit.gpgsign"] == "ok") != want || results["signing:gpg.format"] != "ok" || results["signing:key"] != "ok" {
			t.Fatalf("doctor with signing=%v: %v", want, results)
		}
	}
}

func TestStatusFailureNeverMeansClean(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	write(t, filepath.Join(dir, "work"), "unfinished", 0600)
	t.Setenv("TMPDIR", filepath.Join(dir, "missing"))
	result, err := runStatus(t.Context(), dir, "", "main", true, true)
	if err == nil || result.Local.OriginTipSource != "" {
		t.Fatalf("unavailable status: %+v %v", result, err)
	}
}

func TestStatusPreservesPathAndLocalExclusions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "trailing space ")
	initRepo(t, dir)
	file := filepath.Join(dir, "task")
	write(t, file, "keep", 0600)
	run(t, dir, "git", "add", "task")
	run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	run(t, dir, "git", "config", "core.filemode", "false")
	if err := os.Chmod(file, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".git/info/exclude"), "local-only\n", 0600)
	write(t, filepath.Join(dir, "local-only"), "ignored", 0600)
	for want := 0; want < 2; want++ {
		if want == 1 {
			write(t, file, "change", 0700)
		}
		got, err := runStatus(t.Context(), dir, "", "main", true, true)
		if err != nil || filepath.Base(got.Repo.Root) != "trailing space " || got.Local.DirtyFiles != want {
			t.Fatalf("want %d changed files, got %+v %v", want, got, err)
		}
	}
}

func TestStatusCountsStagedGitlink(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "fixture")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	run(t, dir, "git", "update-index", "--add", "--cacheinfo", "160000,"+head+",scaffold")
	got, err := runStatus(t.Context(), dir, "", "main", true, true)
	if err != nil || got.Local.DirtyFiles != 1 {
		t.Fatalf("staged pointer update: %+v %v", got, err)
	}
}

func TestScratchInsideCheckoutDoesNotCountAsWork(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "fixture")
	nested := filepath.Join(dir, "tmp")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct{ from, tmp string }{
		{dir, dir}, {dir, nested}, {dir, "tmp"}, {nested, dir},
	} {
		t.Setenv("TMPDIR", tc.tmp)
		got, err := runStatus(t.Context(), tc.from, "", "main", true, true)
		if err != nil || got.Local.DirtyFiles != 0 {
			t.Errorf("temp in %+v: %+v %v", tc, got.Local, err)
		}
	}
}

func TestStatusRejectsPipeIndexPromptly(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	run(t, dir, "git", "remote", "add", "origin", "https://github.com/example/repo")
	marker := filepath.Join(t.TempDir(), "contacted")
	bin := t.TempDir()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", real)
	t.Setenv("QUERY_MARKER", marker)
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
case " $* " in
 *" ls-remote "*) echo contacted >>"$QUERY_MARKER"; exit 1 ;;
 *) exec "$REAL_GIT" "$@" ;;
esac
`, 0700)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := syscall.Mkfifo(filepath.Join(dir, ".git", "index"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, local := range []bool{true, false} {
		result, err := runStatus(ctx, dir, "", "main", local, false)
		if ctx.Err() != nil || err == nil || !result.Repo.IsGit {
			t.Fatalf("pipe index: %+v %v context %v", result, err, ctx.Err())
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("attempted transport before rejecting pipe")
		}
	}
}

func TestStatusRequiresWorkingTree(t *testing.T) {
	for _, name := range []string{"plain directory", "broken config", "first version failed"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if name != "plain directory" {
				initRepo(t, dir)
			}
			write(t, filepath.Join(dir, "dirty"), "unfinished", 0600)
			switch name {
			case "broken config":
				write(t, filepath.Join(dir, ".git", "config"), "[broken\n", 0600)
			case "first version failed":
				bin := t.TempDir()
				real, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				t.Setenv("REAL_GIT", real)
				t.Setenv("FIRST_GIT", filepath.Join(bin, "first"))
				write(t, filepath.Join(bin, "git"), `#!/bin/sh
case "$*" in
 *--version) if [ ! -e "$FIRST_GIT" ]; then : >"$FIRST_GIT"; exit 1; fi ;;
esac
exec "$REAL_GIT" "$@"
`, 0700)
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			got, err := runStatus(t.Context(), dir, "", "main", true, true)
			if err == nil || got.Local.OriginTipSource != "" {
				t.Fatalf("reported status for %s: %+v", name, got)
			}
		})
	}
}

func TestStatusRejectsLinkedMetadata(t *testing.T) {
	for _, rel := range []string{"index", "info/exclude"} {
		t.Run(rel, func(t *testing.T) {
			dir := t.TempDir()
			initRepo(t, dir)
			write(t, filepath.Join(dir, "task"), "pending", 0600)
			run(t, dir, "git", "add", "task")
			from := filepath.Join(dir, ".git", rel)
			if rel == "info/exclude" {
				if err := os.MkdirAll(filepath.Dir(from), 0700); err != nil {
					t.Fatal(err)
				}
				write(t, from, "ignored\n", 0600)
			}
			target := filepath.Join(t.TempDir(), "file")
			if err := os.Rename(from, target); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, from); err != nil {
				t.Fatal(err)
			}
			if _, err := runStatus(t.Context(), dir, "", "main", true, true); err == nil {
				t.Fatal("accepted a symlink to valid Git data")
			}
		})
	}
}

func TestFixtureGitEnvironment(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "index")
	t.Setenv("GIT_INDEX_FILE", outside)
	dir := t.TempDir()
	initRepo(t, dir)
	write(t, filepath.Join(dir, "task"), "pending", 0600)
	run(t, dir, "git", "add", "task")
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("fixture escaped to %q: %v", outside, err)
	}
}

func TestStatusUsesWorktreeIndexAndCommonExclusions(t *testing.T) {
	dir, linked := t.TempDir(), filepath.Join(t.TempDir(), "linked")
	initRepo(t, dir)
	run(t, dir, "git", "commit", "--allow-empty", "-qm", "base")
	run(t, dir, "git", "worktree", "add", "-q", "-b", "linked", linked)
	if err := os.MkdirAll(filepath.Join(dir, ".git", "info"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".git", "info", "exclude"), "ignored\n", 0600)
	write(t, filepath.Join(linked, "ignored"), "excluded", 0600)
	write(t, filepath.Join(linked, "task"), "staged", 0600)
	run(t, linked, "git", "add", "task")
	for root, want := range map[string]int{dir: 0, linked: 1} {
		got, err := runStatus(t.Context(), root, "", "main", true, true)
		if err != nil || got.Local.DirtyFiles != want {
			t.Fatalf("worktree %s expected %d got %+v %v", root, want, got, err)
		}
	}
}
