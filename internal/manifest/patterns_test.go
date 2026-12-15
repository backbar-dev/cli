package manifest

import "testing"

func TestPatternAmbiguity(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"/", "/**", false}, {"/a", "/a/**", false}, {"/a/*", "/a/*/*", false},
		{"/a/*/c", "/a/b/*", true}, {"/a/*/c", "/a/b/**", true},
		{"/a/*/c", "/a/b/d", false}, {"/a/*/c", "/a/b/c", false},
		{"/*/*.ics", "/a/*", true}, {"/a/*.ics", "/a/*.png", false},
		{"/a/*.ics", "/a/team.ics", false}, {"/a/**", "/*", true},
		{"/a/**", "/a/*/**", false}, {"/a/b/**", "/a/*/**", false},
	} {
		a, b := routePattern(tc.a, "public"), routePattern(tc.b, "public")
		if ambiguous(a, b) != tc.want || ambiguous(b, a) != tc.want {
			t.Errorf("%s and %s: want ambiguity %v", tc.a, tc.b, tc.want)
		}
	}
}

func TestFormatOverlap(t *testing.T) {
	a := routePattern("/maps/*/edits", "editor")
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"/maps/*/*.geojson", true}, {"/maps/*/edits.geojson", false}, {"/maps/*/*", false}, {"/other/*/*.geojson", false},
	} {
		b := routePattern(tc.path, "public")
		if ambiguous(a, b) != tc.want || ambiguous(b, a) != tc.want {
			t.Errorf("%s: want ambiguity %v", tc.path, tc.want)
		}
	}
}

func TestSharedMethodAudience(t *testing.T) {
	for _, method := range []string{"PUT", "PATCH", "DELETE", "GET"} {
		for _, who := range []string{"user", "public"} {
			post := map[string]any{"path": "/items", "methods": []any{"POST"}, "who": "user"}
			other := map[string]any{"path": "/items", "methods": []any{method}, "who": who}
			for _, routes := range [][]any{{post, other}, {other, post}} {
				err := checkReferences(map[string]any{"routes": routes})
				if (err != nil) != (method != "GET" && who != "user") {
					t.Errorf("%s %s: unexpected result %v", method, who, err)
				}
			}
		}
	}
}

func TestDraftSuffixConflict(t *testing.T) {
	for _, who := range []string{"public", "webhook"} {
		for _, tc := range []struct {
			path string
			want bool
		}{
			{"/maps/*/edits.geojson", true}, {"/maps/A/EDITS.json", true}, {"/maps/*/*.json", true}, {"/maps/*/*", false}, {"/maps/*/edits", false}, {"/other/*/edits.json", false}, {"/maps/a/edits.json/more", false},
		} {
			for _, tail := range []string{"", "/**"} {
				if suffixConflict(routePattern("/maps/*/edits"+tail, "editor"), routePattern(tc.path, who)) != tc.want {
					t.Errorf("unexpected suffix comparison for %s %s %s", who, tc.path, tail)
				}
			}
		}
	}
}
func TestDraftReaderSets(t *testing.T) {
	for _, tc := range []struct {
		a, b  []any
		match bool
	}{
		{nil, []any{"person"}, true}, {[]any{"person", "network"}, []any{"network", "person"}, true}, {[]any{"network"}, nil, false},
	} {
		a := map[string]any{"path": "/items", "who": "user", "methods": []any{"POST"}}
		b := map[string]any{"path": "/items", "who": "user", "methods": []any{"PATCH"}}
		if tc.a != nil {
			a["readers"] = tc.a
		}
		if tc.b != nil {
			b["readers"] = tc.b
		}
		for _, routes := range [][]any{{a, b}, {b, a}} {
			if err := checkReferences(map[string]any{"routes": routes}); (err == nil) != tc.match {
				t.Errorf("readers %v and %v: %v", tc.a, tc.b, err)
			}
		}
	}
}
