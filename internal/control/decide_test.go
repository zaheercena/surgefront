package control

import "testing"
import "time"

func TestChoosePrefersRouteOverDomainCampaign(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	bypass := Policy{ID: "p-bypass", Name: "bypass", Action: "bypass", Enabled: true}
	reject := Policy{ID: "p-reject", Name: "reject", Action: "reject", Enabled: true}
	sale := Policy{ID: "p-sale", Name: "sale", Action: "queue", Enabled: true}
	policies := map[string]Policy{bypass.ID: bypass, reject.ID: reject, sale.ID: sale}
	routes := []Route{
		{ID: "r1", Path: "/health", Match: "exact", PolicyID: bypass.ID, Position: 1},
		{ID: "r2", Path: "/checkout", Match: "prefix", PolicyID: reject.ID, Position: 2},
		{ID: "r3", Path: "/checkout/now", Match: "exact", PolicyID: reject.ID, Position: 9},
	}
	bindings := []binding{
		{CampaignID: "c-domain", PolicyID: sale.ID, Status: "active", Starts: now.Add(-time.Hour)},
		{CampaignID: "c-route", PolicyID: sale.ID, RouteID: "r2", Status: "active", Starts: now.Add(-time.Minute)},
	}
	got, campaign, _, pattern, ok := choose(routes, policies, reject.ID, bindings, "/health", "GET", now)
	if !ok || got.ID != bypass.ID || campaign != "" || pattern != "/health" {
		t.Fatalf("health = %+v %s %s", got, campaign, pattern)
	}
	got, campaign, _, pattern, ok = choose(routes, policies, reject.ID, bindings, "/checkout/cart", "GET", now)
	if !ok || got.ID != sale.ID || campaign != "c-route" || pattern != "/checkout" {
		t.Fatalf("checkout = %+v %s %s", got, campaign, pattern)
	}
	got, campaign, _, _, ok = choose(routes, policies, reject.ID, bindings, "/other", "GET", now)
	if !ok || got.ID != sale.ID || campaign != "c-domain" {
		t.Fatalf("default = %+v %s", got, campaign)
	}
	inactive := bindings
	inactive[1].Status = "inactive"
	got, campaign, _, _, ok = choose(routes, policies, reject.ID, inactive, "/checkout/cart", "GET", now)
	if !ok || got.ID != reject.ID || campaign != "" {
		t.Fatalf("inactive campaign = %+v %s", got, campaign)
	}
	if _, _, _, _, ok = choose(routes, policies, "", nil, "/missing", "GET", now); ok {
		t.Fatal("expected no match")
	}
}
