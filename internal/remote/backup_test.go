package remote

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseBackupsScheduledWriter(t *testing.T) {
	// Emitted by Machine's --notify writer with synthetic records and its
	// fake systemctl and notifier.
	got, ok := parseBackups(`{
  "checked": 1700003700,
  "last_alert": 1700003700,
  "overdue": ["backup:db","backup:waiting"],
  "watching_since": {"backup.service":1700003700,"backup:db":1700003700,"backup:new-app":1700003700,"backup:waiting":1699989300,"backup:web":1700003700,"backup:weekly":1700003700},
  "jobs": [
    {"detail":"backup.service last succeeded 62 min ago. Its last run, at 2023-11-14 23:13 UTC, did not succeed. The job exited with status 3. Its next run is at 2023-11-15 00:13 UTC.","failure_reason":"The job exited with status 3.","last_attempt":1700003600,"last_success":1700000000,"max_age":"3h","next_run":1700007200,"person_needed":false,"result":"exit-code","source":"record","status":"ok","unit":"backup.service"},
    {"detail":"The backup of db last succeeded 5 h ago, and the limit is 3 h. To see why: systemctl status backup.service; journalctl -u backup.service.","last_success":1699985700,"max_age":"3 h","person_needed":true,"source":"stamp","status":"overdue","unit":"backup:db"},
    {"detail":"The backup of new-app has not run yet; it is watched from 2023-11-14 23:15 UTC.","last_success":null,"max_age":"3 h","person_needed":false,"source":null,"status":"ok","unit":"backup:new-app"},
    {"detail":"The backup of waiting has no successful run recorded in 4 h, and the limit is 3 h. To see why: systemctl status backup.service; journalctl -u backup.service.","last_success":null,"max_age":"3 h","person_needed":true,"source":null,"status":"overdue","unit":"backup:waiting"},
    {"detail":"The backup of web last succeeded 60 min ago.","last_success":1700000100,"max_age":"3 h","person_needed":false,"source":"stamp","status":"ok","unit":"backup:web"},
    {"detail":"The backup of weekly last succeeded 20 h ago.","last_success":1699931700,"max_age":"26 h","person_needed":false,"source":"stamp","status":"ok","unit":"backup:weekly"}
  ]
}`)
	want := Backups{
		CheckedAt: 1700003700,
		Job: BackupJob{
			Source: "record", Freshness: "within_limit_at_check", LastSuccess: 1700000000,
			LastAttempt: 1700003600, LatestResult: "exit-code",
		},
		Copies: []BackupCopy{
			{Name: "db", Freshness: "overdue_at_check", LastSuccess: 1699985700},
			{Name: "new-app", Freshness: "first_run"},
			{Name: "waiting", Freshness: "overdue_at_check"},
			{Name: "web", Freshness: "within_limit_at_check", LastSuccess: 1700000100},
			{Name: "weekly", Freshness: "within_limit_at_check", LastSuccess: 1699931700},
		},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("parseBackups = %#v, %v; want %#v, true", got, ok, want)
	}
}

func TestParseBackupsJobFreshness(t *testing.T) {
	for _, tc := range []struct {
		name string
		job  string
		want BackupJob
	}{
		{"first run", `"status":"ok","last_success":null,"result":"timeout","last_attempt":1700003600`,
			BackupJob{Freshness: "first_run", LatestResult: "timeout", LastAttempt: 1700003600}},
		{"overdue without a success", `"status":"overdue","last_success":null`,
			BackupJob{Freshness: "overdue_at_check", LatestResult: "unknown"}},
		{"seed from a single service", `"source":"seed","status":"ok","last_success":1700000000`,
			BackupJob{Source: "seed", SeedStamp: 1700000000, Freshness: "within_limit_at_check", LatestResult: "unknown"}},
		{"overdue with a success", `"source":"record","status":"overdue","last_success":1699985700,"result":"exit-code"`,
			BackupJob{Source: "record", Freshness: "overdue_at_check", LatestResult: "exit-code", LastSuccess: 1699985700}},
		{"not scheduled", `"status":"not-scheduled","result":"Unexpected prose"`,
			BackupJob{Freshness: "not_scheduled", LatestResult: "unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseBackups(`{"checked":1700003700,"jobs":[{"unit":"backup.service",` + tc.job + `}]}`)
			if !ok || got.Job != tc.want {
				t.Fatalf("job = %#v, %v; want %#v, true", got.Job, ok, tc.want)
			}
		})
	}
}

func TestParseBackupsOldCheckRemainsCheckTimeEvidence(t *testing.T) {
	// An older saved sample is still a report of what its own check observed.
	got, ok := parseBackups(`{"checked":1690000000,"jobs":[{"unit":"backup.service","source":"record","status":"ok","last_success":1689990000,"last_attempt":1689999000,"result":"success"}]}`)
	if !ok || got.CheckedAt != 1690000000 || got.Job.Freshness != "within_limit_at_check" {
		t.Fatalf("old report = %#v, %v", got, ok)
	}
	if got.CheckedAt >= 1700000000 {
		t.Fatal("old check was represented as a fresh current condition")
	}
}

func TestParseBackupsUnavailable(t *testing.T) {
	for _, raw := range []string{
		"", "null", "{}", `{"checked":1700003700,"jobs":null}`, `{"jobs":[`,
		`{"jobs":[]}`, `{"checked":0,"jobs":[]}`, `{"checked":-1,"jobs":[]}`,
		`{"checked":null,"jobs":[]}`, `{"checked":1700003700.5,"jobs":[]}`,
	} {
		got, ok := parseBackups(raw)
		if ok || got.Job.Freshness != "unknown" || got.Job.LatestResult != "unknown" {
			t.Errorf("parseBackups(%q) = %#v, %v; want unknown, false", raw, got, ok)
		}
	}

	got, ok := parseBackups(`{
		"checked":1700003700,
		"config_errors":["Configuration diagnostic"],
		"jobs":[
			{"unit":"backup:odd.env","status":"overdue","detail":"Settings diagnostic"},
			{"unit":"backup:bad/name","status":"overdue"},
			{"unit":"log-export.service","status":"ok","last_success":1700003699}
		]
	}`)
	if !ok || got.Job.Freshness != "unknown" || got.Job.LatestResult != "unknown" || len(got.Copies) != 0 {
		t.Fatalf("report without backup rows = %#v, %v", got, ok)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "diagnostic") || strings.Contains(string(data), "odd.env") {
		t.Fatalf("serialized report = %s, %v", data, err)
	}
}
