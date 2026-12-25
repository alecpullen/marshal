package bridge

import (
	"encoding/json"
	"strings"
	"time"
)

// Factory provider lists (docs/provider-lists/feature-spec.md, L1 to L8).
//
// A pool route may name an external agent instead of a Marshal model:
// "agent:claude/haiku" is the agent claude with the model option haiku, and
// the route's thinking level is the agent's effort option. The agent's name is
// the route's provider everywhere a provider is named, as factoryAgentProvider
// writes it, so budgets, orders, pauses and plan readings need no new key.

// factoryPoolAgentPrefix marks a pool route that names an external agent.
const factoryPoolAgentPrefix = "agent:"

// factoryPoolAgentRoute reads the external agent a pool route names:
// "agent:claude/haiku" with thinking "low" is claude with the options model
// haiku and effort low. ok is false for a route that names a Marshal model.
func factoryPoolAgentRoute(route FactoryProviderPoolRoute) (agent factoryAgentRoute, ok bool) {
	ref := strings.TrimSpace(route.Model)
	if !strings.HasPrefix(ref, factoryPoolAgentPrefix) {
		return factoryAgentRoute{}, false
	}
	name, model, found := strings.Cut(strings.TrimPrefix(ref, factoryPoolAgentPrefix), "/")
	if !found || strings.TrimSpace(name) == "" || strings.TrimSpace(model) == "" {
		return factoryAgentRoute{}, false
	}
	if strings.ContainsAny(name+model, " \t\r\n\v\f") {
		return factoryAgentRoute{}, false
	}
	out := factoryAgentRoute{Agent: name, Options: map[string]string{"model": model}}
	if thinking := strings.TrimSpace(route.Thinking); thinking != "" {
		out.Options["effort"] = thinking
	}
	return out, true
}

// factoryPoolAgentRouting is route as the routing object a pinned agent route
// is written as, or nil for a route that names a Marshal model.
func factoryPoolAgentRouting(route FactoryProviderPoolRoute) json.RawMessage {
	agent, ok := factoryPoolAgentRoute(route)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(agent)
	if err != nil {
		return nil
	}
	return raw
}

// factoryPoolHasAgent reports whether any of routes names an external agent.
func factoryPoolHasAgent(routes []FactoryProviderPoolRoute) bool {
	for _, route := range routes {
		if _, ok := factoryPoolAgentRoute(route); ok {
			return true
		}
	}
	return false
}

// factoryPoolRoutePauses are the names a pause of any of which stops route:
// its provider, and for an agent also the agent's model.
func factoryPoolRoutePauses(route FactoryProviderPoolRoute) []string {
	if agent, ok := factoryPoolAgentRoute(route); ok {
		return []string{
			factoryAgentProvider(agent.Agent, ""),
			factoryAgentProvider(agent.Agent, agent.Options["model"]),
		}
	}
	if profile := factoryPoolRouteProfile(route); profile != "" {
		return []string{profile}
	}
	return nil
}

// poolRoutePausedLocked reports whether a pause holds route now: a pause of its
// provider or, for an agent route, of its agent or the agent's model (provider
// lists L5). It answers the latest lift among the pauses that hold it. The
// caller holds c.obsMu.
func (c *FactoryController) poolRoutePausedLocked(route FactoryProviderPoolRoute, now time.Time) (time.Time, bool) {
	var until time.Time
	held := false
	for _, name := range factoryPoolRoutePauses(route) {
		if p := c.obs.providers[name]; p != nil && now.Before(p.until) {
			held = true
			if p.until.After(until) {
				until = p.until
			}
		}
	}
	return until, held
}

// factoryPoolChoosesAt reports whether an effect of this kind chooses a pool
// route when it is dispatched: a pooled turn, or an implementer's spawn, which
// starts the worker on the route it chose (provider lists L5).
func factoryPoolChoosesAt(e FactoryEffect) bool {
	return factoryPooledTurn(e.Kind) || (e.Kind == "spawn" && e.WorkerRole == "implementer")
}

// factoryDispatchPoolRoutes are the approved routes an effect chooses from when
// it is dispatched, and nil for an effect that chooses none. An implementer's
// turn runs on its worker's seat alone when the worker is on an agent, and
// otherwise on the Marshal models (L6). A review draws every route of its pool.
// A spawn chooses only when its pool holds an agent route, so a pool with none
// is unchanged.
func factoryDispatchPoolRoutes(i FactoryItem, e FactoryEffect) []FactoryProviderPoolRoute {
	switch {
	case e.Kind == "implement":
		return factorySeatRoutes(i, factoryApprovedPoolRoutes(i, "implement"), e.Worker)
	case e.Kind == "review":
		return factoryApprovedPoolRoutes(i, "review")
	case e.Kind == "spawn" && e.WorkerRole == "implementer":
		routes := factoryApprovedPoolRoutes(i, "implement")
		if !factoryPoolHasAgent(routes) {
			return nil
		}
		return routes
	}
	return nil
}

// factoryEffectPoolRoute is the route the named effect was admitted on, or nil
// when it was admitted on none.
func factoryEffectPoolRoute(i FactoryItem, effectID string) *FactoryProviderPoolRoute {
	for _, e := range i.Effects {
		if e.ID != effectID || e.PoolRoute == nil {
			continue
		}
		route := *e.PoolRoute
		return &route
	}
	return nil
}

// factoryWorkerSeat is the external agent route the pool started worker w on,
// read from w's spawn effect. ok is false for a worker on Marshal's own agent,
// for a pinned route, and when the spawn effect is not in the journal.
func factoryWorkerSeat(i FactoryItem, w *FactoryWorker) (route FactoryProviderPoolRoute, ok bool) {
	if w == nil || w.SpawnEffectID == "" {
		return FactoryProviderPoolRoute{}, false
	}
	pooled := factoryEffectPoolRoute(i, w.SpawnEffectID)
	if pooled == nil {
		return FactoryProviderPoolRoute{}, false
	}
	if _, isAgent := factoryPoolAgentRoute(*pooled); !isAgent {
		return FactoryProviderPoolRoute{}, false
	}
	return *pooled, true
}

// factorySeatRoutes is the part of routes a turn of worker w may run on: the
// seat alone for a worker on an agent, and the Marshal models for any other
// (L6). A nil w, which is a spawn, may use them all.
func factorySeatRoutes(i FactoryItem, routes []FactoryProviderPoolRoute, w *FactoryWorker) []FactoryProviderPoolRoute {
	if w == nil {
		return routes
	}
	seat, onAgent := factoryWorkerSeat(i, w)
	out := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		_, isAgent := factoryPoolAgentRoute(route)
		switch {
		case onAgent && route == seat:
			out = append(out, route)
		case !onAgent && !isAgent:
			out = append(out, route)
		}
	}
	return out
}

// choosePoolRoute picks the route a pooled step of kind would take now from
// the routes given, by the item's tier, its pool's order and the capacity
// observed, with the reason to record. ok is false when none has room. It
// takes no c.mu and may be called with it held.
func (c *FactoryController) choosePoolRoute(i FactoryItem, kind string, routes []FactoryProviderPoolRoute) (route FactoryProviderPoolRoute, reason string, ok bool) {
	settings, _, serr := c.store.HostSettings()
	if serr != nil {
		settings = FactoryHostSettings{}
	}
	items, now := c.store.List(), c.now()
	tier := factoryPoolTier(i, items)
	conf := factoryItemConfig(i)
	poolName := conf.ImplementerPool
	if kind == "review" {
		poolName = conf.ReviewerPool
	}
	order := factoryPoolOrderFor(settings, poolName, tier)
	planned := factoryPlanPoolRoutes(routes, settings.ProviderBudgets, tier, order, settings.WaitForFullSpeed, c.factoryMaySpill(settings, now))
	capacity := c.factoryPoolCapacityFor(routes, items, settings, now)
	chosen, extra, found := factorySelectPoolRoute(planned, capacity, now)
	if !found {
		return FactoryProviderPoolRoute{}, "", false
	}
	missed := ""
	if len(planned) > 0 {
		if first := factoryPoolRouteProfile(planned[0].Route); first != "" && first != factoryPoolRouteProfile(chosen) {
			missed = first
		}
	}
	return chosen, factoryPoolChoiceReason(tier, missed, extra), true
}
