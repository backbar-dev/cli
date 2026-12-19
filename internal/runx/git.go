package runx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/backbar-dev/cli/internal/localfile"
)

const localGitTimeout = 2 * time.Second

var gitVersion = regexp.MustCompile(`^git version ([0-9]+)\.([0-9]+)\.[0-9]+(\.windows\.[0-9]+| \(Apple Git-[0-9.]+\))?$`)

// SupportedGit requires Boolean core.fsmonitor support. Older Git can
// interpret "false" as the name of an executable.
func SupportedGit(version string) bool {
	m := gitVersion.FindStringSubmatch(version)
	if m == nil {
		return false
	}
	major, err := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	return err == nil && err2 == nil && (major > 2 || major == 2 && minor >= 36)
}

// An in-tree TMPDIR must not make status count its own Git directory.
func gitScratch(dir string) (string, error) {
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	tmp, err = filepath.EvalSymlinks(tmp)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(dir, tmp); err == nil && filepath.IsLocal(rel) {
		tmp = "/tmp"
	}
	return os.MkdirTemp(tmp, "backbar-git-")
}

// gitOutput is only for the CLI's read-only queries. Commands that a user
// explicitly runs through a project's Makefile keep their usual environment.
func gitOutput(ctx context.Context, dir string, timeout time.Duration, extra []string, args ...string) (string, bool) {
	// Git opens HEAD, config and other metadata even during discovery,
	// before we know the worktree paths. A pipe must not stall a query.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	safe := []string{"--no-pager", "--no-optional-locks",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.sshCommand=false", "-c", "protocol.allow=never",
		"-c", "diff.external=", "-c", "gpg.program=false"}
	cmd := exec.CommandContext(ctx, "git", append(safe, args...)...)
	cmd.Dir = dir
	for _, s := range os.Environ() {
		if !strings.HasPrefix(s, "GIT_") {
			cmd.Env = append(cmd.Env, s)
		}
	}
	// The macOS Git launcher may write a cache before discovery has
	// determined the project root. Keep that cache out of the checkout.
	cmd.Env = append(cmd.Env, "TMPDIR=/tmp", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0")
	cmd.Env = append(cmd.Env, extra...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return strings.TrimSuffix(string(out), "\n"), err == nil
}

func isolatedEnv(extra []string) []string {
	return append(extra, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

func isolatedGit(ctx context.Context, dir string, extra []string, args ...string) (string, bool) {
	return gitOutput(ctx, dir, localGitTimeout, isolatedEnv(extra), args...)
}

// GitVersion reads Git's version on stdout and checks whether the
// executable supports safe read-only queries. Ignore warnings on stderr.
func GitVersion(ctx context.Context, dir string) (string, bool) {
	version, ok := isolatedGit(ctx, dir, nil, "--version")
	return version, ok && SupportedGit(version)
}

// GitSigning reads the effective signing settings, including any global
// defaults and conditional includes. Only these fixed config reads use the
// user's settings. No signer, verifier or command from the config runs.
func GitSigning(ctx context.Context, dir string) (enabled bool, format, key string) {
	// All three settings share one budget, including conditional includes.
	ctx, cancel := context.WithTimeout(ctx, localGitTimeout)
	defer cancel()
	if _, ok := GitVersion(ctx, dir); !ok {
		return false, "", ""
	}
	var env []string
	for _, name := range []string{"GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_GLOBAL"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	get := func(args ...string) string {
		value, ok := gitOutput(ctx, dir, localGitTimeout, env, append([]string{"config", "--includes"}, args...)...)
		if !ok {
			return ""
		}
		return value
	}
	return get("--bool", "--get", "commit.gpgsign") == "true", get("--get", "gpg.format"), get("--get", "user.signingkey")
}

// Git restricts in-repository queries to metadata. Neither file conversion,
// signature verification nor a transport belongs in an untrusted checkout.
func Git(ctx context.Context, dir string, args ...string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	switch args[0] {
	case "rev-parse", "symbolic-ref", "rev-list", "merge-base", "cat-file", "remote", "ls-tree":
	case "config":
		args = append([]string{"config", "--no-includes"}, args[1:]...)
	default:
		return "", false
	}
	if _, ok := GitVersion(ctx, dir); !ok {
		return "", false
	}
	return isolatedGit(ctx, dir, nil, args...)
}

var oid = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// ValidObjectID accepts a complete SHA-1 or SHA-256 object name.
func ValidObjectID(name string) bool { return oid.MatchString(name) }

// GitRef reads a single exact ref. An absent ref is a successful empty
// listing. A failed version check or a failed lookup is an error.
func GitRef(ctx context.Context, dir, ref string) (string, bool) {
	if !strings.HasPrefix(ref, "refs/") || !filepath.IsLocal(ref) || filepath.Clean(ref) != ref || strings.ContainsAny(ref, "*?[\\") {
		return "", false
	}
	// Git silently skips some broken loose refs (including FIFOs). A
	// successful empty listing alone cannot prove that a branch is unborn.
	common, ok := Git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok || !filepath.IsAbs(common) {
		return "", false
	}
	// Packed refs belong to the common Git directory, even in a linked
	// worktree. A device here can look like an empty file to Git.
	if packed, err := localfile.Open(filepath.Join(common, "packed-refs")); err == nil {
		packed.Close()
	} else if !os.IsNotExist(err) {
		return "", false
	}
	st, err := os.Lstat(filepath.Join(common, ref))
	loose := err == nil && st.Mode().IsRegular()
	if err == nil {
		if !loose && !st.IsDir() {
			return "", false
		}
	} else if !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
		// An existing ref such as origin/topic precludes origin/topic/sub.
		return "", false
	}
	line, ok := isolatedGit(ctx, dir, nil, "for-each-ref", "--format=%(refname) %(objectname)", "--count=1", "--", ref)
	if !ok || line == "" {
		return "", ok && !loose
	}
	name, hash, found := strings.Cut(line, " ")
	if !found || !ValidObjectID(hash) {
		return "", false
	}
	// The argument also matches refs under the named directory.
	if strings.HasPrefix(name, ref+"/") {
		return "", !loose
	}
	return hash, name == ref
}

// GitHead identifies an unborn branch only after Git both names that
// branch and reports that it has no ref. A detached HEAD needs a commit.
func GitHead(ctx context.Context, dir string) (branch, head string, ok bool) {
	if _, ok := GitVersion(ctx, dir); !ok {
		return "", "", false
	}
	branch, ok = isolatedGit(ctx, dir, nil, "branch", "--show-current")
	if !ok {
		return "", "", false
	}
	if branch != "" {
		ref := "refs/heads/" + branch
		head, ok = GitRef(ctx, dir, ref)
		if ok && head == "" {
			// An empty listing can omit a packed ref or name the wrong
			// branch. Check the symbolic target and the exact local branch.
			// Resolving HEAD as a revision could pick a tag named HEAD.
			target, named := isolatedGit(ctx, dir, nil, "symbolic-ref", "HEAD")
			listed, read := isolatedGit(ctx, dir, nil, "branch", "--list", "--format=%(refname)", "--", branch)
			ok = named && target == ref && read && listed == ""
		}
		return branch, head, ok
	}
	// An empty branch query is not proof of detachment. Resolve only
	// the exact HEAD ref, never a tag of the same name.
	head, ok = isolatedGit(ctx, dir, nil, "show-ref", "--verify", "--hash", "--", "HEAD")
	return "", head, ok && ValidObjectID(head)
}

// GitStatus uses a disposable Git directory. The working tree, objects and
// index supply data, but no checkout config is loaded. In particular, a
// filter named by .gitattributes has no configured process to start.
func GitStatus(ctx context.Context, dir, head string) (string, bool) {
	paths, ok := Git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "objects", "--absolute-git-dir", "--git-common-dir", "--show-object-format")
	p := strings.Split(paths, "\n")
	if !ok || len(p) != 4 || !filepath.IsAbs(p[0]) || !filepath.IsAbs(p[1]) || !filepath.IsAbs(p[2]) || (p[3] != "sha1" && p[3] != "sha256") {
		return "", false
	}
	// --git-path can resolve the final symlink before we can check it.
	// Linked worktrees have a private index and share info/exclude.
	index := filepath.Join(p[1], "index")
	exclude := filepath.Join(p[2], "info", "exclude")
	// An unborn branch may have no index at all.
	if st, err := os.Lstat(index); err == nil {
		if !st.Mode().IsRegular() {
			return "", false
		}
	} else if !os.IsNotExist(err) {
		return "", false
	}
	scratch, err := gitScratch(dir)
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(scratch)
	if head == "" {
		head = "ref: refs/heads/unborn"
	} else if !ValidObjectID(head) {
		return "", false
	}
	if os.Mkdir(filepath.Join(scratch, "refs"), 0700) != nil ||
		os.WriteFile(filepath.Join(scratch, "HEAD"), []byte(head+"\n"), 0600) != nil {
		return "", false
	}
	if p[3] == "sha256" {
		config := []byte("[core]\nrepositoryFormatVersion = 1\n[extensions]\nobjectFormat = sha256\n")
		if os.WriteFile(filepath.Join(scratch, "config"), config, 0600) != nil {
			return "", false
		}
	}
	env := []string{"GIT_DIR=" + scratch, "GIT_WORK_TREE=" + dir, "GIT_OBJECT_DIRECTORY=" + p[0], "GIT_INDEX_FILE=" + index}
	// Copy data, never the repository config or its commands. Preserve
	// local ignore patterns and Git's decision about executable bits.
	if b, err := localfile.Read(exclude); err == nil {
		if os.Mkdir(filepath.Join(scratch, "info"), 0700) != nil ||
			os.WriteFile(filepath.Join(scratch, "info", "exclude"), b, 0600) != nil {
			return "", false
		}
	} else if !os.IsNotExist(err) {
		return "", false
	}
	mode, ok := Git(ctx, dir, "config", "--local", "--bool", "--default=true", "--get", "core.filemode")
	if !ok || (mode != "true" && mode != "false") {
		return "", false
	}
	return isolatedGit(ctx, scratch, env, "-c", "core.filemode="+mode, "status", "--porcelain=v1", "--ignore-submodules=dirty")
}

// Only contact a GitHub origin using its literal host and repository path.
// Never let a project choose a helper, an upload-pack command, a URL
// rewrite, or an SSH program. Other origins use the local tracking ref.
var githubURL = regexp.MustCompile(`^(https://github\.com/|git@github\.com:|ssh://git@github\.com/)[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+/?$`)

// GitOrigin distinguishes an unconfigured origin from a failed local
// query. Listing names keeps unrelated config values out of the output.
func GitOrigin(ctx context.Context, dir string) (string, bool) {
	names, ok := Git(ctx, dir, "config", "--local", "--name-only", "--null", "--list")
	if !ok {
		return "", false
	}
	for name := range strings.SplitSeq(names, "\x00") {
		if name == "remote.origin.url" {
			return Git(ctx, dir, "config", "--local", "--get-all", name)
		}
	}
	return "", true
}

func GitTip(ctx context.Context, dir, remote, branch string) (string, bool) {
	if !githubURL.MatchString(remote) || strings.Contains(remote, "/..") || strings.HasSuffix(strings.TrimSuffix(remote, "/"), "/.") {
		return "", false
	}
	scratch, err := gitScratch(dir)
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(scratch)
	env := []string{"GIT_CEILING_DIRECTORIES=" + filepath.Dir(scratch)}
	if strings.HasPrefix(remote, "https://") {
		env = append(env, "GIT_ALLOW_PROTOCOL=https")
	} else {
		env = append(env, "GIT_ALLOW_PROTOCOL=ssh", "GIT_SSH_COMMAND=ssh -oBatchMode=yes -oStrictHostKeyChecking=yes -oUpdateHostKeys=no")
	}
	ref := "refs/heads/" + branch
	out, ok := gitOutput(ctx, scratch, 30*time.Second, isolatedEnv(env), "-c", "http.followRedirects=false", "ls-remote", "--refs", "--exit-code", "--", remote, ref)
	hash, name, found := strings.Cut(out, "\t")
	if !ok || !found || name != ref || !ValidObjectID(hash) {
		return "", false
	}
	return hash, true
}
