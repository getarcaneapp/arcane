package authz

import (
	"net/url"
	"strings"

	kit "kit.getarcane.app"
)

type (
	PermissionMatcher struct {
		aggregates map[string]struct{}
		routes     []permRoute
	}

	permRoute struct {
		actionPerms map[string]string
		method      string
		perm        string
		actionParam string
		segments    []string // literal segment, or "*" for a path parameter
		denied      bool     // registered but never proxied
	}
)

func NewPermissionMatcher() *PermissionMatcher {
	return &PermissionMatcher{
		aggregates: make(map[string]struct{}),
	}
}

func (m *PermissionMatcher) Add(method, pathTemplate, perm string) {
	m.routes = append(m.routes, permRoute{
		method:   strings.ToUpper(method),
		segments: templateSegments(pathTemplate),
		perm:     perm,
	})
}

func (m *PermissionMatcher) AddActions(method, pathTemplate, param string, perms map[string]string) {
	m.routes = append(m.routes, permRoute{
		method:      strings.ToUpper(method),
		segments:    templateSegments(pathTemplate),
		actionParam: param,
		actionPerms: perms,
	})
}

// AddDenied records a route that exists but is never proxied, so it answers 403 rather than 404.
func (m *PermissionMatcher) AddDenied(method, pathTemplate string) {
	m.routes = append(m.routes, permRoute{
		method:   strings.ToUpper(method),
		segments: templateSegments(pathTemplate),
		denied:   true,
	})
}

func (m *PermissionMatcher) Lookup(method, suffixPath string, query url.Values) kit.Option[string] {
	method = strings.ToUpper(method)

	best, found := m.best(method, pathSegments(suffixPath))
	if !found || best.denied {
		return kit.None[string]()
	}
	if best.actionParam == "" {
		return kit.Some(best.perm)
	}
	perm, ok := best.actionPerms[query.Get(best.actionParam)]
	if !ok {
		return kit.None[string]()
	}
	return kit.Some(perm)
}

// ActionParam reports the query parameter that selects the permission of the
// best matching route, so callers can tell "this route takes an action, and the
// value is unknown" apart from "this route is unmapped".
func (m *PermissionMatcher) ActionParam(method, suffixPath string) string {
	best, found := m.best(strings.ToUpper(method), pathSegments(suffixPath))
	if !found {
		return ""
	}
	return best.actionParam
}

// Registered reports whether any route serves the path, and whether one serves
// it with this method, so an unmapped request can be told apart as 404, 405 or 403.
func (m *PermissionMatcher) Registered(method, suffixPath string) (bool, bool) {
	method = strings.ToUpper(method)
	reqSegs := pathSegments(suffixPath)
	pathKnown, methodKnown := false, false
	for i := range m.routes {
		r := m.routes[i]
		if len(r.segments) != len(reqSegs) {
			continue
		}
		match := true
		for j, seg := range r.segments {
			if seg != "*" && seg != reqSegs[j] {
				match = false
				break
			}
		}
		if match {
			pathKnown = true
			methodKnown = methodKnown || r.method == method
		}
	}
	return pathKnown, methodKnown
}

func (m *PermissionMatcher) best(method string, reqSegs []string) (permRoute, bool) {
	bestScore := -1
	var best permRoute
	found := false
	for i := range m.routes {
		r := m.routes[i]
		if r.method != method || len(r.segments) != len(reqSegs) {
			continue
		}
		score := 0
		match := true
		for j, seg := range r.segments {
			if seg == "*" {
				continue
			}
			if seg != reqSegs[j] {
				match = false
				break
			}
			score++
		}
		if match && score > bestScore {
			bestScore = score
			best = r
			found = true
		}
	}
	return best, found
}

func (m *PermissionMatcher) SupportsEnvironmentAggregation(method, suffix string) bool {
	method = strings.ToUpper(method)
	route, found := m.best(method, pathSegments(suffix))
	_, ok := m.aggregates[method+" "+strings.Join(route.segments, "/")]
	return found && ok
}

func pathSegments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func templateSegments(t string) []string {
	segs := pathSegments(t)
	for i, s := range segs {
		if strings.HasPrefix(s, ":") || (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) {
			segs[i] = "*"
		}
	}
	return segs
}

func WorkspaceRequiredPermissions[T any](conditions PermissionConditions, changes []T, operation func(T) string) ([]string, bool) {
	required := make([]string, 0, len(changes))
	for _, change := range changes {
		perms := conditions.Required("fileChanges.operation", operation(change))
		if len(perms) == 0 {
			return nil, false
		}
		required = append(required, perms...)
	}
	return kit.Unique(required), true
}
