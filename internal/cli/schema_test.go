package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/shape"
)

var update = flag.Bool("update", false, "record each command's current output shape in schemas/")

func schemaFile(path string, version int) string {
	return filepath.Join("..", "..", "schemas", fmt.Sprintf("%s.v%d.json", strings.ReplaceAll(path, " ", "-"), version))
}

// TestOutputSchemasAreCompatible holds every command's JSON output to the
// shape its schema version promised: a promised field may not disappear or
// change type. New fields are allowed, and recorded with -update, so that
// the next change is held to them too.
func TestOutputSchemasAreCompatible(t *testing.T) {
	for _, s := range specs {
		current, ok := OutputShape(s.path)
		if !ok {
			t.Errorf("%s has no output shape", s.path)
			continue
		}
		file := schemaFile(s.path, s.schemaVersion)
		if *update {
			b, _ := json.MarshalIndent(OutputSchema{Command: s.path, SchemaVersion: s.schemaVersion, Fields: current}, "", "  ")
			if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: no recorded schema %s; run go test ./internal/cli -run TestOutputSchemas -update", s.path, file)
			continue
		}
		var promised OutputSchema
		if err := json.Unmarshal(b, &promised); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, f := range shape.Missing(promised.Fields, current) {
			t.Errorf("%s v%d promised %s (%s), which is gone or retyped: bump schema_version instead", s.path, s.schemaVersion, f.Path, f.Type)
		}
		if len(current) != len(promised.Fields) {
			t.Errorf("%s gained fields since %s was recorded; record them with -update", s.path, file)
		}
	}
}

// Every envelope carries the fields an agent relies on.
func TestEnvelopeCarriesTheContract(t *testing.T) {
	need := map[string]string{
		"schema_version": "integer", "command": "string", "ok": "boolean",
		"error": "object|null", "error.code": "string", "error.message": "string",
		"error.retryable": "boolean", "error.agent_can_remediate": "boolean",
		"error.human_approval_required": "boolean",
	}
	for _, s := range specs {
		fields, _ := OutputShape(s.path)
		have := map[string]string{}
		for _, f := range fields {
			have[f.Path] = f.Type
		}
		for p, typ := range need {
			if have[p] != typ {
				t.Errorf("%s: %s is %q, want %q", s.path, p, have[p], typ)
			}
		}
	}
}

func TestCatalogue(t *testing.T) {
	var out bytes.Buffer
	if code := Main([]string{"schema", "commands", "--json"}, &out, &out); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var env Envelope[Catalogue]
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, c := range env.Result.Commands {
		names[c.Name] = true
		if c.Interactive {
			t.Errorf("%s is interactive", c.Name)
		}
		for _, f := range c.Flags {
			if f.Name == "force" || f.Name == "yes" {
				t.Errorf("%s has a --%s flag; refusals are never overridden from the CLI", c.Name, f.Name)
			}
		}
	}
	for _, want := range []string{"guide", "context", "doctor", "init", "check", "status", "deploy wait", "repo protect", "schema commands"} {
		if !names[want] {
			t.Errorf("catalogue lacks %s", want)
		}
	}
	if len(env.Result.ErrorCodes) == 0 {
		t.Error("catalogue lists no error codes")
	}
}

func TestErrorCodesAreConsistent(t *testing.T) {
	for _, s := range errs.Catalogue() {
		if s.ExitCode < 1 || s.ExitCode > 5 {
			t.Errorf("%s exit code %d", s.Code, s.ExitCode)
		}
		if s.Meaning == "" {
			t.Errorf("%s has no meaning", s.Code)
		}
		if s.ExitCode == errs.ExitTransient && !s.Retryable {
			t.Errorf("%s is transient but not retryable", s.Code)
		}
		e := errs.New(s.Code, "", "x")
		if e.Retryable != s.Retryable || e.HumanApprovalRequired != s.HumanApprovalRequired || e.AgentCanRemediate != s.AgentCanRemediate {
			t.Errorf("%s: New does not carry the catalogue's flags", s.Code)
		}
	}
}

// Every command answers --json with a parseable envelope, even when it fails.
func TestEveryCommandPrintsJSON(t *testing.T) {
	empty := t.TempDir()
	for _, args := range [][]string{
		{"guide"}, {"guide", "security"}, {"guide", "nope"}, {"context", "--dir", empty},
		{"check", "--dir", empty}, {"status", "--dir", empty}, {"init", "--dir", empty},
		{"deploy", "wait", "--dir", empty, "--timeout", "0"}, {"repo", "protect", "--dir", empty}, {"schema", "output", "status"}, {"version"},
	} {
		var out, errw bytes.Buffer
		Main(append(args, "--json"), &out, &errw)
		var env map[string]any
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Errorf("%v: %v\n%s", args, err, out.String())
			continue
		}
		if env["schema_version"] != float64(1) {
			t.Errorf("%v: schema_version %v", args, env["schema_version"])
		}
		if (env["ok"] == true) != (env["error"] == nil) {
			t.Errorf("%v: ok and error disagree", args)
		}
	}
}
