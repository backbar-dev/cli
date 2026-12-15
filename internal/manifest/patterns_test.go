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
