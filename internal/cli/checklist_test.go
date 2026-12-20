package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const todoReport = `{"schema":1,"repo":"club","complete":false,"pending":2,"next":"tools","steps":[
{"id":"tools","title":"Local tools","state":"todo","human":false,"why":null,"missing":["editor"],"remediation":{"command":"touch suggested","doc":"docs/tools.md"}},
{"id":"name","title":"Club name","state":"blocked-on-human","human":true,"why":"The club chooses its name.","missing":["name"],"remediation":{"command":null,"doc":"docs/name.md"}}],"then":[]}`

func checklistFixture(t *testing.T, dir, report string, exit int) {
	t.Helper()
	var pretty bytes.Buffer
	if json.Indent(&pretty, []byte(report), "", "  ") == nil {
		report = pretty.String()
	}
	write(t, filepath.Join(dir, "scaffold/scripts/server/setup.sh"), fmt.Sprintf(`
test "$#" = 1 && test "$1" = --json && test "$SERVER_ROOT" = "$PWD" || exit 9
echo called >> calls
echo fixture-diagnostic >&2
cat <<'END_REPORT'
%s
END_REPORT
exit %d
`, report, exit), 0755)
}

func TestServerChecklist(t *testing.T) {
	dir := serverFixture(t, "")
	checklistFixture(t, dir, todoReport, 3)
	code, env, raw := cli(t, "init", "--checklist", "--dir", dir, "--plan")
	if code != 0 || get(env, "result", "step", "status") != "skipped" || get(env, "result", "step", "command").([]any)[2] != "--json" {
		t.Fatal(raw)
	}
	for _, args := range [][]string{{"init", "--checklist", "--dir", dir, "--", "other"}, {"init", "--checklist", "--dir", appFixture(t, false, "")}} {
		if code, _, raw := cli(t, args...); code != 2 {
			t.Fatal(raw)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected setup execution")
	}
	code, env, raw = cli(t, "init", "--checklist", "--dir", dir)
	if code != 3 || errCode(env) != "INIT_TODO" || get(env, "error", "human_approval_required") != false || get(env, "result", "checklist", "next") != "tools" || get(env, "result", "step", "status") != "pending" || strings.Contains(raw, "fixture-diagnostic") {
		t.Fatal(raw)
	}
	steps := get(env, "result", "checklist", "steps").([]any)
	if len(steps) != 2 || get(steps[0].(map[string]any), "remediation", "command") != "touch suggested" || steps[1].(map[string]any)["human"] != true {
		t.Fatal(raw)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "calls")); err != nil || string(b) != "called\n" {
		t.Fatal("expected exactly one call", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "suggested")); !os.IsNotExist(err) {
		t.Fatal("executed a suggestion")
	}
	human := strings.NewReplacer(`"pending":2`, `"pending":1`, `"next":"tools"`, `"next":"name"`, `"state":"todo"`, `"state":"done"`).Replace(todoReport)
	checklistFixture(t, dir, human, 3)
	code, env, raw = cli(t, "init", "--checklist", "--dir", dir)
	if code != 3 || errCode(env) != "INIT_PENDING" || get(env, "error", "human_approval_required") != true || get(env, "result", "action") != "needs_person" {
		t.Fatal(raw)
	}
	var out bytes.Buffer
	if code := Main([]string{"init", "--dir", dir, "--checklist"}, &out, &out); code != 3 || !strings.Contains(out.String(), "[blocked-on-human] Club name") || !strings.Contains(out.String(), "The club chooses its name.") {
		t.Fatal(out.String())
	}
}

func TestServerChecklistCompletion(t *testing.T) {
	dir := serverFixture(t, "")
	const complete = `{"schema":1,"repo":"club","complete":true,"pending":0,"next":null,"steps":[{"id":"tools","title":"Local tools","human":false,"state":"done","why":null,"missing":[],"remediation":{"command":null,"doc":"docs/tools.md"}}],"then":["touch suggested"]}`
	checklistFixture(t, dir, complete, 0)
	code, env, raw := cli(t, "init", "--checklist", "--dir", dir)
	if code != 0 || get(env, "result", "checklist", "complete") != true || get(env, "result", "step", "status") != "passed" {
		t.Fatal(raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "suggested")); !os.IsNotExist(err) {
		t.Fatal("ran a follow-up command")
	}
	for _, tc := range []struct {
		report string
		exit   int
	}{
		{"old plain checklist", 0}, {complete, 3}, {todoReport, 0}, {todoReport, 1},
		{strings.Replace(todoReport, `"schema":1`, `"schema":2`, 1), 3},
		{strings.Replace(todoReport, `"next":"tools"`, `"next":"name"`, 1), 3},
		{strings.Replace(todoReport, `"human":false`, `"human":true`, 1), 3},
	} {
		checklistFixture(t, dir, tc.report, tc.exit)
		if code, env, raw := cli(t, "init", "--checklist", "--dir", dir); code != 1 || errCode(env) != "INIT_FAILED" || get(env, "result", "checklist") != nil {
			t.Fatal(raw)
		}
	}
}

func TestServerInitWithoutScaffoldCheckout(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	write(t, filepath.Join(dir, "docker-compose.yml"), "include: []\n", 0644)
	write(t, filepath.Join(dir, "apps/example"), "", 0644)
	shim := filepath.Join(dir, "scripts/setup.sh")
	write(t, shim, "exec bash \"$SERVER_ROOT/scaffold/scripts/server/setup.sh\" \"$@\"\n", 0755)
	pin := commitAll(t, dir, "server")
	run(t, dir, "git", "update-index", "--add", "--cacheinfo", "160000,"+pin+",scaffold")
	run(t, dir, "git", "commit", "-qm", "pin scaffold")
	if err := os.Mkdir(filepath.Join(dir, "scaffold"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--dir", dir}, {"init", "--dir", dir, "--checklist"}} {
		code, env, raw := cli(t, args...)
		if code != 1 || errCode(env) != "INIT_FAILED" || get(env, "result", "step", "exit_code") != float64(127) ||
			!strings.Contains(fmt.Sprint(get(env, "error", "remediation")), "git submodule update --init --checkout -- scaffold") {
			t.Errorf("missing scaffold: %s", raw)
		}
	}
	// A server with its own setup script can still use it.
	write(t, shim, "exit 0\n", 0755)
	if code, _, raw := cli(t, "init", "--dir", dir); code != 0 {
		t.Fatal(raw)
	}
}
