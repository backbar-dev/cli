// Package manifest reads an app's backbar.yaml without invoking project tools.
package manifest

import (
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"gopkg.in/yaml.v3"
)

// Read decodes exactly one YAML object into the JSON data model. yaml.v3
// checks duplicate keys before building each map, including maps in lists.
// Leave field names and required properties to Machine's versioned schema.
func Read(r io.Reader) (map[string]any, error) {
	dec := yaml.NewDecoder(r)
	var value any
	if err := dec.Decode(&value); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("backbar.yaml is empty")
		}
		return nil, fmt.Errorf("backbar.yaml: %w", err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("backbar.yaml must contain a mapping with text keys")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, fmt.Errorf("backbar.yaml: unexpected second document at line %d", extra.Line)
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("backbar.yaml: %w", err)
	}
	if err := checkValues(value, "backbar.yaml"); err != nil {
		return nil, err
	}
	return object, nil
}

// A YAML mapping with even one non-text key decodes as map[any]any.
// Reject it before JSON encoding can silently turn an integer into a key.
func checkValues(value any, path string) error {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if err := checkValues(item, path+"."+key); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range v {
			if err := checkValues(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case map[any]any:
		return fmt.Errorf("%s must use text keys", path)
	case time.Time:
		return fmt.Errorf("%s looks like a date, quote it to use it as text", path)
	case float64:
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return fmt.Errorf("%s must use finite JSON values", path)
		}
	}
	return nil
}
