package proxy

import "strings"

type decision struct {
	policy  *Policy
	match   string
	pattern string
	stream  bool
}

func choose(domain *Domain, policies map[string]*Policy, path, method string, nowActive func(*Policy) bool) (decision, bool) {
	var best *Route
	for i := range domain.Routes {
		route := &domain.Routes[i]
		if !route.matches(path, method) {
			continue
		}
		policy := policies[route.Policy]
		if !nowActive(policy) {
			continue
		}
		if best == nil || route.outranks(best) {
			best = route
		}
	}
	if best != nil {
		return decision{policy: policies[best.Policy], match: best.Match, pattern: best.Path, stream: best.Stream}, true
	}
	policy := policies[domain.DefaultPolicy]
	if nowActive(policy) {
		return decision{policy: policy, match: matchPrefix, pattern: "/", stream: false}, true
	}
	return decision{}, false
}

func (r *Route) matches(path, method string) bool {
	if len(r.Methods) > 0 {
		if _, ok := r.Methods[method]; !ok {
			return false
		}
	}
	if r.Match == matchExact {
		return path == r.Path
	}
	if r.Path == "/" {
		return true
	}
	return path == r.Path || strings.HasPrefix(path, r.Path+"/")
}

func (r *Route) outranks(other *Route) bool {
	if r.Match != other.Match {
		return r.Match == matchExact
	}
	if len(r.Path) != len(other.Path) {
		return len(r.Path) > len(other.Path)
	}
	return r.index < other.index
}
