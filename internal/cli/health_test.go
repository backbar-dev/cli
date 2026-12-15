package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/backbar-dev/cli/internal/errs"
)

func TestRepoHealth(t *testing.T) {
	old := newHostAPI
	t.Cleanup(func() { newHostAPI = old })
	newHostAPI = func() (hostAPI, *errs.Error) {
		return func(_ context.Context, method, path string, body any) ([]byte, error) {
			if path == "graphql" {
				q := body.(map[string]any)["query"].(string)
				if !strings.HasPrefix(q, "query(") {
					return nil, fmt.Errorf("expected a read query")
				}
				nodes := `[{"createdAt":"2025-01-01T00:00:00Z","updatedAt":"2025-01-02T00:00:00Z","mergedAt":"2025-01-01T00:01:00Z"},
 {"createdAt":"2025-01-01T00:00:00Z","updatedAt":"2025-01-02T00:00:00Z","mergedAt":"2025-01-01T00:02:00Z"}]`
				if strings.Contains(q, "[OPEN]") {
					nodes = `[{"number":3,"createdAt":"2020-01-01T00:00:00Z","isDraft":true,"body":"[SKIP CI]"},
 {"number":4,"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
 {"number":5,"autoMergeRequest":{},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
 {"number":6,"commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]}}]`
				}
				return []byte(`{"data":{"repository":{"pullRequests":{"nodes":` + nodes + `}}}}`), nil
			}
			if method != "GET" {
				return nil, fmt.Errorf("unexpected write")
			}
			switch path {
			case "orgs/acme/repos?per_page=100&page=1":
				return []byte(`[{"full_name":"acme/app"}]`), nil
			case "repos/acme/app/actions/workflows?per_page=100&page=1":
				return []byte(`{"workflows":[{"id":12,"name":"Build","state":"active"}]}`), nil
			case "repos/acme/app/actions/workflows/12/runs?branch=main&status=completed&per_page=30&page=1":
				return []byte(`{"workflow_runs":[{"conclusion":"failure","created_at":"today"},{"conclusion":"failure","created_at":"yesterday"},{"conclusion":"success"},{"conclusion":"failure","created_at":"earlier"}]}`), nil
			}
			return nil, fmt.Errorf("unexpected %s", path)
		}, nil
	}
	for _, asJSON := range []bool{false, true} {
		var out bytes.Buffer
		args := []string{"repo", "health", "--org", "acme", "--window", "800000h"}
		if asJSON {
			args = append(args, "--json")
		}
		if Main(args, &out, &out) != 0 {
			t.Fatal(out.String())
		}
		if asJSON {
			var env Envelope[HealthResult]
			if err := json.Unmarshal(out.Bytes(), &env); err != nil || !env.OK || len(env.Result.Repositories) != 1 {
				t.Fatal(out.String())
			}
			r := env.Result.Repositories[0]
			if r.Merged != 2 || r.MedianSeconds != 90 || len(r.Green) != 1 || r.Green[0] != 4 || len(r.Failures) != 1 || r.Failures[0].Since != "yesterday" {
				t.Fatal(r)
			}
		} else {
			for _, part := range []string{"acme/app  2 merged, median 1m30s", "Build failing on main since yesterday", "Green without auto-merge #4", "Drafts older than two days #3", "CI skip marker #3"} {
				if !strings.Contains(out.String(), part) {
					t.Fatal(out.String())
				}
			}
		}
	}
}
