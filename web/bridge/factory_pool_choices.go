package bridge

import (
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryChoiceTiers are the priorities a pool's choice is stated for. Urgent
// follows high, so it has no row of its own.
var factoryChoiceTiers = []string{contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow}

// poolChoices is every host pool's choice for a new turn of each priority. It
// asks the same planner and capacity a real turn is chosen by, and changes
// nothing. nil when the host defines no pool or its settings cannot be read.
func (c *FactoryController) poolChoices() []FactoryPoolChoice {
	if c == nil || c.store == nil {
		return nil
	}
	settings, _, err := c.store.HostSettings()
	if err != nil || len(settings.ProviderPools) == 0 {
		return nil
	}
	items, now := c.store.List(), c.now()
	room := c.factoryProviderRoom(settings, items, now)
	out := make([]FactoryPoolChoice, 0, len(settings.ProviderPools)*len(factoryChoiceTiers))
	for _, pool := range settings.ProviderPools {
		routes := pool.Routes
		maySpill := c.factoryMaySpill(settings, now)
		for _, tier := range factoryChoiceTiers {
			capacity := c.factoryPoolCapacityFor(routes, items, settings, func() string { return tier }, now)
			order := factoryPoolOrderFor(settings, pool.Name, tier)
			planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, tier, order, settings.WaitForFullSpeed, maySpill)
			shared := factoryShareRoutes(planned, settings, room, "")
			chosen, _, found := factorySelectPoolRoute(shared, capacity, now)
			inPlan := make(map[string]bool, len(planned))
			for _, p := range planned {
				inPlan[p.Route.Model] = true
			}
			out = append(out, FactoryPoolChoice{
				Pool: pool.Name,
				Tier: tier,
				Rows: poolChoiceRows(routes, settings, tier, order, capacity, inPlan, found, chosen, now, factoryShareRunGroups(planned, settings), room),
			})
		}
	}
	return out
}

// poolChoiceRows states each row of one pool for tier, in the order a turn
// tries them. A row's state is the first that holds (see the contract's
// FactoryPool* states); the row a turn would take is marked Next. Rows keep the
// order the person set; shared names the group a row shares its work with, and
// left is what today's share has left there.
func poolChoiceRows(routes []FactoryProviderPoolRoute, settings FactoryHostSettings, tier string, order []string, capacity map[string]factoryPoolCapacity, inPlan map[string]bool, found bool, chosen FactoryProviderPoolRoute, now time.Time, shared map[string]string, room func(string, string) factoryProviderRoom) []FactoryPoolChoiceRow {
	rows := routesInChoiceOrder(routes, settings, tier, order)
	canonical := factoryPriorityTier(tier)
	spilling := canonical == contract.FactoryPriorityNormal || canonical == contract.FactoryPriorityLow
	out := make([]FactoryPoolChoiceRow, 0, len(rows))
	for _, route := range rows {
		profile := factoryPoolRouteProfile(route)
		model := factoryPoolRouteModel(route)
		c := capacity[factoryPoolRouteCapacityKey(route)]
		unlimited := factoryPoolUnlimited(route, settings.ProviderBudgets)
		row := FactoryPoolChoiceRow{Model: route.Model, State: contract.FactoryPoolOpen, Shared: shared[strings.TrimSpace(route.Model)]}
		if !unlimited && room != nil {
			if r := room(profile, model); r.Known {
				left := r.Left
				row.Left = &left
			}
		}
		laneFull := c.FullSpeed > 0 && c.Reserved >= c.FullSpeed
		switch {
		case c.Share:
			row.State = contract.FactoryPoolShare
			if !c.Until.IsZero() && c.Until.After(now) {
				until := c.Until
				row.Until = &until
			}
		case c.Held || now.Before(c.Until):
			row.State = contract.FactoryPoolPaused
			if !c.Until.IsZero() && c.Until.After(now) {
				until := c.Until
				row.Until = &until
			}
		case c.Turns > 0 && c.Reserved >= c.Turns:
			row.State = contract.FactoryPoolFull
		// The planner leaves a metered route out of a spilling tier only when
		// the pool has an unlimited route and the route may not spill; that
		// absence is what kept means.
		case spilling && !unlimited && !inPlan[route.Model]:
			row.State = contract.FactoryPoolKept
		case laneFull && unlimited && spilling && settings.WaitForFullSpeed:
			row.State = contract.FactoryPoolFull
		case laneFull:
			row.State = contract.FactoryPoolSlower
		}
		row.Next = found && route.Model == chosen.Model
		out = append(out, row)
	}
	return out
}

// routesInChoiceOrder is the tier's routes in the order a turn tries them:
// the order the pool states for the tier, or the pool's own order with the
// routes the tier's providers take first when it states none.
func routesInChoiceOrder(routes []FactoryProviderPoolRoute, settings FactoryHostSettings, tier string, order []string) []FactoryProviderPoolRoute {
	if ordered, applied := factoryOrderedRoutes(routes, order); applied {
		return ordered
	}
	kept := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		if factoryTakesTier(settings.ProviderBudgets[factoryPoolRouteProfile(route)], tier) {
			kept = append(kept, route)
		}
	}
	if len(kept) == 0 {
		return routes
	}
	return kept
}
