package remote

import (
	"slices"
	"testing"
)

func TestAttemptHoldComesFromTheRecordedOutcome(t *testing.T) {
	const prefix = `{"schema":1,"updated":"2026-12-22T09:25:00Z","action":"deploy","state":"committed",`
	for _, tc := range []struct {
		fields string
		want   bool
	}{
		{`"held":true,"exit_code":0}`, false},
		{`"held":false,"exit_code":4}`, true},
	} {
		a, ok := parseAttempt(prefix + tc.fields)
		if !ok || a.Held != tc.want {
			t.Errorf("derived hold for %s = %+v", tc.fields, a)
		}
	}
}

func TestParseAttemptRollback(t *testing.T) {
	const updated = "2026-12-22T09:21:00Z"
	const head = "064d4ecd88ce6c7712ad0c4dee2c63e7e6816b74"
	raw := `{"schema":1,"updated":"` + updated + `","action":"auto","state":"rolled-back","new_head":"` + head + `","exit_code":7}` + "\n"
	attempt, ok := parseAttempt(raw)
	if !ok || attempt.Updated != updated || attempt.Action != "auto" || attempt.State != "rolled-back" || attempt.NewHead != head || attempt.ExitCode == nil || *attempt.ExitCode != 7 {
		t.Fatalf("rollback attempt = %+v, %v", attempt, ok)
	}
}

func TestParseAttemptFailedRestart(t *testing.T) {
	raw := `{"schema":1,"updated":"2026-12-22T08:00:00Z","action":"auto","state":"failed","exit_code":5}`
	attempt, ok := parseAttempt(raw)
	if !ok || attempt.State != "failed" || attempt.ExitCode == nil || *attempt.ExitCode != 5 {
		t.Fatalf("failed restart = %+v, %v", attempt, ok)
	}
}

func TestParseAttemptHold(t *testing.T) {
	raw := `{"schema":1,"updated":"2026-12-22T09:25:00.123Z","action":"deploy","state":"committed","exit_code":4,"held_services":["records","records--db"],"held_apps":["records"],"precheck_held":["records"]}`
	attempt, ok := parseAttempt(raw)
	if !ok || attempt.ExitCode == nil || *attempt.ExitCode != 4 ||
		!slices.Equal(attempt.HeldServices, []string{"records", "records--db"}) ||
		!slices.Equal(attempt.HeldApps, []string{"records"}) ||
		!slices.Equal(attempt.PrecheckHeld, []string{"records"}) {
		t.Fatalf("held app attempt = %+v, %v", attempt, ok)
	}
}

func TestParseAttemptOptionalExit(t *testing.T) {
	const base = `{"schema":1,"updated":"2026-12-22T09:25:00Z","action":"rollback",`
	attempt, ok := parseAttempt(base + `"state":"needs-attention"}`)
	if !ok || attempt.Action != "rollback" || attempt.NewHead != "" || attempt.ExitCode != nil {
		t.Fatalf("unrecorded exit = %+v, %v", attempt, ok)
	}
	attempt, ok = parseAttempt(base + `"state":"committed","exit_code":0}`)
	if !ok || attempt.ExitCode == nil || *attempt.ExitCode != 0 {
		t.Fatalf("recorded zero exit = %+v, %v", attempt, ok)
	}
}

func TestParseAttemptDoesNotTrustPlanOnlyWireFlag(t *testing.T) {
	raw := `{"schema":1,"updated":"2026-12-22T09:25:00Z","action":"auto","state":"skipped","exit_code":3,"plan_only":true}`
	attempt, ok := parseAttempt(raw)
	if !ok || attempt.PlanOnly {
		t.Fatalf("wire plan_only was trusted: %+v, %v", attempt, ok)
	}
}

func TestParseAttemptUnavailable(t *testing.T) {
	const base = `{"schema":1,"updated":"2026-12-22T09:25:00Z","action":"deploy",`
	for _, raw := range []string{
		"", "null", "{}\n", "{",
		`{"schema":2,"updated":"2026-12-22T09:25:00Z","action":"deploy","state":"commit"}`,
		`{"schema":1,"updated":"yesterday","action":"deploy","state":"commit"}`,
		`{"schema":1,"updated":"2026-12-22T09:25:00Z","action":"plan","state":"commit"}`,
		base + `"state":"success"}`,
		base + `"state":"plan","new_head":"abc"}`,
		base + `"state":"committed","exit_code":"4"}`,
		base + `"state":"committed","exit_code":9}`,
		base + `"state":"verify","exit_code":0}`,
		base + `"state":"committed","held_services":["one two"]}`,
		base + `"state":"committed","held_apps":[null]}`,
		base + `"state":"committed","precheck_held":"records"}`,
	} {
		if attempt, ok := parseAttempt(raw); ok || attempt != nil {
			t.Errorf("parseAttempt(%q) = %+v, %v", raw, attempt, ok)
		}
	}
}
