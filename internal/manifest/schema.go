package manifest

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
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

// Match only sizes below the minimum, leaving malformed values to the schema.
var belowMinimum = regexp.MustCompile(`^([1-9]|1[0-5])m$`)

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
				causes[i] = fieldDiagnostic(cause)
			}
			return fmt.Errorf("backbar.yaml: %w", errors.Join(causes...))
		}
		return err
	}
	return checkReferences(object)
}

func fieldDiagnostic(original *jsonschema.ValidationError) error {
	cause := original
	for len(cause.Causes) == 1 {
		cause = cause.Causes[0]
	}
	pattern, ok := cause.ErrorKind.(*kind.Pattern)
	if !ok || !belowMinimum.MatchString(pattern.Got) {
		return original
	}
	path := cause.InstanceLocation
	switch {
	case len(path) == 2 && path[0] == "resources" && path[1] == "memory":
		return errors.New("resources.memory must be at least 16m")
	case len(path) == 3 && path[0] == "services" && path[2] == "memory":
		return fmt.Errorf("services[%s].memory must be at least 16m", path[1])
	}
	return original
}
