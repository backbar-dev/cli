package remote

import (
	"encoding/json"
	"regexp"
	"time"
)

const manifestSchema = "backbar.version-manifest/1"

var manifestDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var manifestServiceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var manifestStates = map[string]bool{"created": true, "restarting": true, "running": true, "removing": true, "paused": true, "exited": true, "dead": true}

// ManifestService contains only administrator-useful, non-personal fields.
// Raw image references, IDs, source labels, and gateways are deliberately omitted.
type ManifestService struct {
	Name         string `json:"service"`
	Container    string `json:"container"`
	Status       string `json:"status"`
	PinnedDigest string `json:"pinned_digest"`
	Revision     string `json:"revision"`
}

// Manifest distinguishes an unavailable services list (ServicesKnown=false)
// from a measured empty list (ServicesKnown=true and Services empty).
type Manifest struct {
	WrittenAt       string            `json:"written_at"`
	ServicesKnown   bool              `json:"services_known"`
	ServicesPartial bool              `json:"services_partial"`
	Services        []ManifestService `json:"services"`
}

// parseManifest accepts only the supported Machine schema for the requested
// live release commit. It discards every field except safe service metadata.
func parseManifest(raw, live string) (*Manifest, bool) {
	if !isCommit(live) {
		return nil, false
	}
	var doc struct {
		Schema     string `json:"schema"`
		WrittenAt  string `json:"written_at"`
		ServerRepo *struct {
			Live *string `json:"live"`
		} `json:"server_repo"`
		Services json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || doc.Schema != manifestSchema || doc.ServerRepo == nil || doc.ServerRepo.Live == nil || *doc.ServerRepo.Live != live {
		return nil, false
	}
	if _, err := time.Parse(time.RFC3339, doc.WrittenAt); err != nil {
		return nil, false
	}
	m := &Manifest{WrittenAt: doc.WrittenAt}
	if string(doc.Services) == "null" || len(doc.Services) == 0 {
		return m, true
	}
	var rows []struct {
		Service   *string `json:"service"`
		Container *string `json:"container"`
		State     *string `json:"state"`
		Digest    *string `json:"pinned_digest"`
		Revision  *string `json:"revision"`
	}
	if err := json.Unmarshal(doc.Services, &rows); err != nil {
		return nil, false
	}
	m.ServicesKnown = true
	m.Services = make([]ManifestService, 0, len(rows))
	for _, row := range rows {
		if row.Service == nil || !manifestServiceName.MatchString(*row.Service) || row.State == nil || !manifestStates[*row.State] {
			m.ServicesPartial = true
			continue
		}
		container := "unknown"
		if row.Container != nil {
			name := *row.Container
			if len(name) > 0 && name[0] == '/' {
				name = name[1:]
			}
			if manifestServiceName.MatchString(name) {
				container = name
			} else {
				m.ServicesPartial = true
			}
		}
		digest := "unknown"
		if *row.State == "running" && row.Digest != nil && manifestDigest.MatchString(*row.Digest) {
			digest = *row.Digest
		} else if row.Digest != nil && !manifestDigest.MatchString(*row.Digest) {
			m.ServicesPartial = true
		}
		revision := "unknown"
		if row.Revision != nil && isCommit(*row.Revision) {
			revision = *row.Revision
		} else if row.Revision != nil {
			m.ServicesPartial = true
		}
		m.Services = append(m.Services, ManifestService{Name: *row.Service, Container: container, Status: *row.State, PinnedDigest: digest, Revision: revision})
	}
	return m, true
}
