package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/backbar-dev/cli/internal/errs"
)

// fakeHost is an in-memory Git host: GET answers come from responses, and
// every write is recorded. Nothing touches the network.
type fakeHost struct {
	responses map[string]string // "GET path" -> body
	fail      string            // a "METHOD path" that returns an error
	writes    []string          // "METHOD path body"
}

func (f *fakeHost) api(_ context.Context, method, path string, body any) ([]byte, error) {
	key := method + " " + path
	if key == f.fail {
		return nil, errors.New("HTTP 403: Must have admin rights to Repository.")
	}
	if method != "GET" {
		b, _ := json.Marshal(body)
		f.writes = append(f.writes, key+" "+string(b))
		if method == "POST" {
			return []byte(`{"id": 77}`), nil
		}
		return []byte(`{}`), nil
	}
	r, ok := f.responses[key]
	if !ok {
		return nil, errors.New("HTTP 404: " + key)
	}
	return []byte(r), nil
}

func withHost(t *testing.T, f *fakeHost) {
	t.Helper()
	old := newHostAPI
	newHostAPI = func() (hostAPI, *errs.Error) { return f.api, nil }
	t.Cleanup(func() { newHostAPI = old })
}

const unprotected = `{"allow_auto_merge": false, "allow_squash_merge": true, "allow_merge_commit": true, "allow_rebase_merge": true, "delete_branch_on_merge": false}`
const protected = `{"allow_auto_merge": true, "allow_squash_merge": true, "allow_merge_commit": false, "allow_rebase_merge": false, "delete_branch_on_merge": true}`

func TestRepoProtectAppliesTheRulesToABareRepository(t *testing.T) {
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/app":                       unprotected,
		"GET repos/acme/app/rulesets?per_page=100": `[]`,
	}}
	withHost(t, f)
	res, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", []string{"ci / checks", "ci / container", "ci / checks"}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Join(res.RequiredChecks, "|") != "ci / checks|ci / container" {
		t.Errorf("checks %v", res.RequiredChecks)
	}
	if res.RulesetID != 77 || len(res.Changes) != 5 {
		t.Errorf("id %d, changes %v", res.RulesetID, res.Changes)
	}
	if len(f.writes) != 2 {
		t.Fatalf("writes %v", f.writes)
	}
	patch := f.writes[0]
	for _, want := range []string{`PATCH repos/acme/app `, `"allow_auto_merge":true`, `"allow_merge_commit":false`, `"allow_rebase_merge":false`, `"delete_branch_on_merge":true`} {
		if !strings.Contains(patch, want) {
			t.Errorf("patch lacks %s: %s", want, patch)
		}
	}
	if strings.Contains(patch, "allow_squash_merge") {
		t.Errorf("patch rewrites a setting that was already right: %s", patch)
	}
	post := f.writes[1]
	for _, want := range []string{
		`POST repos/acme/app/rulesets `, `"enforcement":"active"`, `"include":["~DEFAULT_BRANCH"]`, `"bypass_actors":[]`,
		`{"type":"non_fast_forward"}`, `{"type":"deletion"}`, `"allowed_merge_methods":["squash"]`, `"required_approving_review_count":0`,
		`{"context":"ci / checks","integration_id":15368}`, `{"context":"ci / container","integration_id":15368}`,
	} {
		if !strings.Contains(post, want) {
			t.Errorf("ruleset lacks %s: %s", want, post)
		}
	}
}

func TestRepoProtectChangesNothingWhenTheRulesHold(t *testing.T) {
	body, _ := json.Marshal(func() ruleset { r := wantRuleset([]string{"ci / checks"}); r.ID = 9; return r }())
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/app":                       protected,
		"GET repos/acme/app/rulesets?per_page=100": `[{"id": 9, "name": "Backbar main"}, {"id": 3, "name": "someone else's"}]`,
		"GET repos/acme/app/rulesets/9":            string(body),
	}}
	withHost(t, f)
	// Without --check, the checks already required are kept.
	res, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", nil, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if len(res.Changes) != 0 || len(f.writes) != 0 || res.RulesetID != 9 {
		t.Errorf("changes %v, writes %v, id %d", res.Changes, f.writes, res.RulesetID)
	}
	if strings.Join(res.RequiredChecks, "|") != "ci / checks" {
		t.Errorf("checks %v", res.RequiredChecks)
	}
}

func TestRepoProtectRepairsAWeakenedRuleset(t *testing.T) {
	weak := wantRuleset([]string{"ci / checks"})
	weak.ID, weak.Enforcement = 9, "disabled"
	weak.BypassActors = []json.RawMessage{json.RawMessage(`{"actor_id":1,"actor_type":"OrganizationAdmin","bypass_mode":"always"}`)}
	body, _ := json.Marshal(weak)
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/app":                       protected,
		"GET repos/acme/app/rulesets?per_page=100": `[{"id": 9, "name": "Backbar main"}]`,
		"GET repos/acme/app/rulesets/9":            string(body),
	}}
	withHost(t, f)
	if _, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", nil, false, false); e != nil {
		t.Fatal(e)
	}
	if len(f.writes) != 1 || !strings.HasPrefix(f.writes[0], "PUT repos/acme/app/rulesets/9 ") ||
		!strings.Contains(f.writes[0], `"enforcement":"active"`) || !strings.Contains(f.writes[0], `"bypass_actors":[]`) {
		t.Errorf("writes %v", f.writes)
	}
}

func TestRepoProtectAsksForChecksAndSuggestsThem(t *testing.T) {
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/app":                                     unprotected,
		"GET repos/acme/app/rulesets?per_page=100":               `[]`,
		"GET repos/acme/app/pulls?state=all&per_page=1":          `[{"head": {"sha": "abc"}}]`,
		"GET repos/acme/app/commits/abc/check-runs?per_page=100": `{"check_runs": [{"name": "ci / checks", "conclusion": "success"}, {"name": "ci / publish", "conclusion": "skipped"}]}`,
	}}
	withHost(t, f)
	_, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", nil, false, false)
	if e == nil || e.Code != errs.Usage || !strings.Contains(e.Remediation, "ci / checks") || strings.Contains(e.Remediation, "ci / publish") {
		t.Fatalf("got %+v", e)
	}
	if len(f.writes) != 0 {
		t.Errorf("wrote before knowing the checks: %v", f.writes)
	}
}

func TestRepoProtectDryRunWritesNothing(t *testing.T) {
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/app":                       unprotected,
		"GET repos/acme/app/rulesets?per_page=100": `[]`,
	}}
	withHost(t, f)
	res, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", []string{"ci / checks"}, false, true)
	if e != nil {
		t.Fatal(e)
	}
	if len(f.writes) != 0 || len(res.Changes) == 0 || !res.DryRun {
		t.Errorf("writes %v, changes %v", f.writes, res.Changes)
	}
}

func TestRepoProtectReportsARefusalForAPerson(t *testing.T) {
	f := &fakeHost{fail: "PATCH repos/acme/app", responses: map[string]string{
		"GET repos/acme/app":                       unprotected,
		"GET repos/acme/app/rulesets?per_page=100": `[]`,
	}}
	withHost(t, f)
	_, e := runRepoProtect(context.Background(), t.TempDir(), "acme/app", []string{"ci / checks"}, false, false)
	if e == nil || e.Code != errs.HostRefused || !e.HumanApprovalRequired || e.Retryable {
		t.Fatalf("got %+v", e)
	}
}

func TestRepoNameComesFromTheFlagOrTheOrigin(t *testing.T) {
	ctx := context.Background()
	if _, e := resolveRepoName(ctx, t.TempDir(), "not a name"); e == nil || e.Code != errs.Usage {
		t.Errorf("bad flag accepted: %+v", e)
	}
	for url, want := range map[string]string{
		"git@github.com:backbar-dev/monitor.git":     "backbar-dev/monitor",
		"https://github.com/backbar-dev/monitor":     "backbar-dev/monitor",
		"https://github.com/backbar-dev/cli.git":     "backbar-dev/cli",
		"ssh://git@github.com/backbar-dev/label.git": "backbar-dev/label",
	} {
		dir := t.TempDir()
		run(t, dir, "git", "init", "-q")
		run(t, dir, "git", "remote", "add", "origin", url)
		got, e := resolveRepoName(ctx, dir, "")
		if e != nil || got != want {
			t.Errorf("%s: got %q, %+v", url, got, e)
		}
	}
	dir := t.TempDir()
	run(t, dir, "git", "init", "-q")
	run(t, dir, "git", "remote", "add", "origin", "https://gitlab.example/acme/app.git")
	if _, e := resolveRepoName(ctx, dir, ""); e == nil || e.Code != errs.Usage {
		t.Errorf("a non-GitHub origin was accepted: %+v", e)
	}
}

func TestRepoProtectWithNoChecksForAProseRepository(t *testing.T) {
	f := &fakeHost{responses: map[string]string{
		"GET repos/acme/notes":                       unprotected,
		"GET repos/acme/notes/rulesets?per_page=100": `[]`,
	}}
	withHost(t, f)
	res, e := runRepoProtect(context.Background(), t.TempDir(), "acme/notes", nil, true, false)
	if e != nil {
		t.Fatal(e)
	}
	if len(res.RequiredChecks) != 0 || len(f.writes) != 2 {
		t.Fatalf("checks %v, writes %v", res.RequiredChecks, f.writes)
	}
	post := f.writes[1]
	if strings.Contains(post, "required_status_checks") || !strings.Contains(post, `{"type":"non_fast_forward"}`) || !strings.Contains(post, `"allowed_merge_methods":["squash"]`) {
		t.Errorf("ruleset %s", post)
	}
}
