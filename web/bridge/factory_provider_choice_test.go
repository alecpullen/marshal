package bridge

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestPoolUrgentReason pins the reasons an implementer turn is urgent: a high
// or an inherited urgent priority, an item something still waits for, and a
// repair round; an ordinary leaf in round 1 is urgent for no reason at all
// (background lanes D2).
func TestPoolUrgentReason(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []FactoryItem
		item  string
		round int
		want  string
	}{
		{name: "high", items: []FactoryItem{{ID: "a", Priority: contract.FactoryPriorityHigh}}, item: "a", want: "high priority"},
		{name: "inherited urgent", items: []FactoryItem{
			{ID: "a", Priority: contract.FactoryPriorityNormal},
			{ID: "b", Priority: contract.FactoryPriorityUrgent, Needs: []string{"a"}},
		}, item: "a", want: "urgent priority"},
		{name: "one queued dependent", items: []FactoryItem{
			{ID: "a", Priority: contract.FactoryPriorityNormal},
			{ID: "b", State: "queued", Priority: contract.FactoryPriorityNormal, Needs: []string{"a"}},
		}, item: "a", want: "1 item waits for this"},
		{name: "two queued dependents", items: []FactoryItem{
			{ID: "a", Priority: contract.FactoryPriorityNormal},
			{ID: "b", State: "queued", Priority: contract.FactoryPriorityNormal, Needs: []string{"a"}},
			{ID: "c", State: "queued", Priority: contract.FactoryPriorityNormal, Needs: []string{"a"}},
		}, item: "a", want: "2 items wait for this"},
		{name: "repair round", items: []FactoryItem{{ID: "a", Priority: contract.FactoryPriorityNormal}}, item: "a", round: 2, want: "it repairs a review or a failed check"},
		{name: "normal leaf in round 1", items: []FactoryItem{{ID: "a", Priority: contract.FactoryPriorityNormal}}, item: "a", round: 1, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			for _, i := range tc.items {
				if i.ID != tc.item {
					continue
				}
				e := FactoryEffect{ID: "e", Kind: "implement", Round: tc.round}
				got = factoryPoolUrgentReason(i, e, tc.items)
			}
			if got != tc.want {
				t.Fatalf("urgent reason = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestOrderPoolRoutes pins the route order: an urgent turn keeps the approved
// order, an ordinary turn tries the unlimited routes first and the metered ones
// it may spill onto after, and a pool with no unlimited route keeps its order
// (background lanes D2, D3).
func TestOrderPoolRoutes(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model", Thinking: "high"}
	routes := []FactoryProviderPoolRoute{alpha, beta}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 8, Kind: contract.FactoryProviderUnlimited},
	}
	names := func(got []FactoryProviderPoolRoute) []string {
		out := make([]string, len(got))
		for n, route := range got {
			out[n] = route.Model
		}
		return out
	}
	spill := func(string) bool { return true }
	noSpill := func(string) bool { return false }

	if got := names(factoryOrderPoolRoutes(routes, budgets, true, spill)); len(got) != 2 || got[0] != "alpha/model" || got[1] != "beta/model" {
		t.Fatalf("an urgent turn's order is %v, want alpha then beta", got)
	}
	if got := names(factoryOrderPoolRoutes(routes, budgets, false, spill)); len(got) != 2 || got[0] != "beta/model" || got[1] != "alpha/model" {
		t.Fatalf("an ordinary turn's order is %v, want beta then alpha", got)
	}
	if got := names(factoryOrderPoolRoutes(routes, budgets, false, noSpill)); len(got) != 1 || got[0] != "beta/model" {
		t.Fatalf("an ordinary turn that may not spill got %v, want beta alone", got)
	}
	if got := names(factoryOrderPoolRoutes(routes, map[string]FactoryProviderBudget{"alpha": {Turns: 4}}, false, spill)); len(got) != 2 || got[0] != "alpha/model" || got[1] != "beta/model" {
		t.Fatalf("a pool with no unlimited route got %v, want the approved order", got)
	}
}

// TestMaySpill pins the spill test: under the threshold an ordinary turn may
// spill onto the metered provider, at or over it may not, a stale reading or
// no reader means it may not, and a host's own threshold of 80 holds a window
// at 70 percent to the metered provider alone (background lanes D3).
func TestMaySpill(t *testing.T) {
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	usageAt := func(used float64, observedAt time.Time) contract.ProviderUsage {
		return contract.ProviderUsage{
			Provider:   "alpha",
			ObservedAt: observedAt.Format(time.RFC3339),
			Windows:    []contract.UsageWindow{{Label: "week", Used: used, ResetAt: now.Add(time.Hour).Format(time.RFC3339)}},
		}
	}
	fresh := usageAt(0.4, now)
	atHalf := usageAt(0.5, now)
	overHalf := usageAt(0.6, now)
	tests := []struct {
		name     string
		settings FactoryHostSettings
		reading  func(string) (contract.ProviderUsage, bool)
		want     bool
	}{
		{name: "under 50 percent", settings: FactoryHostSettings{}, reading: func(string) (contract.ProviderUsage, bool) { return fresh, true }, want: true},
		{name: "at 50 percent", settings: FactoryHostSettings{}, reading: func(string) (contract.ProviderUsage, bool) { return atHalf, true }, want: false},
		{name: "over 50 percent", settings: FactoryHostSettings{}, reading: func(string) (contract.ProviderUsage, bool) { return overHalf, true }, want: false},
		{name: "a stale reading", settings: FactoryHostSettings{}, reading: func(string) (contract.ProviderUsage, bool) { return usageAt(0.1, now.Add(-time.Hour)), false }, want: false},
		{name: "no reader", settings: FactoryHostSettings{}, reading: nil, want: false},
		{name: "a set percentage of 80", settings: FactoryHostSettings{ProviderSpillPercent: 80}, reading: func(string) (contract.ProviderUsage, bool) { return usageAt(0.7, now), true }, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &FactoryController{}
			c.SetPlanUsage(factoryPlanUsage{reading: tc.reading})
			got := c.factoryMaySpill(tc.settings, now)("alpha")
			if got != tc.want {
				t.Fatalf("may spill = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPoolChoiceReason pins the three sentences recorded with a chosen route
// (background lanes D4).
func TestPoolChoiceReason(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 8, Kind: contract.FactoryProviderUnlimited},
	}
	if got := factoryPoolChoiceReason(alpha, budgets, "high priority"); got != "high priority" {
		t.Fatalf("an urgent turn's reason = %q, want the urgent reason", got)
	}
	if got := factoryPoolChoiceReason(beta, budgets, ""); got != "nothing waits for this" {
		t.Fatalf("an unlimited route's reason = %q", got)
	}
	if got := factoryPoolChoiceReason(alpha, budgets, ""); got != "no unlimited lane was free" {
		t.Fatalf("a spilled metered route's reason = %q", got)
	}
}
