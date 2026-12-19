package cli

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"
)

// Review cases for the version gate and special files in a checkout. Keep
// all Git operations in the fixture, including the transport sentinel.
func queryFixture(t *testing.T) (string, string) {
	t.Helper()
	isolateGitSettings(t)
	root := t.TempDir()
	initRepo(t, root)
	for _, name := range []string{"a", "b", "c", "d"} {
		write(t, filepath.Join(root, name), name, 0600)
	}
	run(t, root, "git", "add", ".")
	run(t, root, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	run(t, root, "git", "remote", "add", "origin", "https://github.com/example/project")
	bin := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", git)
	t.Setenv("TRACE_DIR", bin)
	write(t, filepath.Join(bin, "git"), `#!/bin/sh
if [ -n "$FAIL_AT" ]; then
  read -r count < "$TRACE_DIR/calls"
  count=$((count+1))
  echo "$count" > "$TRACE_DIR/calls"
  if [ "$count" -eq "$FAIL_AT" ]; then
    echo "$count" > "$TRACE_DIR/fired"
    case "$FAIL_MODE" in
      fail) exit 1 ;;
      empty) exit 0 ;;
      garbage) echo 'zz zz'; exit 0 ;;
      hang) echo deadbeef; exec /bin/sleep 20 ;;
    esac
  fi
fi
case " $* " in
 *" --version "*)
    n=0
    if [ -f "$TRACE_DIR/n" ]; then read -r n < "$TRACE_DIR/n"; fi
    n=$((n+1))
    echo "$n" > "$TRACE_DIR/n"
    case "$QUERY_CASE" in
      flip2) [ "$n" -eq 2 ] && exit 1 ;;
      flip3) [ "$n" -eq 3 ] && exit 1 ;;
      flipodd) [ $((n%2)) -eq 0 ] && exit 1 ;;
      okthenfail) [ "$n" -gt 1 ] && exit 1 ;;
      escape) printf 'git version 1.0.0\033]0;title\007\033[31mred\n'; exit 0 ;;
      nonzero) echo 'git version 2.40.0'; exit 1 ;;
      stderr) echo 'git version 2.40.0' >&2; exit 0 ;;
      multiline) printf 'git version 2.40.0\nextra\n'; exit 0 ;;
      old) echo 'git version 2.35.9'; exit 0 ;;
      garbage) echo xyzzy; exit 0 ;;
      empty) exit 0 ;;
      slow) exec /bin/sleep 15 ;;
    esac ;;
 *" --show-current "*) if [ "$QUERY_CASE" = empty_branch ]; then
    echo empty_branch > "$TRACE_DIR/fired"; exit 0
    fi ;;
 *" ls-tree "*) if [ "$QUERY_CASE" = bad_oid ]; then
    printf '160000 commit \033[31mx\tscaffold\n'; exit 0
    fi ;;
 *" ls-remote "*) echo attempted >"$TRACE_DIR/transport"; exit 1 ;;
esac
if [ -n "$FAIL_QUERY" ]; then
  case " $* " in *" $FAIL_QUERY "*) exit 1 ;; esac
fi
exec "$REAL_GIT" "$@"
`, 0700)
	t.Setenv("QUERY_CASE", "")
	t.Setenv("FAIL_QUERY", "")
	t.Setenv("FAIL_AT", "")
	t.Setenv("FAIL_MODE", "")
	return root, bin
}

func TestStatusVersionFailures(t *testing.T) {
	root, bin := queryFixture(t)
	t.Setenv("PATH", bin)
	for _, name := range []string{"flip2", "flip3", "flipodd", "okthenfail", "old", "garbage", "empty", "stderr", "nonzero", "multiline", "escape", "slow"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("QUERY_CASE", name)
			write(t, filepath.Join(bin, "n"), "0\n", 0600)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			r, e := runStatus(ctx, root, "", "main", true, false)
			if e == nil || r.Local.OriginTipSource != "" || ctx.Err() != nil {
				t.Fatalf("failed git reported status: %+v, %v, context %v", r.Local, e, ctx.Err())
			}
			if _, err := os.Stat(filepath.Join(bin, "transport")); !os.IsNotExist(err) {
				t.Fatal("attempted origin query")
			}
		})
	}
}

func TestDoctorEscapedGitVersion(t *testing.T) {
	root, bin := queryFixture(t)
	t.Setenv("PATH", bin)
	t.Setenv("QUERY_CASE", "escape")
	doc, _ := runDoctor(t.Context(), root, "", true)
	var out strings.Builder
	printChecks(&out, doc)
	if strings.IndexFunc(out.String(), func(r rune) bool { return r != '\n' && !unicode.IsPrint(r) }) != -1 {
		t.Fatalf("control character reached the terminal: %q", out.String())
	}
	for _, check := range doc.Checks {
		if check.Name == "tool:git" && check.Status == "fail" && !strings.ContainsAny(check.Detail, "\x1b\a") {
			return
		}
	}
	t.Fatal("missing safe git failure")
}

func TestStatusUnbornAndDetached(t *testing.T) {
	isolateGitSettings(t)
	root := t.TempDir()
	initRepo(t, root)
	write(t, filepath.Join(root, "work"), "new", 0600)
	run(t, root, "git", "add", "work")
	r, e := runStatus(t.Context(), root, "", "main", true, true)
	if e != nil || r.Local.Branch != "main" || r.Local.Head != "" || r.Local.DirtyFiles != 1 {
		t.Fatalf("unborn: %+v %v", r.Local, e)
	}
	run(t, root, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	run(t, root, "git", "pack-refs", "--all")
	head := run(t, root, "git", "rev-parse", "HEAD")
	for _, branch := range []string{"main", ""} {
		if branch == "" {
			run(t, root, "git", "switch", "-q", "--detach", "HEAD")
		}
		r, e = runStatus(t.Context(), root, "", "main", true, true)
		if e != nil || r.Local.Branch != branch || r.Local.Head != head || r.Local.DirtyFiles != 0 {
			t.Fatalf("%q: %+v %v", branch, r.Local, e)
		}
	}
}

func TestStatusAndDoctorBoundMetadataReads(t *testing.T) {
	for _, name := range []string{
		"HEAD", "config", "packed-refs", "refs/heads/main", "refs/remotes/origin/main",
		"objects/info/alternates", "info/exclude", "info/exclude link", "index link", "index socket", ".git",
		"worktree/HEAD", "worktree/commondir", "worktree/index", "worktree/index link", "worktree/.git", "worktree/info/exclude",
	} {
		t.Run(name, func(t *testing.T) {
			root, bin := queryFixture(t)
			p := filepath.Join(root, ".git", name)
			if suffix, linked := strings.CutPrefix(name, "worktree/"); linked {
				work := filepath.Join(t.TempDir(), "linked")
				run(t, root, "git", "worktree", "add", "-q", "-b", "linked", work)
				p = filepath.Join(root, ".git/worktrees/linked", suffix)
				if suffix == "info/exclude" {
					p = filepath.Join(root, ".git", suffix)
				}
				if suffix == ".git" {
					p = filepath.Join(work, suffix)
				}
				root = work
			}
			if name == ".git" {
				p = filepath.Join(root, ".git")
			}
			if name == "index socket" {
				p = filepath.Join(root, ".git/index")
			}
			p, link := strings.CutSuffix(p, " link")
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(p, p+".fixture"); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if name == "index socket" {
				// UNIX socket names can be shorter than the test directory.
				t.Chdir(root)
				l, err := net.Listen("unix", ".git/index")
				if err != nil {
					t.Fatal(err)
				}
				defer l.Close()
			} else if link {
				target := filepath.Join(t.TempDir(), "pipe")
				if err := syscall.Mkfifo(target, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
			} else if err := syscall.Mkfifo(p, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			for _, cmd := range []string{"status", "doctor"} {
				ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
				if cmd == "status" {
					r, e := runStatus(ctx, root, "", "main", true, false)
					if e == nil || r.Local.OriginTipSource != "" {
						t.Errorf("accepted special file: %+v", r.Local)
					}
					if _, err := os.Stat(filepath.Join(bin, "transport")); !os.IsNotExist(err) {
						t.Error("origin query before checking metadata")
					}
				} else {
					_, _ = runDoctor(ctx, root, "", true)
				}
				if ctx.Err() != nil {
					t.Errorf("%s did not bound its Git reads", cmd)
				}
				cancel()
			}
		})
	}
}

// A version check can pass and the local query itself can still fail.
// No such failure authorises a transport or a guess about the commit.
func TestStatusLocalQueryFailures(t *testing.T) {
	root, bin := queryFixture(t)
	run(t, root, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
	t.Setenv("PATH", bin)
	for _, query := range []string{"--show-toplevel", "--show-current", "--git-common-dir", "for-each-ref", "cat-file", "rev-list", "--git-path", "core.filemode", "status", "--name-only", "remote.origin.url"} {
		t.Run(query, func(t *testing.T) {
			t.Setenv("FAIL_QUERY", query)
			r, e := runStatus(t.Context(), root, "", "main", true, false)
			if e == nil || r.Local.OriginTipSource != "" {
				t.Errorf("status accepted failed %s: %+v", query, r.Local)
			}
			if _, err := os.Stat(filepath.Join(bin, "transport")); !os.IsNotExist(err) {
				t.Fatal("contacted an origin after a failed local read")
			}
		})
	}
	// A transport failure after a successful local read still has an
	// explicit, labelled fallback to the local tracking ref.
	r, e := runStatus(t.Context(), root, "", "main", true, false)
	if e != nil || !r.Local.HeadIsOriginTip || r.Local.OriginTipSource != "local-ref" {
		t.Fatalf("lost local tracking ref: %+v, %v", r.Local, e)
	}
	if _, err := os.Stat(filepath.Join(bin, "transport")); err != nil {
		t.Fatal("the stub did not observe the remote query")
	}
}

func TestStatusInvalidRefIsNotUnborn(t *testing.T) {
	root, bin := queryFixture(t)
	t.Setenv("PATH", bin)
	write(t, filepath.Join(root, ".git/refs/heads/main"), "bad commit\n", 0600)
	if r, e := runStatus(t.Context(), root, "", "main", true, false); e == nil {
		t.Errorf("accepted broken HEAD: %+v", r.Local)
	}
}

func TestStatusMissingRefWithChildren(t *testing.T) {
	root, bin := queryFixture(t)
	run(t, root, "git", "update-ref", "refs/remotes/origin/topic/sub", "HEAD")
	run(t, root, "git", "update-ref", "refs/remotes/origin/other", "HEAD")
	t.Setenv("PATH", bin)
	for _, branch := range []string{"topic", "topic/sub", "other/sub"} {
		r, e := runStatus(t.Context(), root, "", branch, true, true)
		if e != nil || r.Local.HeadIsOriginTip != (branch == "topic/sub") {
			t.Errorf("%s: %+v %v", branch, r.Local, e)
		}
	}
}

func TestStatusBoundCheckoutFiles(t *testing.T) {
	for _, name := range []string{".gitignore", ".gitattributes"} {
		t.Run(name, func(t *testing.T) {
			root, bin := queryFixture(t)
			if err := syscall.Mkfifo(filepath.Join(root, name), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			// Git versions differ in which of these they try to read.
			_, _ = runStatus(ctx, root, "", "main", true, true)
			if ctx.Err() != nil {
				t.Errorf("status stalled on %s", name)
			}
		})
	}
}

func TestStatusScaffoldCommit(t *testing.T) {
	root, bin := queryFixture(t)
	scaffold := filepath.Join(root, "scaffold")
	write(t, filepath.Join(root, "docker-compose.yml"), "", 0600)
	write(t, filepath.Join(root, "apps/item"), "", 0600)
	write(t, filepath.Join(scaffold, "task"), "", 0600)
	run(t, root, "git", "add", ".")
	run(t, root, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "plain tree")
	t.Run("plain tree", func(t *testing.T) {
		t.Setenv("PATH", bin)
		r, e := runStatus(t.Context(), root, "", "main", true, true)
		if e != nil || r.Local.ScaffoldCommit != "" || r.Local.ScaffoldMoved {
			t.Errorf("reported a directory as a gitlink: %+v %v", r.Local, e)
		}
	})
	t.Run("bad object name", func(t *testing.T) {
		t.Setenv("PATH", bin)
		t.Setenv("QUERY_CASE", "bad_oid")
		if r, e := runStatus(t.Context(), root, "", "main", true, true); e == nil {
			t.Errorf("accepted untrusted scaffold hash %q", r.Local.ScaffoldCommit)
		}
	})
	initRepo(t, scaffold)
	run(t, scaffold, "git", "add", "task")
	run(t, scaffold, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	base := run(t, scaffold, "git", "rev-parse", "HEAD")
	run(t, root, "git", "rm", "--cached", "scaffold/task")
	run(t, root, "git", "update-index", "--add", "--cacheinfo", "160000,"+base+",scaffold")
	run(t, root, "git", "-c", "commit.gpgsign=false", "commit", "-qm", "gitlink")
	for _, moved := range []bool{false, true} {
		if moved {
			run(t, scaffold, "git", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "next")
		}
		r, e := runStatus(t.Context(), root, "", "main", true, true)
		if e != nil || r.Local.ScaffoldCommit != base || r.Local.ScaffoldMoved != moved {
			t.Errorf("gitlink moved %v: %+v %v", moved, r.Local, e)
		}
	}
}

// Git can silently treat a device at packed-refs as an empty list. Start
// from a real packed branch, with no loose copy left to hide the failure.
func TestStatusPackedRefs(t *testing.T) {
	for _, kind := range []string{"zero", "null", "broken link", "regular link", "directory", "pipe", "linked worktree"} {
		t.Run(kind, func(t *testing.T) {
			root, bin := queryFixture(t)
			dir := root
			if kind == "linked worktree" {
				dir = filepath.Join(t.TempDir(), "linked")
				run(t, root, "git", "worktree", "add", "-q", "-b", "linked", dir)
			}
			run(t, root, "git", "pack-refs", "--all")
			packed := filepath.Join(root, ".git", "packed-refs")
			if err := os.Rename(packed, packed+".saved"); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "directory":
				err = os.Mkdir(packed, 0700)
			case "pipe":
				err = syscall.Mkfifo(packed, 0600)
			case "regular link":
				err = os.Symlink(packed+".saved", packed)
			case "broken link":
				err = os.Symlink(packed+".missing", packed)
			case "zero":
				err = os.Symlink("/dev/zero", packed)
			default:
				err = os.Symlink(os.DevNull, packed)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			r, e := runStatus(t.Context(), dir, "", "main", true, true)
			if e == nil {
				t.Errorf("accepted unreadable packed refs: %+v", r.Local)
			}
		})
	}
}

// Vary the call number, since success during discovery cannot vouch for
// the next Git process. A successful reply may omit optional data, but
// must still identify the checked-out commit and the clean tree.
func TestStatusEarlyGitReads(t *testing.T) {
	root, bin := queryFixture(t)
	head := run(t, root, "git", "rev-parse", "HEAD")
	run(t, root, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
	// Both a missing listing and a wrong branch can look like a new
	// checkout once the branch has no loose file.
	run(t, root, "git", "pack-refs", "--all")
	t.Setenv("PATH", bin)
	for _, mode := range []string{"fail", "empty", "garbage", "hang"} {
		for n := 1; n <= 10; n++ {
			at := strconv.Itoa(n)
			t.Run(mode+"/"+at, func(t *testing.T) {
				write(t, filepath.Join(bin, "calls"), "0\n", 0600)
				t.Setenv("FAIL_AT", at)
				t.Setenv("FAIL_MODE", mode)
				fired := filepath.Join(bin, "fired")
				write(t, fired, "", 0600)
				ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
				defer cancel()
				r, e := runStatus(ctx, root, "", "main", true, true)
				if got, err := os.ReadFile(fired); err != nil || strings.TrimSpace(string(got)) != at {
					t.Fatalf("did not exercise Git call %d", n)
				}
				if ctx.Err() != nil {
					t.Fatal("unbounded Git read")
				}
				if e == nil && (mode == "fail" || mode == "hang" || r.Local.Head != head || r.Local.DirtyFiles != 0) {
					t.Errorf("accepted bad Git result: %+v", r.Local)
				}
			})
		}
	}
}

// With a packed main and a truly unborn branch, each independent HEAD
// check must still complete before we can report an empty branch.
func TestStatusConfirmsUnbornBranch(t *testing.T) {
	root, bin := queryFixture(t)
	run(t, root, "git", "pack-refs", "--all")
	run(t, root, "git", "switch", "--orphan", "draft")
	// A tag named HEAD is unrelated to this branch.
	run(t, root, "git", "update-ref", "refs/tags/HEAD", "refs/heads/main")
	t.Setenv("PATH", bin)
	if r, e := runStatus(t.Context(), root, "", "main", true, true); e != nil || r.Local.Head != "" || r.Local.Branch != "draft" {
		t.Fatalf("unborn branch: %+v, %v", r.Local, e)
	}
	t.Run("empty branch query", func(t *testing.T) {
		t.Setenv("QUERY_CASE", "empty_branch")
		if r, e := runStatus(t.Context(), root, "", "main", true, true); e == nil {
			t.Errorf("accepted a missing branch name: %+v", r.Local)
		}
		if got, err := os.ReadFile(filepath.Join(bin, "fired")); err != nil || strings.TrimSpace(string(got)) != "empty_branch" {
			t.Fatal("the empty branch reply was not exercised")
		}
	})
	for _, query := range []string{"symbolic-ref", "--list"} {
		t.Setenv("FAIL_QUERY", query)
		if _, e := runStatus(t.Context(), root, "", "main", true, true); e == nil {
			t.Errorf("unborn branch accepted after failed %s", query)
		}
	}
}
