package remote

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Backups contains the backup rows from Machine's freshness report.
// Timestamps use Unix seconds. A zero timestamp means it is unavailable.
type Backups struct {
	CheckedAt int64        `json:"checked_at,omitempty"`
	Job       BackupJob    `json:"job"`
	Copies    []BackupCopy `json:"copies"`
}

// BackupJob keeps freshness and the most recent recorded outcome independently.
type BackupJob struct {
	Source       string `json:"source,omitempty"`
	SeedStamp    int64  `json:"seed_stamp,omitempty"`
	Freshness    string `json:"freshness"`
	LastSuccess  int64  `json:"last_success,omitempty"`
	LastAttempt  int64  `json:"last_attempt,omitempty"`
	LatestResult string `json:"latest_result"`
}

// BackupCopy is the freshness of a declared copy's last successful backup.
type BackupCopy struct {
	Name        string `json:"name"`
	Freshness   string `json:"freshness"`
	LastSuccess int64  `json:"last_success,omitempty"`
}

// Use Machine's APP_NAME grammar for declared copies.
var copyName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// parseBackups reads the scheduled vps-job-freshness writer's freshness.json.
func parseBackups(raw string) (Backups, bool) {
	backups := Backups{
		Job:    BackupJob{Freshness: "unknown", LatestResult: "unknown"},
		Copies: []BackupCopy{},
	}
	var report struct {
		Checked int64 `json:"checked"`
		Jobs    []struct {
			Unit        string `json:"unit"`
			Source      string `json:"source"`
			Status      string `json:"status"`
			LastSuccess int64  `json:"last_success"`
			LastAttempt int64  `json:"last_attempt"`
			Result      string `json:"result"`
		} `json:"jobs"`
	}
	if json.Unmarshal([]byte(raw), &report) != nil || report.Checked <= 0 || report.Jobs == nil {
		return backups, false
	}

	backups.CheckedAt = report.Checked
	for _, job := range report.Jobs {
		lastSuccess := max(0, job.LastSuccess)
		freshness := backupFreshness(job.Status, lastSuccess)
		if job.Unit == "backup.service" {
			backups.Job = BackupJob{
				Freshness:    freshness,
				LastAttempt:  max(0, job.LastAttempt),
				LatestResult: backupResult(job.Result),
			}
			switch job.Source {
			case "record":
				backups.Job.Source, backups.Job.LastSuccess = job.Source, lastSuccess
			case "seed":
				// Machine can initialise freshness from the newest single
				// service stamp before the first recorded whole-job run.
				backups.Job.Source, backups.Job.SeedStamp = job.Source, lastSuccess
			default:
				if lastSuccess > 0 {
					backups.Job.Freshness = "unknown"
				}
			}
			continue
		}
		name, ok := strings.CutPrefix(job.Unit, "backup:")
		if ok && copyName.MatchString(name) {
			backups.Copies = append(backups.Copies, BackupCopy{
				Name:        name,
				Freshness:   freshness,
				LastSuccess: lastSuccess,
			})
		}
	}
	return backups, true
}

func backupFreshness(status string, lastSuccess int64) string {
	switch status {
	case "ok":
		if lastSuccess > 0 {
			return "current"
		}
		return "first_run"
	case "overdue":
		if lastSuccess > 0 {
			return "stale"
		}
		return "overdue"
	case "not-scheduled":
		return "not_scheduled"
	default:
		return "unknown"
	}
}

func backupResult(result string) string {
	switch result {
	case "success", "exit-code", "signal", "timeout", "oom-kill", "core-dump", "start-limit-hit":
		return result
	default:
		return "unknown"
	}
}
