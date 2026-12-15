package manifest

import "strings"

type pattern struct {
	path       string
	role, open bool
}

func routePattern(path, who string) pattern {
	return pattern{path, who != "public" && who != "webhook" && who != "platform", who == "public" || who == "webhook"}
}

// suffixConflict compares the base of a role pattern (including a final
// /**) with explicit format names and suffix globs on open routes.
// A broader wildcard that also matches the unsuffixed name is allowed.
func suffixConflict(role, open pattern) bool {
	if !role.role || !open.open {
		return false
	}
	parts := func(path string) []string {
		return strings.Split(strings.ToLower(strings.TrimSuffix(path, "/**")), "/")
	}
	a, b := parts(role.path), parts(open.path)
	if len(a) != len(b) {
		return false
	}
	last := len(a) - 1
	name, target := a[last], b[last]
	if name == "" || strings.HasPrefix(name, "*") || !(strings.HasPrefix(target, "*.") || strings.HasPrefix(target, name+".")) {
		return false
	}
	for i := 0; i < last; i++ {
		if a[i] != b[i] && a[i] != "*" && b[i] != "*" {
			return false
		}
	}
	return true
}

// ambiguous reports whether two patterns intersect without either containing
// the other. A final ** permits any remaining length, including zero.
func ambiguous(a, b pattern) bool {
	split := func(path string) ([]string, bool) {
		path, tail := strings.CutSuffix(path, "/**")
		if path == "" || path == "/" {
			return nil, tail
		}
		return strings.Split(path[1:], "/"), tail
	}
	x, xt := split(a.path)
	y, yt := split(b.path)
	if len(x) < len(y) && !xt || len(y) < len(x) && !yt {
		return false
	}
	xContains := len(x) <= len(y) && (xt || !yt)
	yContains := len(y) <= len(x) && (yt || !xt)
	for i := 0; i < min(len(x), len(y)); i++ {
		// The schema restricts patterns to ASCII. Fold only for comparisons involving a role.
		if a.role || b.role {
			x[i], y[i] = strings.ToLower(x[i]), strings.ToLower(y[i])
		}
		left := segmentOf(x[i], a.role, !xt && i == len(x)-1)
		right := segmentOf(y[i], b.role, !yt && i == len(y)-1)
		xy, yx := left.covers(right), right.covers(left)
		// A literal with optional format extensions can intersect a suffix
		// wildcard even when neither contains the other.
		if !xy && !yx && !(left.format && right.suffix || right.format && left.suffix) {
			return false
		}
		xContains = xContains && xy
		yContains = yContains && yx
	}
	return !xContains && !yContains
}

type segment struct {
	text           string
	format, suffix bool
}

func segmentOf(value string, role, final bool) segment {
	suffix := strings.HasPrefix(value, "*.")
	return segment{value, role && final && value != "*" && !suffix, suffix}
}

func (s segment) covers(other segment) bool {
	if s.text == "*" {
		return true
	}
	if s.suffix {
		return !other.format && strings.HasSuffix(other.text, s.text[1:])
	}
	if other.suffix || other.text == "*" {
		return false
	}
	if s.format {
		return s.text == other.text || strings.HasPrefix(other.text, s.text+".")
	}
	return !other.format && s.text == other.text
}
