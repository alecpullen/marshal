package bridge

import (
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// Which provider of its pool an implementer turn runs on (background lanes
// D1 to D4, priority routing R1 to R8).
//
// A metered provider is fast and spends a quota. An unlimited one is limited
// only by its lanes, though some of those lanes are full speed and more run
// slower (R3). A turn's priority alone decides its route: high and urgent
// turns take the pool in its approved order, while normal and low turns
// prefer a free full-speed unlimited lane, then a metered provider under the
// spill percentage, then extra slower work on an unlimited provider.

// factoryProviderSpillPercentDefault is the used percentage of a metered
// provider's fullest window at which ordinary turns stop spilling onto it.
const factoryProviderSpillPercentDefault = 50

// factoryPoolTier is the tier item i's turns run at: its effective priority,
// and normal when it has none (R1).
func factoryPoolTier(i FactoryItem, items []FactoryItem) string {
	if p, ok := factoryEffectivePriorities(items)[i.ID]; ok {
		if tier := p.tier(); tier != "" {
			return tier
		}
	}
	return factoryPriorityTier(i.Priority)
}

// factoryTakesTier reports whether a budget's provider takes work of tier. A
// budget that names no tiers takes them all.
func factoryTakesTier(budget FactoryProviderBudget, tier string) bool {
	if len(budget.Priorities) == 0 {
		return true
	}
	for _, named := range budget.Priorities {
		if named == tier {
			return true
		}
	}
	return false
}

// factoryPoolUnlimited reports whether a route's provider is limited only by
// its lanes.
func factoryPoolUnlimited(route FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget) bool {
	return budgets[factoryPoolRouteProfile(route)].Kind == contract.FactoryProviderUnlimited
}

// factoryPoolOrder is the order pool states for tier, and nil when it states
// none. Urgent falls back to high's.
func factoryPoolOrder(pool FactoryProviderPool, tier string) []string {
	canonical := factoryPriorityTier(tier)
	if order := pool.Orders[canonical]; len(order) > 0 {
		return order
	}
	if canonical == contract.FactoryPriorityUrgent {
		if order := pool.Orders[contract.FactoryPriorityHigh]; len(order) > 0 {
			return order
		}
	}
	return nil
}

// factoryPlannedRoute is one route a turn may try, in order. FullSpeed is true
// when it may only be taken while a full-speed lane is free.
type factoryPlannedRoute struct {
	Route     FactoryProviderPoolRoute
	FullSpeed bool
}

// factoryOrderedRoutes is the approved routes order names, in its order. It
// answers all of them, as they were, when order is empty or names none of them,
// so an item approved before a settings change never waits for ever.
func factoryOrderedRoutes(routes []FactoryProviderPoolRoute, order []string) (ordered []FactoryProviderPoolRoute, applied bool) {
	if len(order) == 0 {
		return routes, false
	}
	byModel := make(map[string]FactoryProviderPoolRoute, len(routes))
	for _, route := range routes {
		byModel[strings.TrimSpace(route.Model)] = route
	}
	out := make([]FactoryProviderPoolRoute, 0, len(order))
	for _, name := range order {
		if route, ok := byModel[strings.TrimSpace(name)]; ok {
			out = append(out, route)
		}
	}
	if len(out) == 0 {
		return routes, false
	}
	return out, true
}

// factoryPoolOrderFor returns the order the named host pool states for tier,
// or nil when the host defines no such pool or it states none.
func factoryPoolOrderFor(settings FactoryHostSettings, name, tier string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	for _, pool := range settings.ProviderPools {
		if pool.Name == name {
			return factoryPoolOrder(pool, tier)
		}
	}
	return nil
}

// factoryPlanPoolRoutes is the order a turn of tier tries its approved routes
// in (R2 to R6, R15 to R18). A route may appear twice: once at full speed, and
// once as extra work. It never adds a route the approval did not freeze; a new
// default reaches an item as a new route-only approval from factory_follow.go.
//
// When order applies, it replaces the priorities filter and the pool's own
// order with the routes it names, in its order (R15 to R17). Otherwise the
// routes whose provider does not take the tier are dropped first; when that
// would drop them all, none are dropped, so an item approved before a settings
// change never waits for ever (R5). High and urgent turns, and a pool with no
// unlimited provider, try the rest in the pool's order (R2, R6). Normal and low
// turns try unlimited routes at full speed, then metered providers under the
// spill percentage, then the unlimited routes as extra slower work, that third
// step left out when waitForFullSpeed is set (R3, R4). Across an order, normal
// and low turns go down it once, unlimited at full speed and metered under the
// spill percentage, then the unlimited routes again as slower work (R17).
func factoryPlanPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, tier string, order []string, waitForFullSpeed bool, maySpill func(profile, model string) bool) []factoryPlannedRoute {
	canonical := factoryPriorityTier(tier)
	if ordered, applied := factoryOrderedRoutes(routes, order); applied {
		return factoryPlanOrderedRoutes(ordered, budgets, canonical, waitForFullSpeed, maySpill)
	}
	kept := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		if factoryTakesTier(budgets[factoryPoolRouteProfile(route)], tier) {
			kept = append(kept, route)
		}
	}
	if len(kept) == 0 {
		kept = routes
	}
	inOrder := make([]factoryPlannedRoute, 0, len(kept))
	for _, route := range kept {
		inOrder = append(inOrder, factoryPlannedRoute{Route: route})
	}
	if canonical != contract.FactoryPriorityNormal && canonical != contract.FactoryPriorityLow {
		return inOrder
	}
	var unlimited, metered []FactoryProviderPoolRoute
	for _, route := range kept {
		if factoryPoolUnlimited(route, budgets) {
			unlimited = append(unlimited, route)
		} else {
			metered = append(metered, route)
		}
	}
	if len(unlimited) == 0 {
		return inOrder
	}
	planned := make([]factoryPlannedRoute, 0, len(kept)*2)
	for _, route := range unlimited {
		planned = append(planned, factoryPlannedRoute{Route: route, FullSpeed: true})
	}
	for _, route := range metered {
		if maySpill != nil && maySpill(factoryPoolRouteProfile(route), factoryPoolRouteModel(route)) {
			planned = append(planned, factoryPlannedRoute{Route: route})
		}
	}
	if !waitForFullSpeed {
		for _, route := range unlimited {
			planned = append(planned, factoryPlannedRoute{Route: route})
		}
	}
	return planned
}

// factoryPlanOrderedRoutes plans a turn whose pool states an order (R15 to
// R17). High and urgent turns go down it once. Normal and low turns go down it
// once, unlimited routes at full speed and metered routes under the spill
// percentage, then the unlimited routes again as slower work unless
// waitForFullSpeed; an order with no unlimited route keeps its listed order
// (R6).
func factoryPlanOrderedRoutes(ordered []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, canonical string, waitForFullSpeed bool, maySpill func(profile, model string) bool) []factoryPlannedRoute {
	inOrder := make([]factoryPlannedRoute, 0, len(ordered))
	for _, route := range ordered {
		inOrder = append(inOrder, factoryPlannedRoute{Route: route})
	}
	if canonical != contract.FactoryPriorityNormal && canonical != contract.FactoryPriorityLow {
		return inOrder
	}
	hasUnlimited := false
	for _, route := range ordered {
		if factoryPoolUnlimited(route, budgets) {
			hasUnlimited = true
			break
		}
	}
	if !hasUnlimited {
		return inOrder
	}
	planned := make([]factoryPlannedRoute, 0, len(ordered)*2)
	for _, route := range ordered {
		if factoryPoolUnlimited(route, budgets) {
			planned = append(planned, factoryPlannedRoute{Route: route, FullSpeed: true})
		} else if maySpill != nil && maySpill(factoryPoolRouteProfile(route), factoryPoolRouteModel(route)) {
			planned = append(planned, factoryPlannedRoute{Route: route})
		}
	}
	if !waitForFullSpeed {
		for _, route := range ordered {
			if factoryPoolUnlimited(route, budgets) {
				planned = append(planned, factoryPlannedRoute{Route: route})
			}
		}
	}
	return planned
}

// factoryPoolChoiceReason is the sentence recorded with a chosen route (R8,
// R19): "<tier> priority", "<tier> priority, <missed> had no room" when the
// first provider in the turn's order was not taken, and "<tier> priority, on a
// busy provider" for extra work.
func factoryPoolChoiceReason(tier, missed string, extra bool) string {
	if extra {
		return tier + " priority, on a busy provider"
	}
	if missed != "" {
		return tier + " priority, " + missed + " had no room"
	}
	return tier + " priority"
}

// factoryPoolShareReason is the reason of a turn sharing decided (G17): it
// stayed with the provider it used, or took the one with the most of today's
// share left.
func factoryPoolShareReason(tier string, stayed bool) string {
	if stayed {
		return tier + " priority, stays with the provider it used"
	}
	return tier + " priority, most of today's share left"
}

// factoryPlannedRouteHasRoom reports whether the selector would take plan now:
// its profile is not held, is not at its turn cap, and a full-speed route also
// needs a full-speed lane free.
func factoryPlannedRouteHasRoom(plan factoryPlannedRoute, capacity map[string]factoryPoolCapacity, now time.Time) bool {
	profile := factoryPoolRouteProfile(plan.Route)
	if profile == "" {
		return false
	}
	c := capacity[factoryPoolRouteCapacityKey(plan.Route)]
	if c.Held || now.Before(c.Until) {
		return false
	}
	if c.Turns > 0 && c.Reserved >= c.Turns {
		return false
	}
	if plan.FullSpeed && c.FullSpeed > 0 && c.Reserved >= c.FullSpeed {
		return false
	}
	return true
}

// factoryMaySpill answers whether an ordinary turn may run on a metered
// provider now: its plan has a fresh reading and every window is under the
// host's spill percentage. An unknown plan is not spent on ordinary work (D3).
func (c *FactoryController) factoryMaySpill(settings FactoryHostSettings, now time.Time) func(profile, model string) bool {
	percent := settings.ProviderSpillPercent
	if percent == 0 {
		percent = factoryProviderSpillPercentDefault
	}
	seam := c.planUsageSeam()
	return func(profile, model string) bool {
		if seam.reading == nil {
			return false
		}
		usage, fresh := seam.reading(profile)
		if !fresh {
			return false
		}
		grouped := factoryUsageIsGrouped(usage)
		usage = factoryUsageForModel(usage, model)
		if grouped && len(usage.Windows) == 0 {
			// The reading has quota groups but says nothing about this model's
			// group: its plan is unknown, so it is not spent on ordinary work.
			return false
		}
		filtered := usage
		if budget, ok := settings.ProviderBudgets[profile]; ok && budget.DailyShare && seam.day != nil {
			if day, ok := seam.day(profile, model); ok && !day.Ignored {
				skip := strings.ToLower(strings.TrimSpace(day.Window))
				windows := make([]contract.UsageWindow, 0, len(usage.Windows))
				for _, w := range usage.Windows {
					if strings.ToLower(strings.TrimSpace(w.Label)) == skip {
						continue
					}
					windows = append(windows, w)
				}
				filtered.Windows = windows
			}
		}
		_, over := factoryProviderWindow(filtered, profile, float64(percent)/100, now)
		return !over
	}
}
