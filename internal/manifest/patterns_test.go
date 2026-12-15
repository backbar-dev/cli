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
		if ambiguous(tc.a, tc.b) != tc.want || ambiguous(tc.b, tc.a) != tc.want {
			t.Errorf("%s and %s: want ambiguity %v", tc.a, tc.b, tc.want)
		}
	}
}
