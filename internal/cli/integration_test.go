package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/backbar-dev/cli/internal/remote"
)

func TestMain(m *testing.M) {
	checkGHAuth = false
	os.Exit(m.Run())
}

func TestStatusReadsServerThroughFixedProbe(t *testing.T) {
	dir := serverFixture(t, "")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	log := fakeSSH(t, probeAnswer(head, "inactive", "success", ""))

	code, env, raw := cli(t, "status", "--dir", dir)
	if code != 0 || errCode(env) != "" {
		t.Fatalf("status failed: %d %s", code, raw)
	}
	if got := get(env, "result", "remote", "target", "alias"); got != "fixture-admin" {
		t.Errorf("alias = %v, want fixture-admin (restricted mode adds -admin)", got)
	}
	if got := get(env, "result", "remote", "live_is_origin_tip"); got != true {
		t.Errorf("live_is_origin_tip = %v", got)
	}
	if got := get(env, "result", "remote", "state", "conformance", "failed"); got != float64(1) {
		t.Errorf("conformance failed = %v", got)
	}
	if got := get(env, "result", "remote", "host_layer_current"); got != true {
		t.Errorf("host_layer_current = %v", got)
	}
	if strings.Contains(raw, "this-value-must-never-be-printed") || strings.Contains(raw, "192.0.2.10") {
		t.Error("status printed an inventory value other than the host's name")
	}
	calls, _ := os.ReadFile(log)
	c := string(calls)
	if !strings.Contains(c, "ARG BatchMode=yes") {
		t.Error("ssh was not run in batch mode")
	}
	if !strings.Contains(c, "ARG "+strings.SplitN(remote.ProbeScript, "\n", 2)[0]) || strings.Count(c, "CALL ") != 1 {
		t.Errorf("expected exactly one call carrying the fixed probe script:\n%s", c)
	}
	if !strings.Contains(c, "STDIN-IS-TTY no") {
		t.Error("ssh had a terminal on stdin")
	}
}

func TestStatusHeldCommitCanStillBeLive(t *testing.T) {
	const commit = "c643a5a0b91b89eb326d409fd3b4e1dab9e58587"
	var out bytes.Buffer
	printStatus(&out, StatusResult{
		Local:  Local{OriginTipSource: "unavailable"},
		Remote: &Remote{State: &remote.State{LiveCommit: commit, Held: commit}},
	})
	if !strings.Contains(out.String(), "\n  held commit c643a5a0b91b\n") {
		t.Fatalf("expected the held commit without assuming a rollback, got:\n%s", out.String())
	}
}

func TestPrintStatusExplainsSignaturePresence(t *testing.T) {
	for code, want := range map[string]string{
		"E": "signature E, present but unverified by this CLI",
		"N": "signature N, none present",
	} {
		var out bytes.Buffer
		printStatus(&out, StatusResult{Local: Local{HeadSignature: code, OriginTipSource: "local-ref"}})
		if !strings.Contains(out.String(), want) {
			t.Errorf("signature %q missing from status output %q", want, out.String())
		}
	}
}

func TestStatusUnreachableIsRetryable(t *testing.T) {
	dir := serverFixture(t, "")
	fakeSSH(t, "EXIT:255\nssh: connect to host fixture port 22: Operation timed out\n")
	code, env, _ := cli(t, "status", "--dir", dir)
	if errCode(env) != "SSH_UNREACHABLE" || code != 4 || get(env, "error", "retryable") != true {
		t.Fatalf("got %d %v", code, env["error"])
	}
}

func TestUnconfiguredAliasIsRefusedNotGuessed(t *testing.T) {
	dir := serverFixture(t, "")
	log := fakeSSH(t, "")
	code, env, _ := cli(t, "status", "--dir", dir, "--ssh-alias", "someone-else")
	if errCode(env) != "SSH_ALIAS_UNKNOWN" || get(env, "error", "human_approval_required") != true || code != 2 {
		t.Fatalf("got %d %v", code, env["error"])
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Errorf("backbar connected despite the unknown alias:\n%s", b)
	}
}

func TestDeployWaitServerReachesTarget(t *testing.T) {
	dir := serverFixture(t, "")
	old := run(t, dir, "git", "rev-parse", "HEAD")
	write(t, filepath.Join(dir, "apps", "web", "web.caddy"), "# route 2\n", 0o644)
	head := commitAll(t, dir, "second")
	fakeSSH(t,
		probeAnswer(old, "activating", "success", ""),
		probeAnswer(head, "activating", "success", ""),
		probeAnswer(head, "inactive", "success", ""))
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--interval", "10ms", "--timeout", "5s")
	if code != 0 || get(env, "result", "serving") != true {
		t.Fatalf("deploy wait: %d %s", code, raw)
	}
	if !strings.Contains(raw, "local origin ref") {
		t.Errorf("missing cached ref evidence: %s", raw)
	}
	if !strings.Contains(raw, "held apps") || !strings.Contains(raw, "X-Release") {
		t.Errorf("server confirmation needs the separate app check: %s", raw)
	}
	if get(env, "result", "polls") != float64(3) || get(env, "result", "target_commit") != head {
		t.Errorf("polls/target wrong: %s", raw)
	}
	var out bytes.Buffer
	code = Main([]string{"deploy", "wait", "--dir", dir, "--timeout", "0"}, &out, &out)
	if code != 0 || !strings.Contains(out.String(), "Confirmed server commit "+head[:12]) ||
		!strings.Contains(out.String(), "HTTP not checked") || !strings.Contains(out.String(), "held apps") ||
		strings.Contains(out.String(), "serving true") {
		t.Fatalf("server record only: %d %s", code, out.String())
	}
}

func TestDeployWaitSwitchedBeforeRecorded(t *testing.T) {
	dir := serverFixture(t, "")
	old := run(t, dir, "git", "rev-parse", "HEAD")
	write(t, filepath.Join(dir, "apps", "web", "web.caddy"), "# changed\n", 0o644)
	head := commitAll(t, dir, "release B")
	// After the link switches, the previous service result can still be
	// success while the old app answers and boot recovery is outstanding.
	done := probeAnswer(head, "inactive", "success", "")
	switched := strings.Replace(done, "last_deployed="+head, "last_deployed="+old, 1)
	var status bytes.Buffer
	printStatus(&status, StatusResult{
		Local:  Local{OriginTipSource: "local-ref"},
		Remote: &Remote{State: &remote.State{ReleaseTree: true, LiveCommit: head, LastDeployed: old}},
	})
	if !strings.Contains(status.String(), "selected release "+shortSHA(head)) ||
		!strings.Contains(status.String(), "last recorded deployment "+shortSHA(old)) {
		t.Fatalf("status did not distinguish the two revisions: %s", status.String())
	}
	fakeSSH(t, switched)
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--timeout", "0")
	if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" || get(env, "result", "server", "serving") != false || get(env, "result", "serving") != false {
		t.Fatalf("link alone reported deployment: %d %s", code, raw)
	}
	want := "last recorded deployment " + shortSHA(old)
	if !strings.Contains(raw, want) {
		t.Errorf("missing previous deployment: %s", raw)
	}
	var out bytes.Buffer
	if code := Main([]string{"deploy", "wait", "--dir", dir, "--timeout", "0"}, &out, &out); code != 4 ||
		!strings.Contains(out.String(), "selected "+shortSHA(head)) || !strings.Contains(out.String(), want) {
		t.Errorf("missing deployment difference: %s", out.String())
	}
	// Even a wait shorter than the normal polling interval must see a
	// deployment that finishes after the first probe.
	fakeSSH(t, switched, done)
	code, env, raw = cli(t, "deploy", "wait", "--dir", dir, "--timeout", "2s")
	if code != 0 || get(env, "result", "polls") != float64(2) || get(env, "result", "serving") != true || strings.Contains(raw, want) {
		t.Fatalf("did not wait for the new deployment record: %d %s", code, raw)
	}
}

func TestDeployWaitHoldWhileHTTPPending(t *testing.T) {
	dir := serverFixture(t, "")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	done := probeAnswer(head, "inactive", "success", "")
	fakeSSH(t, done, strings.Replace(done, "held=\n", "held="+head+"\n", 1))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Release", "previous")
	}))
	defer srv.Close()
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--url", srv.URL, "--release", "next", "--interval", "10ms", "--timeout", "5s")
	if code != 3 || errCode(env) != "DEPLOY_HELD" || get(env, "result", "polls") != float64(2) ||
		get(env, "result", "server", "serving") != false || get(env, "result", "serving") != false {
		t.Fatalf("reported the previous poll's server result: %d %s", code, raw)
	}
	// The repeated hold stops the next run before the first HTTP request.
	var out bytes.Buffer
	code = Main([]string{"deploy", "wait", "--dir", dir, "--url", srv.URL, "--release", "next", "--timeout", "0"}, &out, &out)
	if code != 3 || !strings.Contains(out.String(), "HTTP not checked") || strings.Contains(out.String(), "HTTP 0") {
		t.Fatalf("held before HTTP: %d %s", code, out.String())
	}
}

func TestDeployWaitMissingRecord(t *testing.T) {
	dir := serverFixture(t, "")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	first := strings.Replace(probeAnswer(head, "inactive", "success", ""), "last_deployed="+head, "last_deployed=", 1)
	fakeSSH(t, first)
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--timeout", "0")
	if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" {
		t.Fatalf("first deployment still pending: %d %s", code, raw)
	}
	fakeSSH(t, strings.Replace(first, "sudo=1", "sudo=0", 1))
	code, env, raw = cli(t, "deploy", "wait", "--dir", dir, "--timeout", "0")
	if code != 2 || errCode(env) != "RELEASE_UNVERIFIABLE" {
		t.Fatalf("unreadable deployment record: %d %s", code, raw)
	}
}

func TestDeployWaitTimesOut(t *testing.T) {
	dir := serverFixture(t, "")
	fakeSSH(t, probeAnswer("1111111111111111111111111111111111111111", "inactive", "success", ""))
	code, env, _ := cli(t, "deploy", "wait", "--dir", dir, "--timeout", "0")
	if errCode(env) != "DEPLOY_TIMEOUT" || code != 4 || get(env, "error", "retryable") != true {
		t.Fatalf("got %d %v", code, env["error"])
	}
}

func TestDeployWaitHeldNeedsAPerson(t *testing.T) {
	dir := serverFixture(t, "")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	ans := strings.Replace(probeAnswer("1111111111111111111111111111111111111111", "inactive", "success", ""), "held=\n", "held="+head+"\n", 1)
	fakeSSH(t, ans)
	code, env, _ := cli(t, "deploy", "wait", "--dir", dir, "--timeout", "1m", "--interval", "10ms")
	if errCode(env) != "DEPLOY_HELD" || code != 3 || get(env, "error", "human_approval_required") != true {
		t.Fatalf("got %d %v", code, env["error"])
	}
}

func TestDeployWaitLiveCommitStillHeld(t *testing.T) {
	dir := serverFixture(t, "")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	ans := strings.Replace(probeAnswer(head, "inactive", "success", ""), "held=\n", "held="+head+"\n", 1)
	fakeSSH(t, ans)
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--timeout", "0")
	if errCode(env) != "DEPLOY_HELD" || code != 3 || get(env, "error", "human_approval_required") != true {
		t.Fatalf("live and held: %d %s", code, raw)
	}
	if got := get(env, "error", "message"); got != shortSHA(head)+" is held on the server" {
		t.Fatalf("unexpected hold message: %v", got)
	}
	hint, _ := get(env, "error", "remediation").(string)
	if !strings.Contains(hint, "later commit") || !strings.Contains(hint, "only after fixing the cause outside") {
		t.Fatalf("held-deploy guidance did not distinguish a fix from retrying the same commit: %s", hint)
	}
}

func TestDeployWaitRefusesUnpushedCommit(t *testing.T) {
	dir := serverFixture(t, "")
	write(t, filepath.Join(dir, "local.txt"), "x\n", 0o644)
	run(t, dir, "git", "add", "-A")
	run(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "not pushed")
	fakeSSH(t, "")
	code, env, _ := cli(t, "deploy", "wait", "--dir", dir, "--commit", "HEAD", "--timeout", "0")
	if errCode(env) != "COMMIT_NOT_PUSHED" || code != 3 {
		t.Fatalf("got %d %v", code, env["error"])
	}
	hint, _ := get(env, "error", "remediation").(string)
	if !strings.Contains(hint, "local origin ref") {
		t.Errorf("unconfirmed remote: %s", hint)
	}
	// A preflight error can still leave a resolved target to show.
	var out, diagnostic bytes.Buffer
	code = Main([]string{"deploy", "wait", "--dir", dir, "--commit", "HEAD", "--timeout", "0"}, &out, &diagnostic)
	head := run(t, dir, "git", "rev-parse", "HEAD")
	if code != 3 || !strings.Contains(out.String(), shortSHA(head)) {
		t.Fatalf("missing target %s: %s %s", shortSHA(head), out.String(), diagnostic.String())
	}
}

func TestDeployWaitAppByXRelease(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 2 {
			w.Header().Set("X-Release", "000000000000")
		} else {
			w.Header().Set("X-Release", head[:12])
		}
		w.Write([]byte("ready"))
	}))
	defer srv.Close()
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--url", srv.URL+"/readyz", "--interval", "10ms", "--timeout", "5s")
	if code != 0 || get(env, "result", "http", "x_release") != head[:12] {
		t.Fatalf("deploy wait: %d %s", code, raw)
	}
}

// A revision named HEAD can resolve a tag even before the first commit
// on this branch. Only an explicit release may match the old deployment.
func TestDeployWaitUnbornBranchWithHeadTag(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	release := run(t, dir, "git", "rev-parse", "HEAD")[:12]
	run(t, dir, "git", "update-ref", "refs/tags/HEAD", "HEAD")
	run(t, dir, "git", "switch", "--orphan", "draft")
	write(t, filepath.Join(dir, "go.mod"), "module example.invalid/app\n", 0600)
	write(t, filepath.Join(dir, "backbar.yaml"), "name: fixture\n", 0600)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Release", release)
	}))
	defer srv.Close()
	args := []string{"deploy", "wait", "--dir", dir, "--url", srv.URL, "--timeout", "0"}
	if _, env, raw := cli(t, args...); errCode(env) != "USAGE" {
		t.Errorf("the tag stood in for an absent commit: %s", raw)
	}
	if code, _, raw := cli(t, append(args, "--release", release)...); code != 0 {
		t.Errorf("explicit release: %s", raw)
	}
}

func TestDeployWaitDuringReplacement(t *testing.T) {
	dir := t.TempDir()
	for _, status := range []int{0, 408, 429, 502, 503, 504} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if status == 0 {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(status)
		}))
		code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--url", srv.URL,
			"--release", "ferry-log", "--require-2xx", "--timeout", "0")
		srv.Close()
		if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" || get(env, "error", "retryable") != true ||
			get(env, "result", "http", "status_code") != float64(status) || get(env, "result", "serving") != false {
			t.Errorf("HTTP %d: %s", status, raw)
		}
	}
}

func TestDeployWaitAppWithoutHeaderIsUnverifiable(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("sign in")) }))
	defer srv.Close()
	_, env, _ := cli(t, "deploy", "wait", "--dir", dir, "--url", srv.URL, "--timeout", "0")
	if errCode(env) != "RELEASE_UNVERIFIABLE" {
		t.Fatalf("got %v", env["error"])
	}
}

func TestCheckServerRunsScaffoldChecks(t *testing.T) {
	dir := serverFixture(t, "check-inventory.sh")
	code, env, raw := cli(t, "check", "--dir", dir)
	if errCode(env) != "CHECKS_FAILED" || code != 1 {
		t.Fatalf("got %d %s", code, raw)
	}
	steps := get(env, "result", "steps").([]any)
	if len(steps) != 3 {
		t.Fatalf("want 3 steps: %s", raw)
	}
	want := map[string]string{"server-files": "passed", "inventory": "failed", "caddy-routes": "passed"}
	for _, s := range steps {
		m := s.(map[string]any)
		if want[m["name"].(string)] != m["status"] {
			t.Errorf("%v: %v", m["name"], m["status"])
		}
	}
	if !strings.Contains(raw, "SERVER_ROOT=set") {
		t.Error("the checks did not receive SERVER_ROOT")
	}
}

func TestCheckAppPrefersMakeCI(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\t@echo ci-ran\ntest:\n\t@echo test-ran\n")
	code, env, raw := cli(t, "check", "--dir", dir)
	if code != 0 || !strings.Contains(raw, "ci-ran") || strings.Contains(raw, "test-ran") {
		t.Fatalf("got %d %s", code, raw)
	}
	_ = env
}

func TestCheckAppFallsBackToTargets(t *testing.T) {
	dir := appFixture(t, true, "test:\n\t@echo test-ran\nlint:\n\t@echo lint-ran\n")
	code, _, raw := cli(t, "check", "--dir", dir)
	if code != 0 || !strings.Contains(raw, "test-ran") || !strings.Contains(raw, "lint-ran") {
		t.Fatalf("got %d %s", code, raw)
	}
}

func TestCheckExplainsMissingTargetsByProject(t *testing.T) {
	legacy := t.TempDir()
	write(t, filepath.Join(legacy, "app.yaml"), "name: club\n", 0644)
	write(t, filepath.Join(legacy, "go.mod"), "module example.invalid/club\n", 0644)
	site := t.TempDir()
	write(t, filepath.Join(site, "site.yaml"), "slug: club\n", 0644)
	write(t, filepath.Join(site, "hugo.toml"), "", 0644)
	write(t, filepath.Join(site, "Makefile"), "ci:\n", 0644)
	for _, tc := range []struct{ dir, want, avoid string }{
		{appFixture(t, true, "check:\n"), "backbar lint", "check target"},
		{legacy, "check-generated", "backbar lint"},
		{site, "check target", "backbar lint"},
	} {
		code, env, raw := cli(t, "check", "--dir", tc.dir)
		hint, _ := get(env, "error", "remediation").(string)
		if code != 2 || errCode(env) != "WRONG_REPO_KIND" || !strings.Contains(hint, tc.want) || strings.Contains(hint, tc.avoid) {
			t.Fatal(raw)
		}
	}
}

func TestInitAppHandsOverNonInteractively(t *testing.T) {
	dir := appFixture(t, false, "ci:\n\ttrue\n")
	code, env, raw := cli(t, "init", "--dir", dir, "--", "--name", "rota")
	if code != 0 || get(env, "result", "action") != "handed_over" || get(env, "result", "repo", "initialised") != true {
		t.Fatalf("got %d %s", code, raw)
	}
	if !strings.Contains(raw, "init.sh args: --yes --name rota") || !strings.Contains(raw, "stdin is empty") {
		t.Errorf("init.sh was not run with --yes and an empty stdin: %s", raw)
	}
	// Once set up, init does nothing.
	code, env, _ = cli(t, "init", "--dir", dir)
	if code != 0 || get(env, "result", "action") != "none" {
		t.Errorf("second init: %d %v", code, env)
	}
}

func TestInitSiteReportsTheResultingSlug(t *testing.T) {
	for _, slug := range []string{"example-site", "club", `"example-site"`} {
		t.Run(slug, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "site.yaml"), "slug: example-site\n", 0644)
			write(t, filepath.Join(dir, "hugo.toml"), "", 0644)
			write(t, filepath.Join(dir, "scripts/init.sh"), "echo 'slug: "+slug+"' > site.yaml\n", 0755)
			code, env, raw := cli(t, "init", "--dir", dir)
			if code != 0 || get(env, "result", "step", "status") != "passed" ||
				get(env, "result", "repo", "initialised") != (slug != "example-site") {
				t.Fatal(raw)
			}
			if slug == `"example-site"` {
				if err := os.Remove(filepath.Join(dir, "scripts/init.sh")); err != nil {
					t.Fatal(err)
				}
				code, env, raw = cli(t, "init", "--dir", dir)
				if code != 0 || get(env, "result", "step") != nil || !strings.Contains(raw, "No setup script ran") ||
					strings.Contains(raw, "no longer uses the template name") {
					t.Fatal(raw)
				}
			}
		})
	}
}

func TestInitRefusesForce(t *testing.T) {
	dir := appFixture(t, false, "ci:\n\ttrue\n")
	_, env, _ := cli(t, "init", "--dir", dir, "--", "--force")
	if errCode(env) != "USAGE" {
		t.Fatalf("got %v", env["error"])
	}
}

func TestInitServerPendingNeedsAPerson(t *testing.T) {
	dir := serverFixture(t, "")
	code, env, raw := cli(t, "init", "--dir", dir)
	if errCode(env) != "INIT_PENDING" || code != 3 || !strings.Contains(raw, "a person") {
		t.Fatalf("got %d %s", code, raw)
	}
}

func TestInitEmptyDirectoryNeedsAPerson(t *testing.T) {
	dir := t.TempDir()
	code, env, _ := cli(t, "init", "--dir", dir)
	if errCode(env) != "EMPTY_REPO" || code != 3 || get(env, "error", "human_approval_required") != true {
		t.Fatalf("got %d %v", code, env["error"])
	}
}

func TestDoctorServerConnectivity(t *testing.T) {
	dir := serverFixture(t, "")
	fakeSSH(t, "backbar_ping=1\nsudo=1\n")
	_, env, raw := cli(t, "doctor", "--dir", dir)
	found := false
	for _, c := range get(env, "result", "checks").([]any) {
		m := c.(map[string]any)
		if m["name"] == "server:ssh" {
			found = m["status"] == "ok"
		}
	}
	if !found {
		t.Fatalf("server:ssh not ok: %s", raw)
	}
}

func TestAppManifestSelection(t *testing.T) {
	for _, tc := range []struct {
		file, name  string
		initialised bool
	}{
		{"app.yaml", "rota", true},
		{"backbar.yaml", "starterapp", false},
		{"backbar.yaml", "workshop", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "go.mod"), "module example.org/test\n", 0644)
			body := "name: " + tc.name + "\n"
			if tc.file == "backbar.yaml" {
				body = "backbar: 1\n" + body
			}
			write(t, filepath.Join(dir, tc.file), body, 0644)
			code, env, raw := cli(t, "context", "--dir", dir)
			evidence, _ := get(env, "result", "repo", "evidence").([]any)
			if code != 0 || get(env, "result", "project_type") != "app" || get(env, "result", "name") != tc.name ||
				get(env, "result", "repo", "initialised") != tc.initialised || len(evidence) != 2 || evidence[0] != tc.file || evidence[1] != "go.mod" {
				t.Fatal(raw)
			}
			var out bytes.Buffer
			if Main([]string{"context", "--dir", dir}, &out, &out) != 0 || !strings.Contains(out.String(), "Project: app "+tc.name+" (") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestConflictingTemplateDeclarations(t *testing.T) {
	for _, current := range []string{"starterapp", "workshop"} {
		t.Run(current, func(t *testing.T) {
			dir := t.TempDir()
			initRepo(t, dir)
			subdir := filepath.Join(dir, "scripts")
			write(t, filepath.Join(dir, "go.mod"), "module example.org/test\n", 0644)
			write(t, filepath.Join(dir, "app.yaml"), "name: rota\n", 0644)
			write(t, filepath.Join(dir, "backbar.yaml"), "backbar: 1\nname: "+current+"\n", 0644)
			write(t, filepath.Join(dir, "Makefile"), "ci:\n\ttouch ran\n", 0644)
			write(t, filepath.Join(dir, "scripts/init.sh"), "#!/bin/sh\ntouch ran\n", 0755)

			code, lint, raw := cli(t, "lint", "--dir", dir)
			message, _ := get(lint, "error", "message").(string)
			if code != 1 || !strings.Contains(message, "both backbar.yaml and app.yaml") {
				t.Fatal(raw)
			}
			for _, cmd := range []string{"context", "init", "init --plan", "check", "status --local", "doctor --local", "deploy wait"} {
				args := append(strings.Fields(cmd), "--dir", subdir)
				code, env, raw := cli(t, args...)
				evidence, ok := get(env, "result", "repo", "evidence").([]any)
				if code != 1 || errCode(env) != "CHECKS_FAILED" || get(env, "error", "message") != message ||
					!ok || len(evidence) != 0 || get(env, "result", "repo", "kind") != "unknown" ||
					get(env, "result", "repo", "is_git") != true || get(env, "result", "repo", "root") == "" {
					t.Errorf("%s: %d %s", cmd, code, raw)
				}
				var out bytes.Buffer
				if Main(args, &out, &out) != 1 || !strings.Contains(out.String(), message) ||
					strings.Contains(out.String(), " ()") || strings.Contains(out.String(), "(polls ") ||
					strings.Contains(out.String(), "0 failed") {
					t.Errorf("%s: %s", cmd, out.String())
				}
			}
			code, result, raw := cli(t, "find", "foo", "--dir", subdir)
			if code != 1 || errCode(result) != "CHECKS_FAILED" || get(result, "error", "message") != message {
				t.Fatal(raw)
			}
			code, result, raw = cli(t, "guide", "--dir", subdir)
			if code != 0 || get(result, "result", "topic") != "overview" || get(result, "result", "project_type") != "unknown" {
				t.Fatal(raw)
			}
			if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
				t.Fatal("a repository command ran with conflicting declarations")
			}
		})
	}
}

func TestTemplateWithUnreadableSibling(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.org/test\n", 0644)
	write(t, filepath.Join(dir, "backbar.yaml"), standaloneApp, 0644)
	if err := os.Symlink("app.yaml", filepath.Join(dir, "app.yaml")); err != nil {
		t.Skip(err)
	}
	for _, cmd := range []string{"lint", "context", "check"} {
		code, env, raw := cli(t, cmd, "--dir", dir)
		if code != 1 || errCode(env) != "CHECKS_FAILED" {
			t.Fatal(raw)
		}
	}
}

func TestContextAndGuideFollowTheRepository(t *testing.T) {
	app := appFixture(t, true, "ci:\n\ttrue\n")
	_, env, _ := cli(t, "context", "--dir", app)
	if get(env, "result", "project_type") != "app" || get(env, "result", "name") != "rota" || get(env, "result", "advisory") != true {
		t.Fatalf("context: %v", env["result"])
	}
	_, env, _ = cli(t, "guide", "--dir", app)
	text := get(env, "result", "text").(string)
	if get(env, "result", "topic") != "app" || !strings.HasPrefix(text, "Building a Gas app") {
		t.Errorf("guide in an app repo gave %v", get(env, "result", "topic"))
	}
	srv := serverFixture(t, "")
	fakeSSH(t, "")
	_, env, _ = cli(t, "context", "--dir", srv)
	if get(env, "result", "target_server", "alias") != "fixture-admin" {
		t.Errorf("context target: %v", get(env, "result", "target_server"))
	}
	_, env, _ = cli(t, "guide", "--dir", srv)
	if get(env, "result", "topic") != "server" {
		t.Errorf("guide in a server repo gave %v", get(env, "result", "topic"))
	}
}

func TestUsageErrorsAreStructured(t *testing.T) {
	code, env, _ := cli(t, "status", "--no-such-flag")
	if errCode(env) != "USAGE" || code != 2 {
		t.Fatalf("got %d %v", code, env)
	}
	code, env, _ = cli(t, "nonsense")
	if errCode(env) != "USAGE" || code != 2 {
		t.Fatalf("got %d %v", code, env)
	}
}

func TestInitPlan(t *testing.T) {
	site := t.TempDir()
	write(t, filepath.Join(site, "site.yaml"), "slug: example-site\n", 0644)
	write(t, filepath.Join(site, "hugo.toml"), "", 0644)
	server := serverFixture(t, "")
	for _, tc := range []struct {
		dir, script string
		yes         bool
	}{
		{appFixture(t, false, ""), "scripts/init.sh", true},
		{site, "scripts/init.sh", true},
		{server, "scaffold/scripts/server/setup.sh", false},
	} {
		write(t, filepath.Join(tc.dir, tc.script), "touch ran\nexit 9\n", 0755)
		code, env, raw := cli(t, "init", "--dir", tc.dir, "--plan", "--", "--title", "Club rota")
		if code != 0 || get(env, "result", "action") != "none" || get(env, "result", "step", "status") != "skipped" {
			t.Fatal(raw)
		}
		args := get(env, "result", "step", "command").([]any)
		want := []any{"bash", tc.script}
		if tc.yes {
			want = append(want, "--yes")
		}
		want = append(want, "--title", "Club rota")
		if !slices.Equal(args, want) {
			t.Fatalf("planned %q, want %q", args, want)
		}
		if _, err := os.Stat(filepath.Join(tc.dir, "ran")); !os.IsNotExist(err) {
			t.Fatal("preview ran setup")
		}
	}
}

func TestInitPlanNoHandoff(t *testing.T) {
	dir := appFixture(t, true, "")
	code, env, raw := cli(t, "init", "--dir", dir, "--plan")
	if code != 0 || get(env, "result", "step") != nil {
		t.Fatal(raw)
	}
	dir = appFixture(t, false, "")
	if err := os.Remove(filepath.Join(dir, "scripts/init.sh")); err != nil {
		t.Fatal(err)
	}
	code, env, raw = cli(t, "init", "--dir", dir, "--plan")
	if code == 0 || get(env, "result", "step") != nil {
		t.Fatal(raw)
	}
}

func TestInitPlanText(t *testing.T) {
	dir := appFixture(t, false, "")
	var out, errw bytes.Buffer
	code := Main([]string{"init", "--dir", dir, "--plan", "--", "--title", "Club rota"}, &out, &errw)
	if code != 0 || !strings.Contains(out.String(), `["bash","scripts/init.sh","--yes","--title","Club rota"]`) || strings.Contains(out.String(), "Ran:") {
		t.Fatalf("exit %d, stdout %s, stderr %s", code, out.String(), errw.String())
	}
}

func TestContextDeclaredSite(t *testing.T) {
	dir := appFixture(t, true, "serve:\ncheck:\nci: check\n")
	write(t, filepath.Join(dir, "site.yaml"), "slug: club\n", 0644)
	write(t, filepath.Join(dir, "hugo.toml"), "", 0644)
	code, env, raw := cli(t, "context", "--dir", dir)
	if code != 0 || get(env, "result", "project_type") != "app" {
		t.Fatal(raw)
	}
	for _, c := range get(env, "result", "capabilities").([]any) {
		cap := c.(map[string]any)
		if cap["name"] == "publish_image" && cap["believed"] == false {
			return
		}
	}
	t.Fatal(raw)
}

func TestContextLocalCommands(t *testing.T) {
	app := appFixture(t, true, ".PHONY: serve\ndoctor:\nrun:\n\ttouch launched\nci:\ntest:\nimage:\n\ttouch launched\n")
	site := t.TempDir()
	write(t, filepath.Join(site, "site.yaml"), "slug: club\n", 0644)
	write(t, filepath.Join(site, "hugo.toml"), "", 0644)
	write(t, filepath.Join(site, "Makefile"), "run:\nserve: hugo-version\ncheck:\nimage:\n", 0644)
	for _, tc := range []struct {
		dir  string
		want []string
	}{
		{app, []string{"doctor", "run", "ci", "image"}},
		{appFixture(t, true, "serve:\ncheck:\nci: check\n"), []string{"serve", "ci"}},
		{appFixture(t, true, "run:\nserve:\n"), []string{"run"}},
		{appFixture(t, true, "lint test:\ncheck-generated:\nimage:\n"), []string{"test", "lint", "check-generated", "image"}},
		{site, []string{"serve", "check"}},
		{appFixture(t, true, ".PHONY: run\n# run:\nrun := disabled\n"), nil},
	} {
		code, env, raw := cli(t, "context", "--dir", tc.dir)
		actions, ok := get(env, "result", "local_commands").([]any)
		if code != 0 || !ok || len(actions) != len(tc.want) {
			t.Fatal(raw)
		}
		var out bytes.Buffer
		if Main([]string{"context", "--dir", tc.dir}, &out, &out) != 0 {
			t.Fatal(out.String())
		}
		for i, target := range tc.want {
			args := actions[i].(map[string]any)["command"].([]any)
			if len(args) != 2 || args[0] != "make" || args[1] != target || !strings.Contains(out.String(), "make "+target) {
				t.Fatal(raw, out.String())
			}
		}
	}
	if _, err := os.Stat(filepath.Join(app, "launched")); !os.IsNotExist(err) {
		t.Fatal("preview or image build ran during discovery")
	}
}

func TestDoctorVersionFailures(t *testing.T) {
	dir := appFixture(t, true, "doctor:\n\ttouch executed\n")
	bin := t.TempDir()
	write(t, filepath.Join(bin, "go"), "#!/bin/sh\necho fixture-failed-output >&2\nexit 1\n", 0755)
	write(t, filepath.Join(bin, "docker"), "#!/bin/sh\nexit 0\n", 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	code, env, raw := cli(t, "doctor", "--local", "--dir", dir)
	if code != 1 || errCode(env) != "DOCTOR_FAILED" || strings.Contains(raw, "fixture-failed-output") {
		t.Fatal(raw)
	}
	checks := map[string]string{}
	for _, entry := range get(env, "result", "checks").([]any) {
		c := entry.(map[string]any)
		checks[c["name"].(string)] = c["status"].(string)
	}
	if checks["tool:go"] != "fail" || checks["tool:docker"] != "warn" || checks["project:doctor"] != "skip" {
		t.Fatal(raw)
	}
	var out bytes.Buffer
	if Main([]string{"doctor", "--local", "--dir", dir}, &out, &out) != 1 || !strings.Contains(out.String(), "Run make doctor") || !strings.Contains(out.String(), "Run go version") {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
		t.Fatal("project target unexpectedly ran")
	}
}

func TestCheckServerRequiresAnExecutedCheck(t *testing.T) {
	dir := serverFixture(t, "")
	scripts := filepath.Join(dir, "scaffold", "scripts", "server")
	saved := filepath.Join(dir, "saved")
	if err := os.Rename(scripts, saved); err != nil {
		t.Fatal(err)
	}
	code, env, raw := cli(t, "check", "--dir", dir)
	if code != 1 || errCode(env) != "CHECKS_FAILED" || get(env, "result", "passed") != false || len(get(env, "result", "steps").([]any)) != 3 {
		t.Fatalf("all skipped: %d %s", code, raw)
	}
	var out, errw bytes.Buffer
	code = Main([]string{"check", "--dir", dir}, &out, &errw)
	if code != 1 || !strings.Contains(errw.String(), "no server checks ran") {
		t.Fatalf("%d %s %s", code, out.String(), errw.String())
	}

	write(t, filepath.Join(scripts, "check-server-files.sh"), "echo ran\n", 0755)
	code, env, raw = cli(t, "check", "--dir", dir)
	if code != 0 || get(env, "result", "passed") != true || strings.Count(raw, "\"skipped\"") != 2 {
		t.Fatalf("partial: %d %s", code, raw)
	}
}

func TestCheckAppRecognisesSharedRule(t *testing.T) {
	dir := appFixture(t, true, "verify ci: # note := ignored\n\t@echo ci-ran\ntest:\n\t@echo test-ran\n")
	code, _, raw := cli(t, "check", "--dir", dir)
	if code != 0 || !strings.Contains(raw, "ci-ran") || strings.Contains(raw, "test-ran") {
		t.Fatalf("%d %s", code, raw)
	}
	dir = appFixture(t, true, "ci := value\ntest:\n\t@echo test-ran\n")
	code, _, raw = cli(t, "check", "--dir", dir)
	if code != 0 || !strings.Contains(raw, "test-ran") {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestDeployWaitReadiness(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Release", head[:12])
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	args := []string{"deploy", "wait", "--dir", dir, "--url", srv.URL, "--timeout", "0"}
	if code, _, raw := cli(t, args...); code != 0 {
		t.Fatalf("release only: %s", raw)
	}
	var out, errw bytes.Buffer
	if code := Main(args, &out, &errw); code != 0 || !strings.Contains(out.String(), "Confirmed X-Release") ||
		!strings.Contains(out.String(), "HTTP 503") || strings.Contains(out.String(), "serving true") {
		t.Fatalf("release only: %d %s %s", code, out.String(), errw.String())
	}
	out.Reset()
	errw.Reset()
	args = append(args, "--require-2xx")
	code, env, raw := cli(t, args...)
	if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" || get(env, "result", "http", "serving") != false || get(env, "result", "serving") != false || !strings.Contains(raw, "http_2xx") {
		t.Fatalf("%d %s", code, raw)
	}
	hint, _ := get(env, "error", "remediation").(string)
	if !strings.Contains(hint, "server repository") || !strings.Contains(hint, "--url") {
		t.Errorf("missing app and operator steps: %s", hint)
	}
	if code := Main(args, &out, &errw); code != 4 || !strings.Contains(out.String(), "HTTP 503") ||
		!strings.Contains(out.String(), "HTTP 2xx") {
		t.Fatalf("%d %s %s", code, out.String(), errw.String())
	}
	if code, _, raw := cli(t, "deploy", "wait", "--dir", dir, "--require-2xx"); code != 2 {
		t.Fatalf("missing URL: %d %s", code, raw)
	}
}

func TestDeployWaitReadinessSamePoll(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	head := run(t, dir, "git", "rev-parse", "HEAD")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("X-Release", head[:12])
		switch calls {
		case 1:
			w.WriteHeader(503)
		case 2:
			w.Header().Set("X-Release", "000000000000")
		case 3:
			w.WriteHeader(302)
		default:
			w.WriteHeader(204)
		}
	}))
	defer srv.Close()
	code, env, raw := cli(t, "deploy", "wait", "--dir", dir, "--url", srv.URL, "--require-2xx", "--interval", "10ms", "--timeout", "5s")
	if code != 0 || get(env, "result", "polls") != float64(4) || get(env, "result", "http", "status_code") != float64(204) {
		t.Fatalf("%d %s", code, raw)
	}
}

func TestInitFailureAfterRename(t *testing.T) {
	for _, kind := range []string{"app", "site"} {
		t.Run(kind, func(t *testing.T) {
			dir := appFixture(t, false, "")
			rename := "sed 's/^name: starterapp$/name: rota/' backbar.yaml > tmp.yaml && mv tmp.yaml backbar.yaml"
			if kind == "site" {
				dir = t.TempDir()
				write(t, filepath.Join(dir, "site.yaml"), "slug: example-site\n", 0644)
				write(t, filepath.Join(dir, "hugo.toml"), "", 0644)
				rename = "echo 'slug: club' > site.yaml"
			}
			script := filepath.Join(dir, "scripts/init.sh")
			write(t, script, rename+"\necho 'test failed'\nexit 7\n", 0755)
			code, env, raw := cli(t, "init", "--dir", dir)
			if code != 1 || errCode(env) != "INIT_FAILED" || get(env, "result", "repo", "initialised") != true || get(env, "result", "step", "exit_code") != float64(7) || !strings.Contains(raw, "will skip setup") || !strings.Contains(raw, "test failed") {
				t.Fatal(raw)
			}
			hint, _ := get(env, "error", "remediation").(string)
			if strings.Contains(hint, "run bash scripts/init.sh") != (kind == "site") {
				t.Fatal(hint)
			}
			var out bytes.Buffer
			if Main([]string{"init", "--dir", dir}, &out, &out) != 0 || !strings.Contains(out.String(), "No setup script ran") || strings.Contains(out.String(), "already been set up") {
				t.Fatal(out.String())
			}
			if strings.Contains(out.String(), "If setup stopped during make check") != (kind == "site") {
				t.Fatal(out.String())
			}
			if kind == "site" {
				if err := os.Remove(script); err != nil {
					t.Fatal(err)
				}
				out.Reset()
				if Main([]string{"init", "--dir", dir}, &out, &out) != 0 || !strings.Contains(out.String(), "Run backbar check") || strings.Contains(out.String(), "run bash scripts/init.sh") {
					t.Fatal(out.String())
				}
			}
		})
	}
}

func TestInitAppFailedFinalTests(t *testing.T) {
	dir := appFixture(t, false, "ci:\n\ttouch ran-ci\ntest:\n\ttouch ran-test\n")
	write(t, filepath.Join(dir, "scripts/init.sh"), `sed 's/^name: starterapp$/name: rota/' backbar.yaml > tmp.yaml && mv tmp.yaml backbar.yaml
rm "$0"
exit 7
`, 0755)
	code, env, raw := cli(t, "init", "--dir", dir)
	hint, _ := get(env, "error", "remediation").(string)
	if code != 1 || errCode(env) != "INIT_FAILED" || !strings.Contains(hint, "make test") || strings.Contains(hint, "backbar check") {
		t.Fatal(raw)
	}
	var out bytes.Buffer
	if Main([]string{"init", "--dir", dir}, &out, &out) != 0 || !strings.Contains(out.String(), "make test") {
		t.Fatal(out.String())
	}
	if exists(dir, "ran-ci") || exists(dir, "ran-test") {
		t.Fatal("recovery advice ran a make target")
	}
}

func TestInitFailureBeforeRename(t *testing.T) {
	dir := appFixture(t, false, "")
	write(t, filepath.Join(dir, "scripts/init.sh"), "echo 'missing title'\nexit 1\n", 0755)
	code, env, raw := cli(t, "init", "--dir", dir)
	if code != 1 || errCode(env) != "INIT_FAILED" || get(env, "result", "repo", "initialised") != false || strings.Contains(raw, "will skip setup") {
		t.Fatal(raw)
	}
	code, env, raw = cli(t, "init", "--plan", "--dir", dir)
	if code != 0 || get(env, "result", "step", "status") != "skipped" {
		t.Fatal(raw)
	}
}

func TestReleaseMatches(t *testing.T) {
	const full = "abcdef0123456789abcdef0123456789abcdef01"
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"", "", false}, {"v1", "v1", true}, {"club-log", "club-log-update", false},
		{"20261215", "20261215-rc", false}, {full, full + "-dirty", false},
		{full[:6], full, false}, {full[:7], full, true}, {full[:12], full, true},
		{full[:12], "abcdef012346", false},
	} {
		if releaseMatches(tc.a, tc.b) != tc.want || releaseMatches(tc.b, tc.a) != tc.want {
			t.Errorf("matching %q and %q should return %v in either order", tc.a, tc.b, tc.want)
		}
	}
}

func TestDeployWaitLateRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
			w.Header().Set("X-Release", "club-log")
		}
	}))
	defer srv.Close()
	code, env, raw := cli(t, "deploy", "wait", "--dir", t.TempDir(), "--url", srv.URL,
		"--release", "club-log", "--timeout", "100ms")
	if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" || get(env, "result", "serving") != false {
		t.Fatal(raw)
	}
}

func TestDeployWaitNamedRelease(t *testing.T) {
	dir := appFixture(t, true, "ci:\n\ttrue\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Release", "club-log-update")
	}))
	defer srv.Close()
	args := []string{"deploy", "wait", "--dir", dir, "--url", srv.URL, "--timeout", "0", "--release", "club-log"}
	code, env, raw := cli(t, args...)
	if code != 4 || errCode(env) != "DEPLOY_TIMEOUT" || get(env, "result", "http", "serving") != false {
		t.Fatal(raw)
	}
	var out bytes.Buffer
	if code := Main(args, &out, &out); code != 4 || !strings.Contains(out.String(), "club-log-update") || !strings.Contains(out.String(), `Could not confirm X-Release "club-log"`) {
		t.Fatal(out.String())
	}
}
