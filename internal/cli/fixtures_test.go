package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The integration tests run backbar in-process against fixture repositories
// built in a temporary directory, and against a fake ssh (testdata/fake-ssh)
// that answers from numbered fixture files and logs every call. No test
// touches a real server or the network.

func gitEnv() []string {
	// A checkout or commit hook may already have exported Git paths.
	// Keep fixture writes, including index updates, inside the test.
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GIT_") {
			env = append(env, item)
		}
	}
	return append(env,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
	)
}

func run(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// commitAll commits everything and pushes to a bare origin, creating it on
// first use. It returns the commit.
func commitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	run(t, dir, "git", "add", "-A")
	run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "-m", msg)
	origin := dir + ".origin.git"
	if _, err := os.Stat(origin); err != nil {
		run(t, filepath.Dir(dir), "git", "init", "-q", "--bare", "-b", "main", origin)
		run(t, dir, "git", "remote", "add", "origin", origin)
	}
	run(t, dir, "git", "push", "-q", "origin", "main")
	return run(t, dir, "git", "rev-parse", "HEAD")
}

func initRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "git", "init", "-q", "-b", "main")
}

// serverFixture is a server repo with a fake scaffold whose check scripts pass
// unless failCheck names one.
func serverFixture(t *testing.T, failCheck string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "server")
	initRepo(t, dir)
	write(t, filepath.Join(dir, "docker-compose.yml"), "include: []\n", 0o644)
	write(t, filepath.Join(dir, "apps", "web", "web.caddy"), "# route\n", 0o644)
	write(t, filepath.Join(dir, ".scaffold-server.yml"), "secrets_sops: true\n", 0o644)
	write(t, filepath.Join(dir, "ansible", "inventory.yml"), `all:
  children:
    servers:
      hosts:
        fixture:
          ansible_host: 192.0.2.10
          deploy_restricted_mode: true
          notify_ntfy_token_name_only: this-value-must-never-be-printed
`, 0o644)
	for _, s := range []string{"check-server-files.sh", "check-inventory.sh", "check-generated-sync.sh"} {
		body := "#!/usr/bin/env bash\necho \"" + s + " ran with SERVER_ROOT=${SERVER_ROOT:+set}\"\n"
		if s == failCheck {
			body += "echo 'drift found' >&2\nexit 1\n"
		}
		write(t, filepath.Join(dir, "scaffold", "scripts", "server", s), body, 0o755)
	}
	write(t, filepath.Join(dir, "scaffold", "scripts", "server", "setup.sh"),
		"#!/usr/bin/env bash\necho 'Step 4 (a person): buy the server.'\nexit 3\n", 0o755)
	commitAll(t, dir, "server fixture")
	return dir
}

func starterDeclaration(name string) string {
	return strings.Replace(standaloneApp, `"roster" # project name`, name, 1)
}

func appFixture(t *testing.T, initialised bool, makefile string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	initRepo(t, dir)
	name := "starterapp"
	if initialised {
		name = "rota"
	}
	write(t, filepath.Join(dir, "backbar.yaml"), starterDeclaration(name), 0o644)
	write(t, filepath.Join(dir, "go.mod"), "module example.invalid/app\n", 0o644)
	write(t, filepath.Join(dir, "Makefile"), makefile, 0o644)
	// init.sh records its arguments and proves its stdin is not a terminal:
	// read returns at once on /dev/null.
	write(t, filepath.Join(dir, "scripts", "init.sh"), `#!/usr/bin/env bash
echo "init.sh args: $*"
if read -r line; then echo "stdin had input"; else echo "stdin is empty"; fi
sed -i.bak 's/^name: starterapp$/name: rota/' backbar.yaml && rm -f backbar.yaml.bak
`, 0o755)
	commitAll(t, dir, "app fixture")
	return dir
}

// fakeSSH installs the fake ssh with the given answers, one per call. Each
// answer is the output; an answer starting "EXIT:<n>\n" sets the exit code.
// It returns the log file the fake writes.
func fakeSSH(t *testing.T, answers ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i, a := range answers {
		code := "0"
		if strings.HasPrefix(a, "EXIT:") {
			first, rest, _ := strings.Cut(a, "\n")
			code, a = strings.TrimPrefix(first, "EXIT:"), rest
		}
		write(t, filepath.Join(dir, fmt.Sprintf("%d.out", i+1)), a, 0o644)
		write(t, filepath.Join(dir, fmt.Sprintf("%d.exit", i+1)), code, 0o644)
	}
	bin, err := filepath.Abs("testdata/fake-ssh")
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls.log")
	t.Setenv("BACKBAR_SSH", bin)
	t.Setenv("FAKE_SSH_DIR", dir)
	t.Setenv("FAKE_SSH_LOG", log)
	t.Setenv("FAKE_SSH_KNOWN", "fixture-admin")
	t.Setenv("BACKBAR_SSH_ALIAS", "")
	return log
}

// probeAnswer is what ProbeScript prints on a healthy release-tree server.
func probeAnswer(live, active, result, extra string) string {
	return fmt.Sprintf(`backbar_probe=1
deploy_link=/opt/deploy-releases/%[1]s
release_commit=%[1]s
release_scaffold=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
release_exported=2026-12-06T00:00:00Z
unit_ActiveState=%[2]s
unit_Result=%[3]s
unit_ExecMainStatus=0
unit_ExecMainExitTimestamp=Sun 2026-12-06 00:00:00 UTC
sudo=1
last_deployed=%[1]s
held=
site_applied=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
conformance={"checked": 12, "failed": 1, "inventory": true, "markers": [], "results": [{"timer": "backup.timer", "status": "fail", "detail": "x"}, {"timer": "aide.timer", "status": "ok", "detail": ""}], "time": 1765000000}
deploy_line=vps-deploy-probes: 9 site(s) answered as their access rules declare.
%[4]s
backbar_probe_end=1
`, live, active, result, extra)
}

// cli runs backbar in-process and decodes its JSON envelope.
func cli(t *testing.T, args ...string) (int, map[string]any, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := Main(append([]string{"--json"}, args...), &out, &errw)
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("backbar %v printed no JSON: %v\nstdout: %s\nstderr: %s", args, err, out.String(), errw.String())
	}
	return code, env, out.String()
}

func errCode(env map[string]any) string {
	e, _ := env["error"].(map[string]any)
	if e == nil {
		return ""
	}
	return e["code"].(string)
}

func get(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}
