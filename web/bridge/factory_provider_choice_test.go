package bridge

import (
	"reflect"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// plannedNames renders a planned route list as "model", with " (full speed)"
// after a route that needs a full-speed lane, so a table can pin the order and
// each route's kind in one string.
func plannedNames(planned []factoryPlannedRoute) []string {
	out := make([]string, len(planned))
	for n, p := range planned {
		label := p.Route.Model
		if p.FullSpeed {
			label += " (full speed)"
		}
		out[n] = label
	}
	return out
}

// TestPoolTier pins that a turn's tier is its item's effective priority and
// normal when it has none; a normal dependent no longer raises it (R1).
func TestPoolTier(t *testing.T) {
	items := []FactoryItem{
		{ID: "a", Priority: contract.FactoryPriorityNormal},
		{ID: "b", State: "queued", Priority: contract.FactoryPriorityNormal, Needs: []string{"a"}},
		{ID: "c", Priority: contract.FactoryPriorityUrgent, Needs: []string{"a"}},
	}
	if got := factoryPoolTier(items[0], items); got != contract.FactoryPriorityUrgent {
		t.Fatalf("a normal item an urgent item needs is %q, want urgent", got)
	}
	deleteFrom := []FactoryItem{items[0], items[1]}
	if got := factoryPoolTier(deleteFrom[0], deleteFrom); got != contract.FactoryPriorityNormal {
		t.Fatalf("a normal item only a normal item needs is %q, want normal", got)
	}
	if got := factoryPoolTier(FactoryItem{ID: "z"}, nil); got != contract.FactoryPriorityNormal {
		t.Fatalf("an item with no priority is %q, want normal", got)
	}
}

// TestPlanPoolRoutesByTier pins the route plan for each of the four tiers with
// a metered route, an unlimited route, and one that takes low only: high and
// urgent keep the pool order, while normal and low try a free full-speed
// unlimited lane, then the metered route they may spill onto, then extra work
// on the unlimited route; the route that takes low only is dropped for the
// other tiers (R2, R3, R5).
func TestPlanPoolRoutesByTier(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	gamma := FactoryProviderPoolRoute{Model: "gamma/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta, gamma}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 4, FullSpeedTurns: 2, Kind: contract.FactoryProviderUnlimited},
		"gamma": {Turns: 4, Kind: contract.FactoryProviderMetered, Priorities: []string{contract.FactoryPriorityLow}},
	}
	spill := func(string, string) bool { return true }
	for _, tc := range []struct {
		tier string
		want []string
	}{
		{tier: contract.FactoryPriorityUrgent, want: []string{"alpha/model", "beta/model"}},
		{tier: contract.FactoryPriorityHigh, want: []string{"alpha/model", "beta/model"}},
		{tier: contract.FactoryPriorityNormal, want: []string{"beta/model (full speed)", "alpha/model", "beta/model"}},
		{tier: contract.FactoryPriorityLow, want: []string{"beta/model (full speed)", "alpha/model", "gamma/model", "beta/model"}},
	} {
		t.Run(tc.tier, func(t *testing.T) {
			got := plannedNames(factoryPlanPoolRoutes(routes, budgets, tc.tier, nil, false, spill))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s plan = %v, want %v", tc.tier, got, tc.want)
			}
		})
	}
}

// TestPlanPoolRoutesWaitsForFullSpeed pins waitForFullSpeed: a normal or low
// turn leaves out the extra slower work and waits instead, while a high or
// urgent turn and a pool with no unlimited provider keep their order (R4, R6).
func TestPlanPoolRoutesWaitsForFullSpeed(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 4, FullSpeedTurns: 2, Kind: contract.FactoryProviderUnlimited},
	}
	spill := func(string, string) bool { return true }

	if got, want := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityNormal, nil, true, spill)), []string{"beta/model (full speed)", "alpha/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a waiting normal turn's plan = %v, want %v", got, want)
	}
	if got, want := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityHigh, nil, true, spill)), []string{"alpha/model", "beta/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a waiting high turn's plan = %v, want %v", got, want)
	}

	// A pool with no unlimited provider keeps its listed order for every tier.
	metered := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 4, Kind: contract.FactoryProviderMetered},
	}
	if got, want := plannedNames(factoryPlanPoolRoutes(routes, metered, contract.FactoryPriorityNormal, nil, true, spill)), []string{"alpha/model", "beta/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("a pool with no unlimited provider = %v, want %v", got, want)
	}

	// When a later settings change leaves an approved item with no provider
	// that takes its tier, the whole list is used rather than dropping every
	// route (R5).
	onlyHigh := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered, Priorities: []string{contract.FactoryPriorityHigh}},
	}
	if got, want := plannedNames(factoryPlanPoolRoutes(routes[:1], onlyHigh, contract.FactoryPriorityNormal, nil, false, spill)), []string{"alpha/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("an approved pool no provider takes the tier for = %v, want %v", got, want)
	}
}

// TestSelectPoolRouteTakesExtraWorkLast pins the selector: a full-speed route
// is skipped once its full-speed lanes are busy, a metered route with room is
// tried before extra slower work, and taking that extra work is reported as
// extra (R3).
func TestSelectPoolRouteTakesExtraWorkLast(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	now := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	planned := []factoryPlannedRoute{
		{Route: beta, FullSpeed: true},
		{Route: alpha},
		{Route: beta},
	}
	capacity := map[string]factoryPoolCapacity{
		"beta":  {Turns: 4, FullSpeed: 1, Reserved: 1},
		"alpha": {Turns: 4, FullSpeed: 4, Reserved: 0},
	}
	route, extra, ok := factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "alpha/model" || extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want the metered alpha route as full-speed work", route, extra, ok)
	}

	capacity["alpha"] = factoryPoolCapacity{Turns: 4, FullSpeed: 4, Reserved: 4}
	route, extra, ok = factorySelectPoolRoute(planned, capacity, now)
	if !ok || route.Model != "beta/model" || !extra {
		t.Fatalf("selected %+v extra=%v ok=%v, want beta as extra work", route, extra, ok)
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
			got := c.factoryMaySpill(tc.settings, now)("alpha", "")
			if got != tc.want {
				t.Fatalf("may spill = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPoolChoiceReason pins the sentences recorded with a chosen route (R8,
// R19): "<tier> priority", "<tier> priority, <missed> had no room" when the
// first provider in the turn's order was not taken, and "<tier> priority, on a
// busy provider" for extra work.
func TestPoolChoiceReason(t *testing.T) {
	if got := factoryPoolChoiceReason(contract.FactoryPriorityHigh, "", false); got != "high priority" {
		t.Fatalf("a high turn's reason = %q, want %q", got, "high priority")
	}
	if got := factoryPoolChoiceReason(contract.FactoryPriorityNormal, "", false); got != "normal priority" {
		t.Fatalf("a normal turn's reason = %q, want %q", got, "normal priority")
	}
	if got := factoryPoolChoiceReason(contract.FactoryPriorityLow, "", true); got != "low priority, on a busy provider" {
		t.Fatalf("a low extra-work turn's reason = %q, want %q", got, "low priority, on a busy provider")
	}
	if got := factoryPoolChoiceReason(contract.FactoryPriorityNormal, "openscale.so", false); got != "normal priority, openscale.so had no room" {
		t.Fatalf("a normal turn that missed its first provider = %q, want %q", got, "normal priority, openscale.so had no room")
	}
}

// TestPlanPoolRoutesFollowsAnOrder pins R15 to R17: an order replaces the pool
// order and the priorities filter, high takes it once, normal and low go down
// it once and then try the unlimited routes again as slower work, and an order
// that leaves a route out never uses it.
func TestPlanPoolRoutesFollowsAnOrder(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	gamma := FactoryProviderPoolRoute{Model: "gamma/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta, gamma}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 4, FullSpeedTurns: 2, Kind: contract.FactoryProviderUnlimited},
		"gamma": {Turns: 4, Kind: contract.FactoryProviderMetered},
	}
	spill := func(string, string) bool { return true }
	noSpill := func(string, string) bool { return false }
	for _, tc := range []struct {
		name  string
		tier  string
		order []string
		spill func(string, string) bool
		want  []string
	}{
		{
			name:  "high with the unlimited provider first",
			tier:  contract.FactoryPriorityHigh,
			order: []string{"beta/model", "alpha/model"},
			spill: spill,
			want:  []string{"beta/model", "alpha/model"},
		},
		{
			name:  "normal with the metered provider first",
			tier:  contract.FactoryPriorityNormal,
			order: []string{"alpha/model", "beta/model"},
			spill: spill,
			want:  []string{"alpha/model", "beta/model (full speed)", "beta/model"},
		},
		{
			name:  "normal with the metered provider over the spill percentage",
			tier:  contract.FactoryPriorityNormal,
			order: []string{"alpha/model", "beta/model"},
			spill: noSpill,
			want:  []string{"beta/model (full speed)", "beta/model"},
		},
		{
			name:  "low with three",
			tier:  contract.FactoryPriorityLow,
			order: []string{"gamma/model", "beta/model", "alpha/model"},
			spill: spill,
			want:  []string{"gamma/model", "beta/model (full speed)", "alpha/model", "beta/model"},
		},
		{
			name:  "an order that leaves one out",
			tier:  contract.FactoryPriorityHigh,
			order: []string{"beta/model"},
			spill: spill,
			want:  []string{"beta/model"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := plannedNames(factoryPlanPoolRoutes(routes, budgets, tc.tier, tc.order, false, tc.spill))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s plan = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// TestUrgentUsesHighsOrder pins R16: urgent work with no order of its own uses
// high's.
func TestUrgentUsesHighsOrder(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta}
	highOrder := []string{"beta/model", "alpha/model"}
	pool := FactoryProviderPool{Name: "pilot", Routes: routes, Orders: map[string][]string{
		contract.FactoryPriorityHigh: highOrder,
	}}
	if got := factoryPoolOrder(pool, contract.FactoryPriorityUrgent); !reflect.DeepEqual(got, highOrder) {
		t.Fatalf("urgent order = %v, want high's %v", got, highOrder)
	}
	if got := factoryPoolOrder(pool, contract.FactoryPriorityNormal); got != nil {
		t.Fatalf("normal order = %v, want none", got)
	}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 2, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 2, Kind: contract.FactoryProviderMetered},
	}
	got := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityUrgent, highOrder, false, nil))
	if want := []string{"beta/model", "alpha/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("urgent plan = %v, want %v", got, want)
	}
}

// TestAnOrderNamingNoApprovedRouteIsIgnored pins the fallback in R18: an order
// naming none of the approved routes leaves all of them in the pool's order.
func TestAnOrderNamingNoApprovedRouteIsIgnored(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta}
	ordered, applied := factoryOrderedRoutes(routes, []string{"gamma/model"})
	if applied || !reflect.DeepEqual(ordered, routes) {
		t.Fatalf("ordered = %+v applied=%v, want all routes and not applied", ordered, applied)
	}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 2, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 2, Kind: contract.FactoryProviderUnlimited},
	}
	spill := func(string, string) bool { return true }
	withOrder := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityNormal, []string{"gamma/model"}, false, spill))
	without := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityNormal, nil, false, spill))
	if !reflect.DeepEqual(withOrder, without) {
		t.Fatalf("an order naming no approved route changed the plan: %v, want %v", withOrder, without)
	}
}

// TestAnOrderNeverAddsARoute pins R18: an order can only reorder or leave out
// the routes the approval froze.
func TestAnOrderNeverAddsARoute(t *testing.T) {
	alpha := FactoryProviderPoolRoute{Model: "alpha/model"}
	beta := FactoryProviderPoolRoute{Model: "beta/model"}
	routes := []FactoryProviderPoolRoute{alpha, beta}
	ordered, applied := factoryOrderedRoutes(routes, []string{"beta/model", "gamma/model"})
	if !applied || len(ordered) != 1 || ordered[0].Model != "beta/model" {
		t.Fatalf("ordered = %+v applied=%v, want only the approved beta route", ordered, applied)
	}
	budgets := map[string]FactoryProviderBudget{
		"alpha": {Turns: 2, Kind: contract.FactoryProviderMetered},
		"beta":  {Turns: 2, Kind: contract.FactoryProviderMetered},
	}
	got := plannedNames(factoryPlanPoolRoutes(routes, budgets, contract.FactoryPriorityHigh, []string{"beta/model", "gamma/model"}, false, nil))
	if want := []string{"beta/model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %v, want %v", got, want)
	}
}
