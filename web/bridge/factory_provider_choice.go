package bridge

import (
	"fmt"
	"time"

	"marshal/web/bridge/contract"
)

// Which provider of its pool an implementer turn runs on (background lanes
// D1 to D4).
//
// A metered provider is fast and spends a quota. An unlimited one is limited
// only by its lanes. A turn something waits for takes the pool in its
// approved order; any other turn takes the unlimited routes first, and spends
// a quota only while there is plenty of it.

// factoryProviderSpillPercentDefault is the used percentage of a metered
// provider's fullest window at which ordinary turns stop spilling onto it.
const factoryProviderSpillPercentDefault = 50

// factoryPoolUrgentReason says why effect e of item i is urgent, or "" when it
// is not (D2).
func factoryPoolUrgentReason(i FactoryItem, e FactoryEffect, items []FactoryItem) string {
	switch tier := factoryEffectivePriorities(items)[i.ID].Effective; tier {
	case contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh:
		return tier + " priority"
	}
	counts, _ := factoryBlockedQueuedCounts(items)
	switch n := counts[i.ID]; {
	case n == 1:
		return "1 item waits for this"
	case n > 1:
		return fmt.Sprintf("%d items wait for this", n)
	}
	if e.Round > 1 {
		return "it repairs a review or a failed check"
	}
	return ""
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

// factoryOrderPoolRoutes is the order a turn tries its approved routes in. An
// urgent turn, and any turn of a pool with no unlimited route, keeps the
// approved order. An ordinary turn tries the unlimited routes first and then
// the metered ones it may spill onto (D2, D3). It never adds a route.
func factoryOrderPoolRoutes(routes []FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgent bool, maySpill func(profile string) bool) []FactoryProviderPoolRoute {
	var unlimited, metered []FactoryProviderPoolRoute
	for _, route := range routes {
		if factoryPoolUnlimited(route, budgets) {
			unlimited = append(unlimited, route)
		} else if maySpill(factoryPoolRouteProfile(route)) {
			metered = append(metered, route)
		}
	}
	if urgent || len(unlimited) == 0 {
		return routes
	}
	return append(unlimited, metered...)
}

// factoryPoolChoiceReason is the sentence recorded with a chosen route (D4).
func factoryPoolChoiceReason(route FactoryProviderPoolRoute, budgets map[string]FactoryProviderBudget, urgentReason string) string {
	switch {
	case urgentReason != "":
		return urgentReason
	case factoryPoolUnlimited(route, budgets):
		return "nothing waits for this"
	}
	return "no unlimited lane was free"
}

// factoryMaySpill answers whether an ordinary turn may run on a metered
// provider now: its plan has a fresh reading and every window is under the
// host's spill percentage. An unknown plan is not spent on ordinary work (D3).
func (c *FactoryController) factoryMaySpill(settings FactoryHostSettings, now time.Time) func(profile string) bool {
	percent := settings.ProviderSpillPercent
	if percent == 0 {
		percent = factoryProviderSpillPercentDefault
	}
	seam := c.planUsageSeam()
	return func(profile string) bool {
		if seam.reading == nil {
			return false
		}
		usage, fresh := seam.reading(profile)
		if !fresh {
			return false
		}
		_, over := factoryProviderWindow(usage, profile, float64(percent)/100, now)
		return !over
	}
}
