package remote

import (
	"encoding/json"
	"time"
)

// Attempt is the newest journal record, which may describe a plan.
// Keep the engine's recorded exit code alongside the interpretation.
type Attempt struct {
	PlanOnly     bool     `json:"plan_only"`
	Held         bool     `json:"held"`
	Updated      string   `json:"updated"`
	Action       string   `json:"action"`
	State        string   `json:"state"`
	NewHead      string   `json:"new_head,omitempty"`
	ExitCode     *int     `json:"exit_code,omitempty"`
	HeldServices []string `json:"held_services,omitempty"`
	HeldApps     []string `json:"held_apps,omitempty"`
	PrecheckHeld []string `json:"precheck_held,omitempty"`
}

func parseAttempt(raw string) (*Attempt, bool) {
	var summary struct {
		Schema int `json:"schema"`
		Attempt
	}
	if err := json.Unmarshal([]byte(raw), &summary); err != nil || summary.Schema != 1 {
		return nil, false
	}
	attempt := &summary.Attempt
	updated, err := time.Parse(time.RFC3339, attempt.Updated)
	if err != nil || updated.IsZero() {
		return nil, false
	}
	switch attempt.Action {
	case "deploy", "auto", "rollback":
	default:
		return nil, false
	}
	if attempt.NewHead != "" && !isCommit(attempt.NewHead) {
		return nil, false
	}
	if !validAttemptState(attempt.State, attempt.ExitCode) {
		return nil, false
	}
	for _, names := range [][]string{attempt.HeldServices, attempt.HeldApps, attempt.PrecheckHeld} {
		for _, name := range names {
			if !manifestServiceName.MatchString(name) {
				return nil, false
			}
		}
	}
	// Do not accept either derived flag from the wire.
	attempt.PlanOnly = attempt.Action == "deploy" && attempt.State == "skipped" && attempt.ExitCode != nil && *attempt.ExitCode == 0
	// Before 0.1.14 a committed precheck hold could record a zero exit.
	attempt.Held = len(attempt.PrecheckHeld) > 0 || len(attempt.HeldApps) > 0 || len(attempt.HeldServices) > 0 ||
		attempt.ExitCode != nil && (*attempt.ExitCode == 3 || *attempt.ExitCode == 4)
	return attempt, true
}

// Machine can finish an attempt without recording an exit.
func validAttemptState(state string, code *int) bool {
	switch state {
	case "plan", "prepare", "validate", "activate", "verify", "commit", "interrupted":
		return code == nil
	case "committed":
		return code == nil || *code == 0 || *code == 4
	case "skipped":
		return code == nil || *code == 0 || *code == 3
	case "failed":
		// An update can fail with exit 5 if the previous app cannot restart.
		return code == nil || *code == 1 || *code == 5 || *code == 6 || *code == 8 || *code == 75
	case "rolled-back":
		return code == nil || *code == 1 || *code == 7
	case "needs-attention":
		return code == nil || *code == 1 || *code == 5
	default:
		return false
	}
}
