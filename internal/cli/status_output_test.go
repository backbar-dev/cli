package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/remote"
)

func TestPrintStatusMissingObservations(t *testing.T) {
	var out bytes.Buffer
	printStatus(&out, StatusResult{
		Local:  Local{Branch: "main", DeployBranch: "main", OriginTipSource: "unavailable"},
		Remote: &Remote{State: &remote.State{ReleaseTree: true, LastOutcome: "unknown"}},
	})
	got := out.String()
	for _, want := range []string{
		"branch main at unknown (signature unknown)",
		"origin/main is unavailable",
		"selected release unknown",
		"last recorded deployment unknown",
		"auto-deploy service unknown, unit result unknown",
		"host layer applied unknown, current: unknown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "ahead 0") || strings.Contains(got, "last deploy line") {
		t.Errorf("reported missing observations: %s", got)
	}
}

func TestPrintStatusCountsBelongToComparedTip(t *testing.T) {
	r, e := runStatus(t.Context(), serverFixture(t, ""), "", "main", true, true)
	if e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	printStatus(&out, r)
	if !strings.Contains(out.String(), "ahead 0, behind 0") {
		t.Fatalf("missing measured counts: %s", out.String())
	}
	// A later lookup can replace the cached origin tip without fetching it.
	r.Local.OriginTip, r.Local.OriginTipSource = strings.Repeat("a", 40), "ls-remote"
	out.Reset()
	printStatus(&out, r)
	if !strings.Contains(out.String(), "aaaaaaaaaaaa (ls-remote)") || strings.Contains(out.String(), "ahead 0") {
		t.Fatalf("wrong origin comparison: %s", out.String())
	}
}

func TestPrintStatusRemovesControlCharacters(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	r := StatusResult{
		Local: Local{OriginTipSource: "unavailable"},
		Remote: &Remote{
			Target: Target{Alias: "fixture-admin"},
			State: &remote.State{
				AutoDeploy:     remote.AutoDeploy{ActiveState: "ac\ttive", Result: "suc\x1bcess"},
				LastDeployLine: "de\tploy finished",
				LastOutcome:    "probes_passed",
				Held:           "12\t345\x1b67890",
				Conformance: remote.Conformance{
					Available: true, Checked: 1, CheckedAt: "2026-12-22\x1bT10:\t00:00Z",
				},
				Unavailable: []string{"backup \x1bdata unavailable"},
			},
			Administrator: &remote.Administrator{
				Attempt: &remote.Attempt{
					Updated: "2026-12-22T10:\t01:00Z", Action: "au\tto", State: "rolled-\x1bback",
					HeldApps: []string{"re\tcords"}, HeldServices: []string{"records--\x1bdb"},
					PrecheckHeld: []string{"rec\tords"},
				},
				Manifest: &remote.Manifest{
					WrittenAt: "2026-12-22T09:\t59:00Z", ServicesKnown: true,
					Services: []remote.ManifestService{{
						Name: "re\x1bcords", Container: "deploy-records-\t1", Status: "exi\x1bted", Revision: "unknown",
					}},
				},
				Decisions: &remote.Decisions{
					Copies: []remote.CopyDecisions{
						{Copy: "bro\tken"},
						{
							Copy: "re\tcords", ImageDigest: &digest,
							Report: &remote.DecisionReport{Rows: []map[string]any{
								{"grant": []any{map[string]any{"kind": "public"}}, "line": "Public \tno\x1btice"},
							}},
						},
					},
				},
				Backups: &remote.Backups{
					Job: remote.BackupJob{LatestResult: "exit-\x1bcode", Freshness: "over\tdue"},
					Copies: []remote.BackupCopy{{
						Name: "rec\tords", Freshness: "not\x1b scheduled",
					}},
				},
			},
		},
	}
	var out bytes.Buffer
	printStatus(&out, r)
	got := out.String()
	if strings.ContainsAny(got, "\t\x1b") {
		t.Errorf("status output contains a control character:\n%q", got)
	}
	for _, want := range []string{
		"auto-deploy service active, unit result success, last deploy line deploy finished",
		"held commit 1234567890",
		"conformance: 0 of 1 failed (2026-12-22T10:00:00Z)",
		"not read: backup data unavailable",
		"Update 2026-12-22T10:01:00Z  auto  rolled-back",
		"Held apps  records",
		"Held services  records--db",
		"Held at precheck  records",
		"broken  decisions unavailable",
		"records  requested sha256:aaaaaaaaaaaa",
		"Public notice",
		"Containers observed 2026-12-22T09:59:00Z",
		"records (deploy-records-1)  exited",
		"failed (exit-code)",
		"Last success  unknown  overdue",
		"records  last success unknown  not scheduled",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("status output is missing %q", want)
		}
	}
}

func TestResolveTargetAliasBounds(t *testing.T) {
	fakeSSH(t)
	dir := serverFixture(t, "")
	maxAlias := strings.Repeat("a", 60) + "._-0"
	t.Setenv("FAKE_SSH_KNOWN", "m "+maxAlias)
	for _, alias := range []string{"m", maxAlias} {
		target, err := resolveTarget(context.Background(), dir, alias)
		if err != nil || target.Alias != alias || !target.Configured {
			t.Errorf("valid alias %q: target %+v, error %v", alias, target, err)
		}
	}
	for _, alias := range []string{maxAlias + "a", "fixture admin", "-fixture"} {
		target, err := resolveTarget(context.Background(), dir, alias)
		if err == nil || err.Code != errs.Usage || target.Configured {
			t.Errorf("invalid alias %q: target %+v, error %v", alias, target, err)
		}
	}
}

func TestStatusSSHFailureUsesOnlyStderrDiagnostic(t *testing.T) {
	const unwantedStdout = "fixture stdout must stay private"
	const unwantedStderr = "second diagnostic must stay private"
	const firstDiagnostic = "ssh: connection closed"
	const capRunes = 200
	dir := serverFixture(t, "")
	log := fakeSSH(t, "EXIT:255\n"+unwantedStdout+"\n")
	t.Setenv("BASE_FAKE_SSH", os.Getenv("BACKBAR_SSH"))
	fixture := filepath.Dir(log)
	write(t, filepath.Join(fixture, "stderr"),
		"ssh: connec\ttion \x1bclosed "+strings.Repeat("é", capRunes+10)+"\n"+unwantedStderr+"\n", 0o600)
	wrapper := filepath.Join(fixture, "ssh-with-stderr")
	write(t, wrapper, `#!/bin/sh
"$BASE_FAKE_SSH" "$@"
code=$?
if [ "$code" = 255 ]; then cat "$FAKE_SSH_DIR/stderr" >&2; fi
exit "$code"
`, 0o755)
	t.Setenv("BACKBAR_SSH", wrapper)

	args := []string{"status", "--offline", "--dir", dir}
	code, env, raw := cli(t, args...)
	if code != errs.ExitTransient || errCode(env) != string(errs.SSHUnreachable) {
		t.Fatalf("status exit %d: %s", code, raw)
	}
	message, _ := get(env, "error", "message").(string)
	diagnostic, ok := strings.CutPrefix(message, "no answer from fixture-admin: ")
	if !ok || !strings.HasPrefix(diagnostic, firstDiagnostic) ||
		utf8.RuneCountInString(diagnostic) != capRunes || strings.ContainsAny(diagnostic, "\t\x1b\n\ufffd") {
		t.Errorf("unexpected SSH diagnostic: %q", message)
	}
	var out, stderr bytes.Buffer
	if code := Main(args, &out, &stderr); code != errs.ExitTransient {
		t.Fatalf("human status exit %d: %q", code, stderr.String())
	}
	human := out.String() + stderr.String()
	if !strings.Contains(human, message) || strings.ContainsAny(human, "\t\x1b") {
		t.Errorf("unexpected human status output: %q", human)
	}
	for _, output := range []string{raw, human} {
		if strings.Contains(output, unwantedStdout) || strings.Contains(output, unwantedStderr) {
			t.Errorf("status reports extra SSH output: %q", output)
		}
	}
}

func TestStatusSSHWaitDelayDiscardsCompleteReply(t *testing.T) {
	const privateLine = "complete fixture response"
	live := strings.Repeat("b", 40)
	dir := serverFixture(t, "")
	log := fakeSSH(t, probeAnswer(live, "inactive", "success", "deploy_line="+privateLine))
	t.Setenv("BASE_FAKE_SSH", os.Getenv("BACKBAR_SSH"))
	wrapper := filepath.Join(filepath.Dir(log), "ssh-with-inherited-pipe")
	write(t, wrapper, `#!/bin/sh
if [ "$1" = -G ]; then exec "$BASE_FAKE_SSH" "$@"; fi
"$BASE_FAKE_SSH" "$@" || exit "$?"
sleep 1 2>/dev/null &
exit 0
`, 0o755)
	t.Setenv("BACKBAR_SSH", wrapper)

	var out, stderr bytes.Buffer
	code := Main([]string{"status", "--offline", "--dir", dir}, &out, &stderr)
	got := out.String() + stderr.String()
	if code != errs.ExitTransient || !strings.Contains(got, "connection to fixture-admin did not close cleanly") {
		t.Fatalf("status exit %d: %q", code, got)
	}
	if strings.Contains(got, privateLine) || strings.Contains(got, live[:12]) {
		t.Fatalf("status reported data from the discarded reply: %q", got)
	}
}

func TestStatusUnknownSiteStamp(t *testing.T) {
	dir := serverFixture(t, "")
	commit := strings.Repeat("a", 40)
	answer := probeAnswer(commit, "inactive", "success", "")
	fakeSSH(t, strings.Replace(answer, "site_applied="+commit, "site_applied=unknown", 1))
	code, env, raw := cli(t, "status", "--offline", "--dir", dir)
	if code != 0 || get(env, "result", "remote", "host_layer_current") != nil {
		t.Fatalf("expected an unknown comparison for an unresolved site stamp: %s", raw)
	}
}
