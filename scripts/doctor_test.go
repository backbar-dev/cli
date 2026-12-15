package scripts_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDoctor(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile("doctor.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	write("scripts/doctor.sh", string(script))
	write("go.mod", "module example.org/demo\n\ngo 1.27.0\n\ntoolchain go1.27.5\n")
	write("go", `#!/bin/sh
test "$GOTOOLCHAIN" = local || exit 1
echo "go version $FIXTURE_GO linux/amd64"
`)
	for _, tc := range []struct{ name, version, pin, outcome, problem string }{
		{"matching", "go1.27.5", "1.27.5", "ok", ""},
		{"automatic", "go1.26.0", "1.27.5", "ok", "go:wrong_version"},
		{"old", "go1.20.1", "1.27.5", "fail", "go:too_old"},
		{"missing", "", "1.27.5", "fail", "go:missing"},
		{"drift", "go1.27.5", "1.27.4", "fail", "go_pins:pins_disagree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write("mise.toml", "[tools]\ngo = \""+tc.pin+"\"\n")
			cmd := exec.Command("bash", "scripts/doctor.sh")
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "FIXTURE_GO=" + tc.version}
			out, err := cmd.CombinedOutput()
			if (err == nil) != (tc.outcome == "ok") {
				t.Fatalf("%v: %s", err, out)
			}
			data, err := os.ReadFile(filepath.Join(dir, "doctor.json"))
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				Schema, Outcome string
				Checks          []struct{ ID, Problem string }
			}
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			var problem string
			for _, c := range report.Checks {
				if c.Problem != "" {
					problem += c.ID + ":" + c.Problem
				}
			}
			if report.Schema != "backbar.doctor/1" || report.Outcome != tc.outcome || problem != tc.problem {
				t.Fatalf("unexpected report %s", data)
			}
		})
	}
}
