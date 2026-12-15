package manifest

import (
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	got, err := Read(strings.NewReader("# example\n---\nbackbar: 1\ntitle: 'One: two'\nroutes: [{path: /}]\n...\n"))
	if err != nil || got["backbar"] != 1 || got["title"] != "One: two" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestReadRejectsAmbiguousInput(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"# comment only", "empty"},
		{"title: 2026-04-03", "quote"},
		{"null", "mapping"},
		{"- one", "mapping"},
		{"title: first\ntitle: second", "line 2"},
		{"routes:\n  - path: /one\n    path: /two", "line 3"},
		{"site: {port: 8000, port: 9000}", "already defined"},
		{"site: {123: test}", "text keys"},
		{"site: {port: .inf}", "JSON values"},
		{"name: first\n---\nname: second", "line 2"},
		{"name: first\n---\n[", "yaml:"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			got, err := Read(strings.NewReader(tc.body))
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
}
