package repo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		files map[string]string
		kind  Kind
		init  bool
	}{
		"empty":                {map[string]string{}, Empty, false},
		"server":               {map[string]string{"scaffold/x": "", "docker-compose.yml": "", "apps/a/a.caddy": ""}, Server, true},
		"legacy-fresh":         {map[string]string{"app.yaml": "name: starterapp\n", "go.mod": ""}, App, false},
		"legacy-done":          {map[string]string{"app.yaml": "name: rota\n", "go.mod": ""}, App, true},
		"app-fresh":            {map[string]string{"backbar.yaml": "backbar: 1\nname: starterapp\n", "go.mod": ""}, App, false},
		"app-done":             {map[string]string{"backbar.yaml": "name: rota\n", "go.mod": ""}, App, true},
		"manifest-only":        {map[string]string{"backbar.yaml": "name: rota\n"}, Unknown, false},
		"server-with-manifest": {map[string]string{"scaffold/x": "", "docker-compose.yml": "", "apps/a/a.caddy": "", "backbar.yaml": "name: starterapp\n", "go.mod": ""}, Server, true},
		"site-fresh":           {map[string]string{"site.yaml": "slug: example-site\n", "hugo.toml": ""}, Static, false},
		"site-done":            {map[string]string{"site.yaml": "slug: guide\n", "hugo.toml": ""}, Static, true},
		"other":                {map[string]string{"README": ""}, Unknown, false},
	}
	for name, c := range cases {
		dir := t.TempDir()
		for p, b := range c.files {
			write(t, filepath.Join(dir, p), b)
		}
		info, err := Detect(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Kind != c.kind || info.Initialised != c.init {
			t.Errorf("%s: %s/%v, want %s/%v", name, info.Kind, info.Initialised, c.kind, c.init)
		}
	}
}

func TestReadHostYAML(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "ansible/inventory.yml"), "all:\n  children:\n    servers:\n      hosts:\n        prod-x:\n          deploy_restricted_mode: true\n")
	h, err := ReadHost(dir)
	if err != nil || h.Name != "prod-x" || !h.Restricted || h.AdminAlias() != "prod-x-admin" {
		t.Fatalf("%+v %v", h, err)
	}
}

func TestReadHostINI(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "ansible/hosts"), "# comment\n[servers]\nbox ansible_host=192.0.2.1 secret_token=abc\n\n[servers:vars]\nansible_user=admin\n")
	h, err := ReadHost(dir)
	if err != nil || h.Name != "box" || !h.Restricted || h.Source != "ansible/hosts" {
		t.Fatalf("%+v %v", h, err)
	}
	write(t, filepath.Join(dir, "ansible/hosts"), "[servers]\nbox ansible_host=192.0.2.1\n")
	h, _ = ReadHost(dir)
	if h.Restricted || h.AdminAlias() != "box" {
		t.Errorf("default mode read as restricted: %+v", h)
	}
}

func TestReadHostNone(t *testing.T) {
	if _, err := ReadHost(t.TempDir()); err != ErrNoInventory {
		t.Fatal(err)
	}
}
