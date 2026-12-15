package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintWithoutToolchain(t *testing.T) {

	t.Setenv("PATH", t.TempDir())
	const minimal = "backbar: 1\nname: notes\ntitle: Notes\nsite: {port: 8000, subdomain: notes}\ndata: {class: none}\nroutes: [{path: /, methods: [GET], who: user}]\n"
	for _, tc := range []struct {
		name, body, contains string
		code                 int
	}{
		{"missing", "", "backbar.yaml", 1},
		{"valid", minimal, "draft", 0},
		{"duplicate", minimal + "title: More\n", "line 7", 1},
		{"typo", minimal + "titel: More\n", "titel", 1},
		{"memory unit", minimal + "resources: {memory: 96}\n", "/resources/memory", 1},
		{"small ceiling", minimal + "resources: {memory: 15m}\n", "resources.memory must be at least 16m", 1},
		{"minimum ceiling", minimal + "resources: {memory: 16m}\n", "draft", 0},
		{"partial site", minimal + "login: own\n", "a third-party app needs one /** route with methods [any]", 1},
		{"whole site", strings.Replace(minimal, "path: /, methods: [GET]", "path: /**, methods: [any]", 1) + "login: own\n", "draft", 0},
		{"small service", minimal + "services: [{name: worker, image: app, memory: 1m}]\n", "services[0].memory must be at least 16m", 1},
		{"partial methods", strings.Replace(minimal, "path: /,", "path: /**,", 1) + "browser: own\n", "a third-party app needs one /** route with methods [any]", 1},
		{"wrong port", strings.Replace(minimal, "8000", "70000", 1), "port", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.body != "" {
				if err := os.WriteFile(filepath.Join(dir, "backbar.yaml"), []byte(tc.body), 0600); err != nil {
					t.Fatal(err)
				}
			}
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
