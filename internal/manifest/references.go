package manifest

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
)

var settingRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// checkReferences checks names in a schema-valid app. It has no server input
// and cannot decide which capabilities the server will grant.
func checkReferences(doc map[string]any) error {
	roles := map[string]int{}
	declarations, _ := doc["roles"].([]any)
	for i, item := range declarations {
		name := item.(map[string]any)["name"].(string)
		if prev, ok := roles[name]; ok {
			return fmt.Errorf("roles[%d].name duplicates roles[%d].name", i, prev)
		}
		roles[name] = i
	}
	type operation struct{ path, method string }
	seen := map[operation]int{}
	routes := doc["routes"].([]any)
	hasWholeSite := false
	for i, item := range routes {
		route := item.(map[string]any)
		who := route["who"].(string)
		switch who {
		case "user", "public", "webhook", "platform":
		default:
			if _, ok := roles[who]; !ok {
				return fmt.Errorf("routes[%d].who refers to undeclared role %q", i, who)
			}
		}
		readers, _ := route["readers"].([]any)
		if slices.Contains(readers, any("card")) && who != "user" {
			n, ok := roles[who]
			if !ok || declarations[n].(map[string]any)["card"] != true {
				return fmt.Errorf("routes[%d].readers names card without a card role or user", i)
			}
		}
		path := route["path"].(string)
		for j, other := range routes[:i] {
			prior := other.(map[string]any)
			prev := prior["path"].(string)
			a, b := routePattern(path, who), routePattern(prev, prior["who"].(string))
			if suffixConflict(a, b) || suffixConflict(b, a) {
				return fmt.Errorf("routes[%d].path and routes[%d].path overlap through a role format suffix", i, j)
			}
			if ambiguous(a, b) {
				return fmt.Errorf("routes[%d].path overlaps routes[%d].path without either containing the other", i, j)
			}
		}
		methods := route["methods"].([]any)
		if slices.Contains(methods, any("any")) {
			if len(methods) > 1 {
				return fmt.Errorf("routes[%d].methods repeats a method covered by any", i)
			}
			if path == "/**" {
				hasWholeSite = true
			}
			methods = []any{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
		}
		for _, m := range methods {
			op := operation{path, m.(string)}
			if prev, ok := seen[op]; ok {
				return fmt.Errorf("routes[%d] repeats %s %s from routes[%d]", i, op.method, op.path, prev)
			}
			seen[op] = i
		}
	}
	// Only site-wide fields identify third-party declarations here.
	thirdParty := doc["login"] == "own" || doc["browser"] == "own" ||
		doc["outbound"] == "any" || doc["websocket"] == true || doc["max_body"] != nil
	if thirdParty && !hasWholeSite {
		return fmt.Errorf("a third-party app needs one /** route with methods [any]")
	}
	// Check after indexing so the result is independent of declaration order.
	for i, item := range routes {
		route := item.(map[string]any)
		path := route["path"].(string)
		post, ok := seen[operation{path, "POST"}]
		if !ok || post != i {
			continue
		}
		for _, method := range []string{"PUT", "PATCH", "DELETE"} {
			other, ok := seen[operation{path, method}]
			if !ok {
				continue
			}
			candidate := routes[other].(map[string]any)
			if !maps.Equal(readerSet(candidate), readerSet(route)) {
				return fmt.Errorf("routes[%d].readers for %s must match POST in routes[%d]", other, method, i)
			}
			if candidate["who"] != route["who"] {
				return fmt.Errorf("routes[%d].who for %s must match POST in routes[%d]", other, method, i)
			}
		}
	}
	names := map[string]bool{}
	settings, _ := doc["settings"].([]any)
	for _, item := range settings {
		names[item.(map[string]any)["name"].(string)] = true
	}
	services, _ := doc["services"].([]any)
	for i, item := range services {
		env, _ := item.(map[string]any)["environment"].(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(env)) {
			for _, match := range settingRef.FindAllStringSubmatch(env[key].(string), -1) {
				if !names[match[1]] {
					return fmt.Errorf("services[%d].environment.%s refers to undeclared setting %q", i, key, match[1])
				}
			}
		}
	}
	return nil
}

// The webhook check belongs to the administrator file, outside app lint.
func readerSet(route map[string]any) map[string]bool {
	readers, ok := route["readers"].([]any)
	if !ok {
		return map[string]bool{"person": true}
	}
	set := map[string]bool{}
	for _, v := range readers {
		set[v.(string)] = true
	}
	return set
}
