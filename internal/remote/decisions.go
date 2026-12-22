package remote

import (
	"encoding/json"
	"strings"
)

// Decisions describes the release's requested images and grants. It is not
// evidence that a particular container served traffic or enforced a grant.
type Decisions struct {
	RuntimeObserved bool            `json:"runtime_observed"`
	Commit          string          `json:"commit"`
	WrittenAt       string          `json:"written_at"`
	Copies          []CopyDecisions `json:"copies"`
}

type CopyDecisions struct {
	Copy        string          `json:"copy"`
	ImageDigest *string         `json:"image_digest"`
	Report      *DecisionReport `json:"report"`
}

// Keep Machine's documented row fields intact. A missing grant, an explicit null
// (a needed grant is absent) and a list of grants mean different things.
// Machine owns the vocabulary and the explanations, including each source.
type DecisionReport struct {
	Report int              `json:"report"`
	Copy   string           `json:"copy"`
	Title  string           `json:"title"`
	Server []map[string]any `json:"server"`
	Rows   []map[string]any `json:"rows"`
}

func parseDecisions(raw, live string, manifest *Manifest) *Decisions {
	if manifest == nil || !json.Valid([]byte(raw)) {
		return nil
	}
	var file struct {
		Schema int `json:"schema"`
		Decisions
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&file) != nil || file.Schema != 1 || file.Commit != live ||
		file.WrittenAt != manifest.WrittenAt || file.Copies == nil {
		return nil
	}
	seen := make(map[string]bool)
	for _, c := range file.Copies {
		if !copyName.MatchString(c.Copy) || seen[c.Copy] {
			return nil
		}
		seen[c.Copy] = true
		if c.ImageDigest != nil && !manifestDigest.MatchString(*c.ImageDigest) {
			return nil
		}
		if r := c.Report; r != nil && (r.Report != 1 || r.Copy != c.Copy || !validRows(r.Rows) || !validRows(r.Server)) {
			return nil
		}
	}
	return &file.Decisions
}

// The row envelope belongs to the versioned report. Request and observation
// details vary by row. Keep those payloads in Machine's vocabulary and discard
// any additional envelope fields before they reach an administrator.
func validRows(rows []map[string]any) bool {
	if rows == nil {
		return false
	}
	for _, row := range rows {
		switch row["mark"] {
		case "E", "S", "A", "E/A", "E/S":
		default:
			return false
		}
		for _, key := range []string{"row", "subject", "line"} {
			if _, ok := row[key].(string); !ok {
				return false
			}
		}
		for _, key := range []string{"known", "partial"} {
			if _, ok := row[key].(bool); !ok {
				return false
			}
		}
		sources, ok := row["source"].([]any)
		if !ok || len(sources) == 0 {
			return false
		}
		for _, source := range sources {
			switch source {
			case "backbar.yaml", "backbar-decisions.yaml", "runtime":
			default:
				return false
			}
		}
		for k, v := range row {
			switch k {
			case "row", "subject", "line", "mark", "known", "partial", "source":
			case "request", "observed":
				if _, ok := v.(map[string]any); !ok {
					return false
				}
			case "grant":
				if v != nil {
					grants, ok := v.([]any)
					if !ok {
						return false
					}
					for _, grant := range grants {
						if _, ok := grant.(map[string]any); !ok {
							return false
						}
					}
				}
			default:
				delete(row, k)
			}
		}
	}
	return true
}
