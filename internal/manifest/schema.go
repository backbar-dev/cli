package manifest

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Draft source: backbar-dev/machine at 085897e5cd364b2fb18606b76af9d8b8975bd425.
// Refresh both schema and fixtures from the CLI root with
// python3 scripts/sync-lint.py ../machine/spec/backbar-yaml/v1
//
//go:embed backbar.schema.json
var schemaJSON []byte

var schema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	const name = "https://github.com/backbar-dev/machine/spec/backbar-yaml/v1/backbar.schema.json"
	if err := c.AddResource(name, doc); err != nil {
		return nil, err
	}
	return c.Compile(name)
})

// Validate checks the app document alone. Server decisions belong to the gate.
func Validate(object map[string]any) error {
	s, err := schema()
	if err != nil {
		return err
	}
	if err := s.Validate(object); err != nil {
		// The schema is embedded. Report each field error against the author's file.
		if v, ok := err.(*jsonschema.ValidationError); ok && len(v.Causes) > 0 {
			causes := make([]error, len(v.Causes))
			for i, cause := range v.Causes {
				causes[i] = cause
			}
			return fmt.Errorf("backbar.yaml: %w", errors.Join(causes...))
		}
		return err
	}
	return checkReferences(object)
}
