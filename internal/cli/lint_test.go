package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/backbar-dev/circuit/backbar/declaration"
)

func TestLintWithoutToolchain(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const minimal = "backbar: 1\nname: notes\ntitle: Notes\nsite: {port: 8000, health: {command: [CMD, /health]}}\ndata: {class: none}\nroutes: [{path: /, methods: [GET], who: user}]\n"
	whole := strings.Replace(minimal, "path: /, methods: [GET]", "path: /**, methods: [any]", 1)
	const frame = "browser: {framable: true}\n"
	refusal := declaration.CheckFile([]byte(whole + frame)).Err()
	if refusal == nil || !strings.Contains(refusal.Error(), "(A2.5)") {
		t.Fatalf("expected Circuit's A2.5 refusal, got %v", refusal)
	}
	for _, tc := range []struct {
		name, body, contains string
		code                 int
	}{
		{"missing", "", "backbar.yaml", 1},
		{"valid", minimal, "draft", 0},
		{"duplicate", minimal + "title: More\n", "line 7", 1},
		{"deploy strategy belongs to the server", minimal + "deploy: {strategy: recreate}\n", "Remove the deploy block from backbar.yaml. The server owner chooses deploy.strategy in backbar-decisions.yaml.", 1},
		{"retired migration", minimal + "deploy: {migration: compatible}\n", "Remove deploy.migration from backbar.yaml and delete deploy if it is empty.", 1},
		{"typo", minimal + "titel: More\n", "titel", 1},
		{"memory unit", minimal + "resources: {memory: 96}\n", "/resources/memory", 1},
		{"small ceiling", minimal + "resources: {memory: 15m}\n", "resources.memory must be at least 16m", 1},
		{"minimum ceiling", minimal + "resources: {memory: 16m}\n", "draft", 0},
		// A4 constrains a whole-site rule. A specific route is not such a rule.
		{"specific route", minimal + "login: own\n", "draft", 0},
		{"partial site", strings.Replace(minimal, "path: /,", "path: /**,", 1) + "login: own\n", "a third-party app needs one /** route with methods [any]", 1},
		{"whole site", whole + "login: own\n", "draft", 0},
		{"own framing", minimal + frame, "draft", 0},
		{"product framing", whole + frame, refusal.Error(), 1},
		{"variable", minimal + "run: {environment: {TEAM_ID: 17}}\n", "/run/environment/TEAM_ID", 1},
		{"service variable", minimal + "services: [{name: worker, image: app, environment: {SECONDS: 10}}]\n", "/services/0/environment/SECONDS", 1},
		{"dotted key", minimal + "run: {environment: {BAD.KEY: 17}}\n", "$.run.environment.BAD.KEY: expected string", 1},
		{"duplicate worker", minimal + "services: [{name: worker, image: app, memory: 1m}, {name: worker, image: app, memory: 1m}]\n", "services: worker asks for memory: 1m,", 1},
		{"default port", strings.Replace(minimal, "port: 8000, ", "", 1), "draft", 0},
		{"copy address", strings.Replace(minimal, "port: 8000", "subdomain: notes", 1), "subdomain", 1},
		{"both", minimal, "both backbar.yaml and app.yaml", 1},
		{"too large", minimal + "#" + strings.Repeat("a", declaration.MaxFileBytes-len(minimal)), "256 KiB", 1},
		{"at limit", minimal + "#" + strings.Repeat("a", declaration.MaxFileBytes-len(minimal)-1), "draft", 0},
		{"second document", minimal + "---\nname: other\n", "more than one", 1},
		{"ambiguous title", strings.Replace(minimal, "Notes", "yes", 1), "quote", 1},
		{"small service", minimal + "services: [{name: worker, image: app, memory: 1m}]\n", "services[0].memory must be at least 16m", 1},
		{"retired browser scalar", whole + "browser: own\n", "at '/browser': expected object", 1},
		{"wrong port", strings.Replace(minimal, "8000", "70000", 1), "port", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.body != "" {
				if err := os.WriteFile(filepath.Join(dir, "backbar.yaml"), []byte(tc.body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "both" {
				write(t, filepath.Join(dir, "app.yaml"), "name: notes", 0600)
			}
			// In an app, lint reads only the declaration. A grant belongs to the server.
			write(t, filepath.Join(dir, "backbar-decisions.yaml"), "malformed: [", 0600)
			var out, diagnostic bytes.Buffer
			args := []string{"lint", "--dir", dir}
			code := Main(args, &out, &diagnostic)
			if code != tc.code || !strings.Contains(out.String()+diagnostic.String(), tc.contains) {
				t.Fatalf("%d %s %s", code, out.String(), diagnostic.String())
			}
			if strings.Contains(out.String()+diagnostic.String(), "file://") {
				t.Fatal("reported an embedded schema as a local file")
			}
			out.Reset()
			diagnostic.Reset()
			code = Main(append(args, "--json"), &out, &diagnostic)
			if strings.Contains(out.String(), "file://") || (tc.code != 0 && !strings.Contains(out.String(), tc.contains)) {
				t.Fatalf("unexpected JSON diagnostic: %s", out.String())
			}
			var env Envelope[LintResult]
			if err := json.Unmarshal(out.Bytes(), &env); err != nil || code != tc.code || env.Command != "lint" || env.OK != (code == 0) || env.Result.Passed != env.OK || !env.Result.Draft || env.Result.File != "backbar.yaml" || (env.Error == nil) != env.OK || diagnostic.Len() != 0 {
				t.Fatalf("%v %d %s %s", err, code, out.String(), diagnostic.String())
			}
		})
	}
}

func TestLintMessages(t *testing.T) {
	document := map[string]any{"services": []any{
		map[string]any{"name": "indexer", "memory": "32m"},
		map[string]any{"name": "worker", "memory": "15m"},
	}}
	for _, tt := range []struct {
		stage         declaration.Stage
		message, want string
	}{
		{declaration.StageSchema, "backbar.yaml: $.services[1].memory: expected string", "backbar.yaml: at '/services/1/memory': expected string"},
		{declaration.StageFile, "services: worker asks for memory: 15m, below 16m, the smallest ceiling (A2.6).", "services[1].memory must be at least 16m"},
		// Neither an update to Circuit's wording nor a service absent from
		// this app may be turned into advice about the wrong field.
		{declaration.StageSchema, "backbar.yaml: $.services[1].environment.BAD.KEY: expected string", ""},
		{declaration.StageSchema, "backbar.yaml: $.run.environment.BAD: KEY: expected string", ""},
		{declaration.StageSchema, "backbar.yaml: $.name: invalid value a.environment.b", "backbar.yaml: at '/name': invalid value a.environment.b"},
		{declaration.StageSchema, "backbar.yaml: $.run.environment.TTL[0]: expected string", ""},
		{declaration.StageFile, "services: other asks for memory: 15m, below 16m, the smallest ceiling (A2.6).", ""},
		{declaration.StageFile, "resources.memory: an unexpected problem", ""},
		{declaration.StageRead, "backbar.yaml: $.services[1].memory: expected string", ""},
	} {
		want := tt.want
		if want == "" {
			want = tt.message
		}
		if got := lintMessage(declaration.Problem{Stage: tt.stage, Message: tt.message}, document); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
