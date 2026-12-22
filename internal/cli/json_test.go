package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatusJSONControlEscapes(t *testing.T) {
	for _, tc := range []struct{ name, input, encoded string }{
		{"Unicode and HTML", "Café <東京> & 👩‍🔬", "Café <東京> & 👩‍🔬"},
		{"DEL and C1", "\u007f\u0080\u0085\u009f", `\u007f\u0080\u0085\u009f`},
		{"bidi marks", "\u061c\u200e\u200f", `\u061c\u200e\u200f`},
		{"bidi formatting", "a\u202a\u202eé\u2066\u2069b", `a\u202a\u202eé\u2066\u2069b`},
		{"literal escape", `\u202e`, `\\u202e`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			emit(&app{json: true, out: &out}, "status", StatusResult{Local: Local{Branch: tc.input}}, nil, nil)
			raw := out.String()
			if !strings.Contains(raw, "\n      \"branch\": \""+tc.encoded+"\",\n") || !strings.HasSuffix(raw, "}\n") {
				t.Fatalf("unexpected status JSON formatting: %q", raw)
			}
			var env Envelope[StatusResult]
			if err := json.Unmarshal([]byte(raw), &env); err != nil {
				t.Fatal(err)
			}
			if !env.OK || env.Command != "status" || env.Result.Local.Branch != tc.input {
				t.Fatalf("status did not round trip: %q", raw)
			}
		})
	}
}
