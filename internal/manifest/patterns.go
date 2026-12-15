package manifest

import "strings"

// ambiguous reports whether two patterns intersect without either containing
// the other. A final ** permits any remaining length, including zero.
func ambiguous(a, b string) bool {
	split := func(path string) ([]string, bool) {
		path, tail := strings.CutSuffix(path, "/**")
		if path == "" || path == "/" {
			return nil, tail
		}
		return strings.Split(path[1:], "/"), tail
	}
	x, xt := split(a)
	y, yt := split(b)
	if len(x) < len(y) && !xt || len(y) < len(x) && !yt {
		return false
	}
	xContains := len(x) <= len(y) && (xt || !yt)
	yContains := len(y) <= len(x) && (yt || !xt)
	for i := 0; i < min(len(x), len(y)); i++ {
		xy, yx := covers(x[i], y[i]), covers(y[i], x[i])
		if !xy && !yx {
			return false
		}
		xContains = xContains && xy
		yContains = yContains && yx
	}
	return !xContains && !yContains
}

func covers(pattern, other string) bool {
	return pattern == "*" || pattern == other || strings.HasPrefix(pattern, "*.") && strings.HasSuffix(other, pattern[1:])
}
