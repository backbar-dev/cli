package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/backbar-dev/cli/internal/repo"
)

func TestRepositoryQueries(t *testing.T) {
	script, err := filepath.Abs("testdata/hostile.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fsmonitor", "filter", "filterproc", "ext", "sshcmd", "uploadpack", "includeif", "pager", "diffext", "gpgprog", "replace"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			initRepo(t, dir)
			write(t, filepath.Join(dir, "README.md"), "original\n", 0600)
			run(t, dir, "git", "add", "README.md")
			run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
			marker := filepath.Join(t.TempDir(), "called")
			t.Setenv("QUERY_MARKER", marker)
			run(t, dir, "sh", script, name)
			if name == "filter" || name == "filterproc" {
				// Positive control on the disposable fixture only. A change
				// in size alone would let ordinary Git skip the filter.
				control := exec.CommandContext(t.Context(), "git", "status", "--porcelain")
				control.Dir = dir
				control.Env = append(os.Environ(), gitEnv()...)
				_ = control.Run()
				if err := os.Remove(marker); err != nil {
					t.Fatalf("fixture did not exercise the filter: %v", err)
				}
			}
			sig := "N"
			if name == "gpgprog" {
				sig = "E"
			}
			for _, args := range [][]string{{"status", "--local"}, {"status"}, {"context"}, {"doctor", "--local"}} {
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
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatalf("checkout ran a program during %v (%v)", args, err)
				}
			}
		})
	}
}

func TestUnsupportedGitNeverReadsTheCheckout(t *testing.T) {
	bin, project := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	log := filepath.Join(bin, "calls")
	t.Setenv("QUERY_LOG", log)
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
case "$*" in
  *--version) printf '%s\n' "$FIXTURE_VERSION" ;;
  *) echo "$*" >> "$QUERY_LOG"; pwd ;;
esac
`, 0700)
	for _, version := range []string{"git version 2.35.1", "git version abc", ""} {
		t.Setenv("FIXTURE_VERSION", version)
		info, err := repo.Detect(t.Context(), project)
		if err != nil || info.IsGit {
			t.Fatalf("discovery with %q: %+v %v", version, info, err)
		}
	}
	if b, err := os.ReadFile(log); !os.IsNotExist(err) {
		t.Fatalf("unexpected calls: %s %v", b, err)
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
