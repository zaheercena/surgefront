package control

import (
	"sort"
	"strings"
	"time"
)

type binding struct {
	CampaignID string
	PolicyID   string
	RouteID    string
	Starts     time.Time
	Ends       time.Time
	Status     string
}

// choose selects the policy for one request.
//
// A route-targeted campaign overrides that route. Otherwise the route policy
// is used when it is active. A domain-targeted campaign overrides only the
// domain default, so an explicit route such as a health check still wins.
// Exact matches beat prefixes, a longer path beats a shorter one, and a lower
// position then a lower route id breaks the remaining ties.
func choose(routes []Route, policies map[string]Policy, defaultID string, bindings []binding, path, method string, now time.Time) (Policy, string, string, string, bool) {
	ranked := append([]Route(nil), routes...)
	sort.SliceStable(ranked, func(i, j int) bool { return routeBefore(ranked[i], ranked[j]) })
	for _, route := range ranked {
		if !routeMatches(route, path, method) {
			continue
		}
		if win, ok := bestBinding(bindings, route.ID, policies, now); ok {
			return policies[win.PolicyID], win.CampaignID, route.Match, route.Path, true
		}
		if policy, ok := policies[route.PolicyID]; ok && policy.active(now) {
			return policy, "", route.Match, route.Path, true
		}
	}
	if win, ok := bestBinding(bindings, "", policies, now); ok {
		return policies[win.PolicyID], win.CampaignID, "prefix", "/", true
	}
	if policy, ok := policies[defaultID]; ok && policy.active(now) {
		return policy, "", "prefix", "/", true
	}
	return Policy{}, "", "", "", false
}

func (p Policy) active(now time.Time) bool {
	if p.ID == "" || !p.Enabled {
		return false
	}
	if p.ActiveFrom != nil && now.Before(*p.ActiveFrom) {
		return false
	}
	if p.ActiveUntil != nil && !now.Before(*p.ActiveUntil) {
		return false
	}
	return true
}

func routeMatches(route Route, path, method string) bool {
	if len(route.Methods) > 0 {
		found := false
		for _, item := range route.Methods {
			if item == method {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if route.Match == "exact" {
		return path == route.Path
	}
	if route.Path == "/" {
		return true
	}
	return path == route.Path || strings.HasPrefix(path, route.Path+"/")
}

func routeBefore(a, b Route) bool {
	if a.Match != b.Match {
		return a.Match == "exact"
	}
	if len(a.Path) != len(b.Path) {
		return len(a.Path) > len(b.Path)
	}
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	return a.ID < b.ID
}

func bestBinding(bindings []binding, routeID string, policies map[string]Policy, now time.Time) (binding, bool) {
	var chosen binding
	found := false
	for _, item := range bindings {
		if item.RouteID != routeID || !campaignLive(item, now) {
			continue
		}
		policy, ok := policies[item.PolicyID]
		if !ok || !policy.active(now) {
			continue
		}
		if !found || campaignBefore(item, chosen) {
			chosen = item
			found = true
		}
	}
	return chosen, found
}

func campaignLive(item binding, now time.Time) bool {
	if item.Status != "active" {
		return false
	}
	if !item.Starts.IsZero() && now.Before(item.Starts) {
		return false
	}
	if !item.Ends.IsZero() && !now.Before(item.Ends) {
		return false
	}
	return true
}

func campaignBefore(a, b binding) bool {
	if !a.Starts.Equal(b.Starts) {
		return a.Starts.After(b.Starts)
	}
	return a.CampaignID < b.CampaignID
}
