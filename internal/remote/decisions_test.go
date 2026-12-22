package remote

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const decisionTime = "2026-12-22T10:01:00Z"
const publicRow = `{"row":"public-parts","subject":"Public parts","mark":"E","partial":false,"known":true,
"line":"The notice is public.","source":["backbar.yaml","backbar-decisions.yaml"],
"request":{"routes":[{"path":"/","who":"public","methods":["GET"]}]},
"grant":[{"kind":"public","target":"/","methods":["GET"],"why":"Public notice"}]}`
const approvalRow = `{"row":"approval","subject":"Approval","mark":"E","partial":false,"known":false,
"line":"Approval is unknown.","source":["runtime"]}`

func decisionFixture(runtimeObserved bool, rows, server string) string {
	return fmt.Sprintf(`{"schema":1,"runtime_observed":%t,"commit":%q,"written_at":%q,
"copies":[{"copy":"notice","image_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
"report":{"report":1,"copy":"notice","title":"Notice","rows":[%s],"server":[%s]}}]}`,
		runtimeObserved, manifestLive, decisionTime, rows, server)
}

func TestParseDecisions(t *testing.T) {
	m := &Manifest{WrittenAt: decisionTime}
	raw := decisionFixture(false, publicRow+","+approvalRow, "")
	got := parseDecisions(raw, manifestLive, m)
	if got == nil || got.Commit != manifestLive || got.RuntimeObserved || len(got.Copies) != 1 || got.Copies[0].Copy != "notice" {
		t.Fatalf("matching decision report = %#v", got)
	}
	rows := got.Copies[0].Report.Rows
	if len(rows) != 2 || rows[0]["request"] == nil || rows[0]["grant"] == nil || rows[1]["known"] != false {
		t.Fatalf("lost request, grant or unknown approval: %#v", rows)
	}
	if _, ok := rows[1]["grant"]; ok {
		t.Error("added a grant field to the unknown approval")
	}
	if parseDecisions(raw, manifestLive, nil) != nil {
		t.Error("accepted decisions without a manifest")
	}
	if parseDecisions(strings.ReplaceAll(raw, `"copy":"notice"`, `"copy":"bad name"`), manifestLive, m) != nil {
		t.Error("accepted an invalid name in both the copy and its report")
	}

	for _, tc := range []struct{ name, old, replacement string }{
		{"commit", manifestLive, strings.Repeat("a", 40)},
		{"capture", decisionTime, "2026-12-22T10:00:00Z"},
		{"copy mismatch", `"copy":"notice"`, `"copy":"other"`},
		{"report version", `"report":1`, `"report":2`},
		{"mark", `"mark":"E"`, `"mark":"X"`},
		{"source", `"backbar.yaml"`, `"other.yaml"`},
		{"missing subject", `"subject":"Public parts",`, ""},
		{"known type", `"known":true`, `"known":"true"`},
		{"grant shape", `"grant":[`, `"grant":[null,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(raw, tc.old, tc.replacement, 1)
			if !json.Valid([]byte(changed)) || parseDecisions(changed, manifestLive, m) != nil {
				t.Fatalf("expected an invalid report in well-formed JSON: %s", changed)
			}
		})
	}
}

func TestParseDecisionsRuntimeScope(t *testing.T) {
	m := &Manifest{WrittenAt: decisionTime}
	known := strings.Replace(approvalRow, `"known":false`, `"known":true`, 1)
	observed := `"observed":{"approval":{"date":"2026-12-15"}},`
	server := `{"row":"waiting-change","subject":"Waiting","line":"A change is waiting.",
"mark":"E","known":true,"partial":false,"source":["runtime"]}`
	for _, tc := range []struct{ name, rows, server string }{
		{"known runtime source", known, ""},
		{"approval with incomplete source", strings.Replace(known, `"runtime"`, `"backbar.yaml"`, 1), ""},
		{"mixed sources", strings.Replace(publicRow, `"backbar.yaml"`, `"backbar.yaml","runtime"`, 1), ""},
		{"observed on unknown row", strings.Replace(approvalRow, "{", "{"+observed, 1), ""},
		{"observation without runtime source", strings.Replace(publicRow, "{", "{"+observed, 1), ""},
		{"server claim", publicRow, server},
		{"declaration in server section", publicRow, publicRow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if parseDecisions(decisionFixture(false, tc.rows, tc.server), manifestLive, m) != nil {
				t.Fatal("accepted a runtime claim without runtime input")
			}
		})
	}
	raw := decisionFixture(true, strings.Replace(known, "{", "{"+observed, 1), server)
	got := parseDecisions(raw, manifestLive, m)
	if got == nil || !got.RuntimeObserved || got.Copies[0].Report.Rows[0]["observed"] == nil || len(got.Copies[0].Report.Server) != 1 {
		t.Fatalf("missing runtime observations: %#v", got)
	}
}

func TestParseDecisionsPayloadDepth(t *testing.T) {
	m := &Manifest{WrittenAt: decisionTime}
	for _, field := range []string{"request", "grant", "observed"} {
		for _, depth := range []int{16, 17} {
			t.Run(fmt.Sprintf("%s/%d", field, depth), func(t *testing.T) {
				// Each payload starts with an object, inside a list for grants.
				lists := depth - 1
				if field == "grant" {
					lists--
				}
				payload := `{"items":` + strings.Repeat("[", lists) + `1` + strings.Repeat("]", lists) + "}"
				if field == "grant" {
					payload = "[" + payload + "]"
				}
				row := strings.Replace(approvalRow, "{", fmt.Sprintf(`{%q:%s,`, field, payload), 1)
				got := parseDecisions(decisionFixture(true, row, ""), manifestLive, m)
				if (got != nil) != (depth == 16) {
					t.Fatalf("unexpected result at depth %d: %#v", depth, got)
				}
			})
		}
	}
}
