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
