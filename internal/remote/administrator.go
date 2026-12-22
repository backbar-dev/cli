package remote

import (
	"context"
	"encoding/json"
	"time"

	"github.com/backbar-dev/cli/internal/runx"
)

// Administrator contains only observations available to a server administrator.
// Each source can be unavailable independently. A manifest is useful only for
// the live server commit, whereas a failed attempt may target a different one.
type Administrator struct {
	// No provider export is available. Absence is not a count of zero.
	RoleHoldersKnown bool       `json:"role_holders_known"`
	Decisions        *Decisions `json:"decisions"`
	Attempt          *Attempt   `json:"attempt"`
	Manifest         *Manifest  `json:"manifest"`
	Backups          *Backups   `json:"backups"`
}

// ParseStatus keeps the normal probe usable on older or non-admin servers.
func ParseStatus(out string) (State, *Administrator, bool) {
	m := Parse(out)
	st, ok := parseState(m)
	if !ok || !st.SudoNoPass {
		return st, nil, ok
	}
	a := &Administrator{}
	a.Attempt, _ = parseAttempt(m["attempt"])
	a.Manifest, _ = parseManifest(m["manifest"], st.LiveCommit)
	a.Decisions = parseDecisions(m["decisions"], st.LiveCommit, a.Manifest)
	if backups, found := parseBackups(m["freshness"]); found {
		a.Backups = &backups
	}
	return st, a, true
}

// RunStatus retries one complete administrator capture when its manifest and
// decision report disagree about release or capture time. The retry shares a
// single 60-second budget and its output is never combined with the first.
func RunStatus(ctx context.Context, alias string) runx.Result {
	budget, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	first := Run(budget, alias, StatusScript)
	if !first.OK() {
		return first
	}
	fields := Parse(first.Output)
	state, ok := parseState(fields)
	if !ok || !state.SudoNoPass || !completeReportMismatch(fields, state.LiveCommit) || budget.Err() != nil {
		return first
	}
	second := Run(budget, alias, StatusScript)
	if second.OK() {
		if _, ok := ParseState(second.Output); ok {
			return second
		}
	}
	return first
}

// The writer replaces the version manifest first, then the decision report.
// Retry a disagreement between complete captures. Missing sources can also
// mean an older host, so never wait for one to appear.
func completeReportMismatch(m map[string]string, live string) bool {
	var manifest struct {
		Schema     string `json:"schema"`
		WrittenAt  string `json:"written_at"`
		ServerRepo struct {
			Live string `json:"live"`
		} `json:"server_repo"`
		Services []json.RawMessage `json:"services"`
	}
	var decisions struct {
		Schema    int               `json:"schema"`
		Commit    string            `json:"commit"`
		WrittenAt string            `json:"written_at"`
		Copies    []json.RawMessage `json:"copies"`
	}
	if !isCommit(live) || json.Unmarshal([]byte(m["manifest"]), &manifest) != nil ||
		manifest.Schema != manifestSchema || !isCommit(manifest.ServerRepo.Live) || manifest.Services == nil {
		return false
	}
	if json.Unmarshal([]byte(m["decisions"]), &decisions) != nil || decisions.Schema != 1 ||
		!isCommit(decisions.Commit) || decisions.Copies == nil {
		return false
	}
	if _, err := time.Parse(time.RFC3339, manifest.WrittenAt); err != nil {
		return false
	}
	if _, err := time.Parse(time.RFC3339, decisions.WrittenAt); err != nil {
		return false
	}
	return manifest.ServerRepo.Live != live || decisions.Commit != live || manifest.WrittenAt != decisions.WrittenAt
}
