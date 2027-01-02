package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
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
		model := agent.Options["model"]
		pauses := []string{
			factoryAgentProvider(agent.Agent, ""),
			factoryAgentProvider(agent.Agent, model),
		}
		if group := factoryAgentGroupPauseName(agent.Agent, model); group != "" {
			pauses = append(pauses, group)
		}
		return pauses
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
// (L6). A nil w, which is a spawn, may use them all. The seat is the worker's
// route whatever the latest approval's list says: a later approval that no
// longer lists it does not let the turn run unchecked, so capacity and pauses
// still apply to it, and a worker that cannot run on it moves (L7).
func factorySeatRoutes(i FactoryItem, routes []FactoryProviderPoolRoute, w *FactoryWorker) []FactoryProviderPoolRoute {
	if w == nil {
		return routes
	}
	if seat, onAgent := factoryWorkerSeat(i, w); onAgent {
		return []FactoryProviderPoolRoute{seat}
	}
	out := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		if _, isAgent := factoryPoolAgentRoute(route); !isAgent {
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
	capacity := c.factoryPoolCapacityFor(routes, items, settings, func() string { return tier }, now)
	shared, stayed := factoryShareOrder(planned, settings, c.factoryProviderRoom(settings, items, now), factoryLastPoolProvider(i, kind))
	chosen, extra, found := factorySelectPoolRoute(shared, capacity, now)
	if !found {
		return FactoryProviderPoolRoute{}, "", false
	}
	chosenProfile := factoryPoolRouteProfile(chosen)
	missed := ""
	if len(planned) > 0 {
		first := factoryPoolRouteProfile(planned[0].Route)
		if first != "" && first != chosenProfile && !factoryPlannedRouteHasRoom(planned[0], capacity, now) {
			missed = first
		}
	}
	reason = factoryPoolChoiceReason(tier, missed, extra)
	if missed == "" && !extra && stayed != "" && stayed == chosenProfile {
		reason = factoryPoolShareReason(tier, true)
	} else if missed == "" && !extra {
		if preChosen, _, ok := factorySelectPoolRoute(planned, capacity, now); ok && factoryPoolRouteProfile(preChosen) != chosenProfile {
			reason = factoryPoolShareReason(tier, false)
		}
	}
	return chosen, reason, true
}

// factoryLastPoolProvider is the provider of the item's newest completed turn
// of kind that drew a pool route, or "" when it has none (G15).
func factoryLastPoolProvider(i FactoryItem, kind string) string {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind != kind || e.Status != "completed" || e.PoolRoute == nil {
			continue
		}
		if provider := factoryPoolRouteProfile(*e.PoolRoute); provider != "" {
			return provider
		}
	}
	return ""
}

// implementerMustMove reports whether the item's implementer is on an agent
// whose route has no room now while another approved route has (L7). It is
// false for a worker on a Marshal model and for an item with no pool. It takes
// no c.mu and may be called with it held.
func (c *FactoryController) implementerMustMove(i FactoryItem) bool {
	if c == nil || c.store == nil {
		return false
	}
	routes := factoryApprovedPoolRoutes(i, "implement")
	if len(routes) == 0 {
		return false
	}
	seat, onAgent := factoryWorkerSeat(i, factoryWorker(i, "implementer"))
	if !onAgent {
		return false
	}
	if _, _, ok := c.choosePoolRoute(i, "implement", []FactoryProviderPoolRoute{seat}); ok {
		return false
	}
	others := make([]FactoryProviderPoolRoute, 0, len(routes))
	for _, route := range routes {
		if route != seat {
			others = append(others, route)
		}
	}
	_, _, ok := c.choosePoolRoute(i, "implement", others)
	return ok
}

// factoryWaitRoutes are the approved routes a pooled step of kind may wait on.
// A parked-or-live implementer that can move to another worker waits on every
// route, so an item that can move is never shown as waiting; one that cannot
// waits on the routes its own worker may run on (L6).
func (c *FactoryController) factoryWaitRoutes(i FactoryItem, kind string) []FactoryProviderPoolRoute {
	routes := factoryApprovedPoolRoutes(i, kind)
	if kind != "implement" || c.implementerMustMove(i) {
		return routes
	}
	// A worker with no route of its own in the pool waits on the pool itself,
	// so the item shows what it waits for rather than nothing (L6).
	if own := factorySeatRoutes(i, routes, factoryWorker(i, "implementer")); len(own) > 0 {
		return own
	}
	return routes
}

// parkForAgentMove settles the live implementer turn e, which found no room on
// its agent, so its worker parks and the next pass starts a new implementer on
// another route in the same round (provider lists L7). It reports whether the
// park was prepared; when it was not, nothing changed. The caller holds c.mu.
func (c *FactoryController) parkForAgentMove(i FactoryItem, e FactoryEffect, seat FactoryProviderPoolRoute) bool {
	agent, _ := factoryPoolAgentRoute(seat)
	msg := fmt.Sprintf("%s has no room, so another worker takes over this round", agent.Agent)
	now := c.now()
	errNoMove := errors.New("factory: the turn cannot move to another worker")
	_, err := c.internalUpdate(i, "provider_limited", func(dst *FactoryItem) error {
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "prepared" {
			return ErrFactoryConflict
		}
		if !factorySettleParkedTurn(dst, last, msg, now, false) {
			return errNoMove
		}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderLimited, EffectID: e.ID, Message: msg})
		return nil
	})
	if err != nil {
		return false
	}
	c.Wake()
	return true
}
