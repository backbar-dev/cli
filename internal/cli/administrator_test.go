package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/backbar-dev/cli/internal/remote"
)

func TestJournalReadResults(t *testing.T) {
	for _, tc := range []struct{ exit, summary, status, text string }{
		{"0", "{}", "empty", "No update attempt recorded"},
		{"missing", "", "missing", "deployd program is missing"},
		{"2", "", "unsupported", "cannot report update attempts"},
		{"1", "{}", "unavailable", "Update journal unavailable"},
		{"0", "", "unavailable", "Update journal unavailable"},
		{"0", `{"schema":1}`, "unavailable", "Update journal unavailable"},
	} {
		_, a, ok := remote.ParseStatus("backbar_probe=1\nsudo=1\nattempt_exit=" + tc.exit + "\nattempt=" + tc.summary + "\nbackbar_probe_end=1\n")
		if !ok || a == nil || a.Attempt != nil || a.JournalStatus != tc.status {
			t.Fatalf("expected %s, got %+v", tc.status, a)
		}
		var out bytes.Buffer
		printAdministrator(&out, a)
		if !strings.Contains(out.String(), tc.text) {
			t.Errorf("missing %q in %s", tc.text, out.String())
		}
	}
}

func TestStatusAdministratorObservationsAreScopedAndIndependent(t *testing.T) {
	dir := serverFixture(t, "")
	const live = "775964858ad00ee2babc78ff732430bfec9acb0a"
	const target = "064d4ecd88ce6c7712ad0c4dee2c63e7e6816b74"
	manifest := `{"schema":"backbar.version-manifest/1","written_at":"2026-12-22T08:00:00Z","server_repo":{"live":"` + live + `","last_deployed":"` + live + `","held_after_rollback":"` + target + `"},"services":[{"service":"records","container":"/deploy-records-1","state":"running","pinned_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}],"gateways":[]}`
	attempt := `{"schema":1,"updated":"2026-12-22T07:59:00Z","action":"auto","state":"rolled-back","new_head":"` + target + `","exit_code":7}`
	backups := `{"checked":1766390400,"jobs":[{"unit":"backup.service","source":"record","status":"overdue","last_success":1766383200,"last_attempt":1766390100,"result":"exit-code"}]}`
	decisions := `{"schema":1,"runtime_observed":false,"commit":"` + live + `","written_at":"2026-12-22T08:00:00Z","copies":[{
"copy":"records","image_digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
"report":{"report":1,"copy":"records","title":"Records","server":[],"rows":[
{"row":"public-parts","subject":"Public pages","extra":"unrecognised report field","mark":"E","known":true,"partial":false,"line":"Only the public notice is available.\u001b","source":["backbar.yaml","backbar-decisions.yaml"],"grant":[{"kind":"public","target":"/","why":"public notice"}]}]}}]}`
	adminLines := "decisions=" + strings.ReplaceAll(decisions, "\n", "") + "\nattempt_exit=0\nattempt=" + attempt + "\nmanifest=" + manifest + "\nfreshness=" + backups + "\n"

	answer := probeAnswer(live, "inactive", "success", "")
	answer = strings.Replace(answer, "backbar_probe_end=1", adminLines+"backbar_probe_end=1", 1)
	fakeSSH(t, answer)
	code, env, raw := cli(t, "status", "--dir", dir)
	if code != 0 || get(env, "result", "remote", "administrator", "attempt", "new_head") != target {
		t.Fatalf("attempt not reported: %d %s", code, raw)
	}
	if get(env, "result", "remote", "administrator", "attempt", "exit_code") != float64(7) || get(env, "result", "remote", "administrator", "attempt", "state") != "rolled-back" {
		t.Fatalf("rollback attempt mismatch: %s", raw)
	}
	if strings.Contains(raw, "unrecognised report field") {
		t.Fatal("unexpected row field passed through")
	}
	if !strings.Contains(raw, `"public notice"`) {
		t.Fatalf("missing grant reason: %s", raw)
	}
	var out bytes.Buffer
	if Main([]string{"status", "--dir", dir}, &out, &out) != 0 {
		t.Fatal(out.String())
	}
	if strings.ContainsRune(out.String(), '\x1b') {
		t.Fatal("unprintable report character reached the terminal")
	}
	for _, text := range []string{"No runtime observations in the decision report", "Approval unknown", "different image running", "Only the public notice", "rolled-back", "exit 7", "failed (exit-code)"} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("missing %q in %s", text, out.String())
		}
	}
	// A request line alone must never describe a grant.
	_, a, ok := remote.ParseStatus(answer)
	if !ok || a == nil || a.Decisions == nil {
		t.Fatal("expected a decision report")
	}
	a.Decisions.Copies[0].Report.Rows[0]["grant"] = nil
	out.Reset()
	printDecisions(&out, a)
	if !strings.Contains(out.String(), "Public pages  not granted") || strings.Contains(out.String(), "Only the public notice") {
		t.Fatalf("a null grant appeared granted: %s", out.String())
	}
	manifestResult := get(env, "result", "remote", "administrator", "manifest").(map[string]any)
	services := manifestResult["services"].([]any)
	service := services[0].(map[string]any)
	if service["service"] != "records" || service["pinned_digest"] != "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("running service missing: %s", raw)
	}
	if get(env, "result", "remote", "administrator", "backups", "job", "latest_result") != "exit-code" || get(env, "result", "remote", "administrator", "backups", "job", "freshness") != "overdue_at_check" {
		t.Fatalf("backup attempt and last success were conflated: %s", raw)
	}

	// An earlier capture of the same release can describe different containers.
	earlier := strings.Replace(answer, "2026-12-22T08:00:00Z", "2026-12-22T07:58:00Z", 1)
	if _, a, ok := remote.ParseStatus(earlier); !ok || a == nil || a.Manifest == nil || a.Decisions != nil {
		t.Fatal("combined different captures of the same release")
	}
	stale := strings.Replace(answer, "release_commit="+live, "release_commit="+target, 1)
	stale = strings.Replace(stale, "deploy_link=/opt/deploy-releases/"+live, "deploy_link=/opt/deploy-releases/"+target, 1)
	fakeSSH(t, stale)
	code, env, raw = cli(t, "status", "--dir", dir)
	if code != 0 || get(env, "result", "remote", "administrator", "manifest") != nil || strings.Contains(raw, "public notice") || get(env, "result", "remote", "administrator", "backups", "job", "latest_result") != "exit-code" {
		t.Fatalf("stale manifest should be absent while independent backup remains: %d %s", code, raw)
	}

	noSudo := strings.Replace(answer, "sudo=1", "sudo=0", 1)
	fakeSSH(t, noSudo)
	code, env, raw = cli(t, "status", "--dir", dir)
	if code != 0 || get(env, "result", "remote", "administrator") != nil || strings.Contains(raw, "records") || strings.Contains(raw, target) || strings.Contains(raw, "exit-code") {
		t.Fatalf("administrator fields leaked without sudo: %d %s", code, raw)
	}
}

func TestStatusSeparatesPlanAndLegacyHold(t *testing.T) {
	const start = "backbar_probe=1\nsudo=1\nattempt_exit=0\nattempt=" + `{"schema":1,"updated":"2026-12-22T08:00:00Z","action":"deploy","exit_code":0,`
	for _, tc := range []struct {
		record, want, unwanted string
		plan, held             bool
	}{
		{`"state":"skipped"}`, "Plan only", "deploy  skipped", true, false},
		{`"state":"committed","precheck_held":["records"]}`, "Held at precheck  records", "exit 0", false, true},
		{`"state":"committed"}`, "exit 0", "changes held", false, false},
	} {
		_, a, ok := remote.ParseStatus(start + tc.record + "\nbackbar_probe_end=1\n")
		if !ok || a == nil || a.Attempt == nil || a.Attempt.PlanOnly != tc.plan || a.Attempt.Held != tc.held || a.Attempt.ExitCode == nil || *a.Attempt.ExitCode != 0 {
			t.Fatalf("lost the recorded exit or misclassified %s", tc.record)
		}
		var b bytes.Buffer
		printAdministrator(&b, a)
		if !strings.Contains(b.String(), tc.want) || strings.Contains(b.String(), tc.unwanted) {
			t.Fatalf("unexpected rendering of %s: %s", tc.record, b.String())
		}
	}
}

func TestSeededBackupIsAnEstimate(t *testing.T) {
	_, a, ok := remote.ParseStatus("backbar_probe=1\nsudo=1\nfreshness=" +
		`{"checked":1700003700,"jobs":[{"unit":"backup.service","source":"seed","status":"ok","last_success":1700000000}]}` +
		"\nbackbar_probe_end=1\n")
	if !ok || a == nil || a.Backups == nil || a.Backups.Job.LastSuccess != 0 {
		t.Fatal("individual service stamp gave a whole-job success")
	}
	var b bytes.Buffer
	printBackups(&b, a.Backups)
	if !strings.Contains(b.String(), "Last success  unknown") || !strings.Contains(b.String(), "Freshness estimate from one service  2023-11-14T22:13:20Z") {
		t.Fatal(b.String())
	}
}

func TestDecisionWarningsPrecedeGrants(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	copies := []remote.CopyDecisions{}
	for _, name := range []string{"notes", "letters"} {
		copies = append(copies, remote.CopyDecisions{
			Copy: name, ImageDigest: &digest,
			Report: &remote.DecisionReport{
				Server: []map[string]any{
					{"row": "waiting-change", "line": "A change is waiting.\x1b"},
					{"row": "no-administrator-key", "line": "No administrator signing key."},
				},
				Rows: []map[string]any{
					{"row": "email", "line": "Sends email", "grant": []any{"email"}},
					{"row": "approval", "known": false, "line": "Approval unknown.\n"},
				},
			},
		})
	}
	var out bytes.Buffer
	printDecisions(&out, &remote.Administrator{
		Manifest:  &remote.Manifest{},
		Decisions: &remote.Decisions{RuntimeObserved: true, Copies: copies},
	})
	text := out.String()
	for _, warning := range []string{"A change is waiting.", "No administrator signing key."} {
		if strings.Count(text, warning) != 1 || strings.Index(text, warning) > strings.Index(text, "notes  requested") {
			t.Fatalf("expected one server warning before the copies: %s", text)
		}
	}
	if strings.ContainsRune(text, '\x1b') || strings.Count(text, "Approval unknown.\n      Sends email") != 2 {
		t.Fatalf("expected a plain approval warning before each grant: %s", text)
	}
}
