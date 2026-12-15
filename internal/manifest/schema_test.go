package manifest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Run the shared draft corpus offline as part of make ci. Only a server
// sees the decisions file. Check the app side of paired examples here.
func TestMachineExamples(t *testing.T) {
	b, err := os.ReadFile("testdata/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]string
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("invalid example set: %v", err)
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			doc, err := Read(strings.NewReader(body))
			if err != nil && name != "invalid/duplicate-key.backbar.yaml" {
				t.Fatal(err)
			}
			if err == nil {
				err = Validate(doc)
			}
			switch name {
			case "invalid/pair-outbound-any-without-grant.backbar.yaml", "invalid/pair-site-max-body-without-grant.backbar.yaml":
				// These two pinned examples predate Machine's A4 correction.
				// Verify both the original GET and the corrected app without any grant.
				if strings.Contains(body, "methods: [GET]") {
					if err == nil || err.Error() != "a third-party app needs one /** route with methods [any]" {
						t.Fatalf("expected the A4 diagnostic, got %v", err)
					}
					doc, err = Read(strings.NewReader(strings.Replace(body, "methods: [GET]", "methods: [any]", 1)))
					if err == nil {
						err = Validate(doc)
					}
				}
			case "invalid/storage-names-a-file.backbar.yaml", "invalid/postgres-backup-without-postgresql.backbar.yaml":
				// The actual filesystem and database engine cannot be inferred from YAML.
				t.Skip("requires runtime evidence")
			}
			want := strings.HasPrefix(name, "valid/") || strings.HasPrefix(name, "invalid/pair-")
			if (err == nil) != want {
				t.Fatalf("want valid=%v, got %v", want, err)
			}
		})
	}
}
