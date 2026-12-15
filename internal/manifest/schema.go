package manifest

import (
	"bytes"
	_ "embed"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Draft source: backbar-dev/machine at c283d6d1a61c3b910eed9c6419a04c2dc227a21e.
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
	const name = "backbar.schema.json"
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
		return err
	}
	return checkReferences(object)
}
