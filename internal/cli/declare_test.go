package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"text/template"

	"github.com/backbar-dev/circuit/backbar/declaration"
	"gopkg.in/yaml.v3"
)

// Render the exact projection with Docker's missing-key behavior.
func projectImage(t *testing.T, fields string) string {
	t.Helper()
	var image any
	if err := json.Unmarshal([]byte(`{"Config":`+fields+`}`), &image); err != nil {
		t.Fatal(err)
	}
	tmpl := template.Must(template.New("inspect").Option("missingkey=error").Funcs(template.FuncMap{"json": func(v any) string { raw, _ := json.Marshal(v); return string(raw) }}).Parse(imageFields))
	var projected bytes.Buffer
	if err := tmpl.Execute(&projected, image); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(projected.String(), "omit-this") {
		t.Fatal("unneeded fields reached the CLI")
	}
	return projected.String()
}

// The stand-in accepts only the local metadata requests used by the CLI.
func localImage(t *testing.T, fields string) {
	t.Helper()
	t.Setenv("PROJECTION", projectImage(t, fields))
	dir := t.TempDir()
	write(t, filepath.Join(dir, "docker"), `#!/bin/sh
set -eu
if [ "$1 $2 $3" = "context inspect --format" ]; then
  [ -z "$DOCKER_HOST" ] || exit 1
  printf '%s\n' "$ENDPOINT"
  exit 0
fi
printf 'called' > "$TOUCHED"
[ "$1" = --host ] && [ "$2" = "unix:///tmp/fixture.sock" ] && [ -z "$DOCKER_HOST$DOCKER_CONTEXT" ] || exit 1
shift 2
[ "$#" = 6 ] && [ "$1 $2 $3" = "image inspect --format" ] && [ "$4" = "$FORMAT" ] && [ "$5" = -- ] && [ "$6" = "$REF" ] || exit 1
printf '%s\n' "$PROJECTION"
`, 0755)
	t.Setenv("TOUCHED", filepath.Join(dir, "inspected"))
	t.Setenv("ENDPOINT", "unix:///tmp/fixture.sock")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("FORMAT", imageFields)
	t.Setenv("REF", exampleImage)
	t.Setenv("PATH", dir)
}

func TestDeclareSparseImageFields(t *testing.T) {
	for _, tc := range []struct {
		name, config, want string
	}{
		{"Mailpit without volumes",
			`{"ExposedPorts":{"8025/tcp":{},"1025/tcp":{}},"Healthcheck":{"Test":["CMD","/mailpit","readyz"]}}`,
			`{"ports":{"1025/tcp":{},"8025/tcp":{}},"volumes":null}`},
		{"No exposed ports or health check command",
			`{"Volumes":{"/data":{}},"Healthcheck":{"Interval":1000000000}}`,
			`{"ports":null,"volumes":{"/data":{}}}`},
		{"No health check",
			`{"ExposedPorts":{"8080/tcp":{}},"Labels":{"misc":"omit-this"}}`,
			`{"ports":{"8080/tcp":{}},"volumes":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got bytes.Buffer
			if err := json.Compact(&got, []byte(projectImage(t, tc.config))); err != nil {
				t.Fatal(err)
			}
			if got.String() != tc.want {
				t.Fatalf("projection = %s, want %s", &got, tc.want)
			}
		})
	}
}

const exampleImage = "registry.example.test:5000/products/forum:3"

func exerciseDraft(t *testing.T, flags ...string) map[string]any {
	t.Helper()
	args := append([]string{"declare", "--image", exampleImage}, flags...)
	var out, errw bytes.Buffer
	if code := Main(args, &out, &errw); code != 0 || errw.Len() != 0 {
		t.Fatalf("status %d, %s", code, errw.String())
	}
	code, env, raw := cli(t, args...)
	if code != 0 || env["command"] != "declare" || env["ok"] != true {
		t.Fatal(raw)
	}
	result := env["result"].(map[string]any)
	if result["draft"] != true || result["yaml"] != out.String() {
		t.Fatal("text and JSON differ")
	}
	if err := declaration.CheckFile(out.Bytes()).Err(); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["name"] != "forum" || doc["grants"] != nil || doc["image"] != nil || doc["login"] != nil {
		t.Fatal(doc)
	}
	return doc
}

func TestDeclareImage(t *testing.T) {
	localImage(t, `{"ExposedPorts":{"8080/tcp":{}},"Env":["omit-this"],"Labels":{"misc":"omit-this"}}`)
	doc := exerciseDraft(t)
	if len(doc) != 6 || len(doc["site"].(map[string]any)) != 0 || doc["data"].(map[string]any)["class"] != "personal" {
		t.Fatal(doc)
	}
	localImage(t, `{"ExposedPorts":{"3000/tcp":{}},"Volumes":{"/tmp":{},"/data":{}},"Healthcheck":{"Test":["CMD","curl","omit-this"]}}`)
	doc = exerciseDraft(t, "--title", "Staff forum", "--files", "/data", "--temp", "/tmp", "--health-path", "/ready")
	site := doc["site"].(map[string]any)
	health := site["health"].(map[string]any)
	if site["port"] != 3000 || health["path"] != "/ready" || !reflect.DeepEqual(health["command"], []any{"CMD", "curl", "-fsS", "http://127.0.0.1:3000/ready"}) {
		t.Fatal(site)
	}
	want := []any{map[string]any{"kind": "data", "path": "/data"}, map[string]any{"kind": "temp", "path": "/tmp"}}
	if !reflect.DeepEqual(doc["storage"], want) {
		t.Fatal(doc)
	}
}

func TestDeclareHealth(t *testing.T) {
	for _, test := range []string{`["NONE"]`, `["CMD-SHELL","omit-this"]`, `["CMD","custom","omit-this"]`, `[]`} {
		localImage(t, `{"ExposedPorts":{"8080/tcp":{}},"Healthcheck":{"Test":`+test+`}}`)
		site := exerciseDraft(t, "--health-path", "/api/health")["site"]
		if !reflect.DeepEqual(site, map[string]any{"health": map[string]any{"path": "/api/health"}}) {
			t.Fatal(site)
		}
	}
	localImage(t, `{"Healthcheck":{"Test":["CMD","/usr/bin/wget","omit-this"]}}`)
	site := exerciseDraft(t, "--port", "8090", "--health-path", "/")["site"].(map[string]any)
	if !reflect.DeepEqual(site["health"], map[string]any{"command": []any{"CMD", "/usr/bin/wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8090/"}}) {
		t.Fatal(site)
	}
}

func TestDeclareNoIncompleteOutput(t *testing.T) {
	const vol = `{"ExposedPorts":{"8080/tcp":{}},"Volumes":{"/db":{}}}`
	for _, tc := range []struct {
		fields string
		flags  []string
	}{
		{`{"ExposedPorts":{"8080/udp":{}}}`, nil},
		{`{"ExposedPorts":{"8080/tcp":{}},"Healthcheck":{"Test":["CMD","curl","http://localhost/ready"]}}`, nil},
		{`{"ExposedPorts":{"8080/tcp":{},"4040/tcp":{}}}`, nil},
		{`{"ExposedPorts":{"80/tcp":{}}}`, nil},
		{`{"Volumes":null}`, nil},
		{`{"ExposedPorts":{"8080/tcp":{}},"Labels":{"run.backbar.declaration":"omit-this"}}`, nil},
		{`{"ExposedPorts":{"8080/tcp":{}},"Labels":{"org.vps-app-kit.declaration":"omit-this"}}`, nil},
		{vol, nil}, {vol, []string{"--cache", "/db", "--files", "/db"}},
		{vol, []string{"--temp", "/tmp", "--files", "/data"}},
		{vol, []string{"--temp", "relative", "--files", "/db"}},
		{vol, []string{"--sqlite", "/db", "--name", "Bad Name"}},
	} {
		localImage(t, tc.fields)
		args := append([]string{"declare", "--image", exampleImage}, tc.flags...)
		var out, errw bytes.Buffer
		if Main(args, &out, &errw) == 0 || out.Len() != 0 || errw.Len() == 0 {
			t.Errorf("%v: %s %s", tc, out.String(), errw.String())
		}
	}
}
func TestDeclareInspectFailure(t *testing.T) {
	localImage(t, `{"ExposedPorts":{"8080/tcp":{}}}`)
	t.Setenv("REF", "unknown")
	code, env, _ := cli(t, "declare", "--image", exampleImage)
	if code == 0 || errCode(env) != "PREREQ_MISSING" {
		t.Fatal(env)
	}
	var buf imageBuffer
	if _, err := io.Copy(&buf, io.LimitReader(strings.NewReader(strings.Repeat("x", declaration.MaxFileBytes+1)), declaration.MaxFileBytes+1)); err == nil {
		t.Fatal("unbounded image metadata")
	}
}

func TestDeclareLocalContext(t *testing.T) {
	localImage(t, `{"ExposedPorts":{"8080/tcp":{}}}`)
	for _, endpoint := range []string{"tcp://example.invalid:2376", "ssh://example.invalid", "unix://relative", "", "unix:///tmp/one\nunix:///tmp/two"} {
		t.Setenv("ENDPOINT", endpoint)
		if code, _, _ := cli(t, "declare", "--image", exampleImage); code == 0 {
			t.Fatal("accepted non-local context")
		}
	}
	t.Setenv("ENDPOINT", "unix:///tmp/fixture.sock")
	t.Setenv("DOCKER_HOST", "tcp://example.invalid:2376")
	if code, _, _ := cli(t, "declare", "--image", exampleImage); code == 0 {
		t.Fatal("accepted non-local host")
	}
	if _, err := os.Stat(os.Getenv("TOUCHED")); !os.IsNotExist(err) {
		t.Fatal("unexpected image inspection")
	}
	t.Setenv("DOCKER_CONTEXT", "desktop-linux")
	exerciseDraft(t)
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "unix:///tmp/fixture.sock")
	t.Setenv("ENDPOINT", "ssh://example.invalid")
	exerciseDraft(t)
}

func TestDeclareWritableFolders(t *testing.T) {
	// A web app can need write access to a scratch directory even when
	// its image declares no volumes. The author identifies that path.
	localImage(t, `{"ExposedPorts":{"8025/tcp":{},"1025/tcp":{}}}`)
	doc := exerciseDraft(t, "--port", "8025", "--temp", "/tmp")
	want := []any{map[string]any{"path": "/tmp", "kind": "temp"}}
	if !reflect.DeepEqual(doc["storage"], want) {
		t.Fatal(doc)
	}
	localImage(t, `{"ExposedPorts":{"3001/tcp":{}},"Volumes":{"/db":{}}}`)
	doc = exerciseDraft(t, "--temp", "/tmp", "--sqlite", "/db")
	want = append([]any{map[string]any{"path": "/db", "kind": "data", "backup": "sqlite"}}, want...)
	if !reflect.DeepEqual(doc["storage"], want) {
		t.Fatal(doc)
	}
}
