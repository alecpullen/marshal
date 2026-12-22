package bridge

import (
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

// Factory provider pools (factory provider pools design, task 1).
//
// A host defines named, ordered inference routes — pools — and per-profile
// budgets in its factory settings. A draft selects a pool by name, and the
// approval freezes the ordered routes it resolved, so a later host edit cannot
// change an approved item's route order or add a provider to it.

// factoryValidateProviderPools refuses pools the scheduler could not order or
// account for: a pool with no name, two pools of one name, an empty pool, a
// route that is not a canonical "<provider>/<model>" reference, a route whose
// provider profile appears twice in one pool (which would leave its turn
// reservation ambiguous), a repeated route, or a thinking level with whitespace
// in it.
func factoryValidateProviderPools(pools []FactoryProviderPool) error {
	seen := map[string]bool{}
	for _, pool := range pools {
		name := strings.TrimSpace(pool.Name)
		if name == "" {
			return fmt.Errorf("host settings provider pool with no name")
		}
		if name != pool.Name {
			return fmt.Errorf("host settings provider pool %q has surrounding whitespace", pool.Name)
		}
		if seen[name] {
			return fmt.Errorf("host settings provider pool %q defined twice", name)
		}
		seen[name] = true
		if len(pool.Routes) == 0 {
			return fmt.Errorf("host settings provider pool %q has no routes", name)
		}
		profiles := map[string]bool{}
		routes := map[string]bool{}
		for _, route := range pool.Routes {
			provider, model, ok := parseBridgeModelRef(strings.TrimSpace(route.Model))
			if !ok {
				return fmt.Errorf("host settings provider pool %q route %q is not a canonical provider/model reference", name, route.Model)
			}
			if !factoryThinkingValid(route.Thinking) {
				return fmt.Errorf("host settings provider pool %q route %q has an invalid thinking level", name, route.Model)
			}
			if profiles[provider] {
				return fmt.Errorf("host settings provider pool %q names provider profile %q twice", name, provider)
			}
			profiles[provider] = true
			key := provider + "/" + model + "\x00" + route.Thinking
			if routes[key] {
				return fmt.Errorf("host settings provider pool %q lists route %q twice", name, route.Model)
			}
			routes[key] = true
		}
	}
	return nil
}

// factoryValidateProviderBudgets refuses budgets the scheduler could not honour:
// a budget keyed by no profile, a budget whose key has surrounding whitespace, a
// negative turn or request limit, a capacity error code that is empty or
// carries whitespace (it is an exact machine-readable HTTP code, not a phrase),
// a namespace with whitespace or without a request limit, or profiles sharing a
// namespace with different request limits (they share one slot directory, so
// its cap must be one number).
func factoryValidateProviderBudgets(budgets map[string]FactoryProviderBudget) error {
	seenNamespace := map[string]string{} // effective namespace -> profile that named it first
	for profile, budget := range budgets {
		name := strings.TrimSpace(profile)
		if name == "" {
			return fmt.Errorf("host settings provider budget with no profile")
		}
		if name != profile {
			return fmt.Errorf("host settings provider budget profile %q has surrounding whitespace", profile)
		}
		if budget.Turns < 0 {
			return fmt.Errorf("host settings provider budget %q turn limit %d, want a positive limit or absent", name, budget.Turns)
		}
		if budget.Requests < 0 {
			return fmt.Errorf("host settings provider budget %q request limit %d, want a positive limit or absent", name, budget.Requests)
		}
		switch budget.Kind {
		case "", contract.FactoryProviderMetered, contract.FactoryProviderUnlimited:
		default:
			return fmt.Errorf("host settings provider budget %q kind %q, want metered or unlimited", name, budget.Kind)
		}
		if budget.Kind == contract.FactoryProviderUnlimited && budget.Turns == 0 {
			return fmt.Errorf("host settings provider budget %q is unlimited and needs a turn limit: its lane count", name)
		}
		if budget.Namespace != "" {
			if strings.TrimSpace(budget.Namespace) != budget.Namespace {
				return fmt.Errorf("host settings provider budget %q namespace has surrounding whitespace", name)
			}
			if budget.Requests == 0 {
				return fmt.Errorf("host settings provider budget %q names a namespace with no request limit", name)
			}
		}
		for _, code := range budget.CapacityErrorCodes {
			if code == "" || strings.TrimSpace(code) != code || strings.ContainsAny(code, " \t\r\n\v\f") {
				return fmt.Errorf("host settings provider budget %q has invalid capacity error code %q", name, code)
			}
		}
		if budget.Requests == 0 {
			continue
		}
		// Profiles that resolve to one slot directory are aliases: they
		// share its slots, so its request cap must be the same number.
		ns := providerSlotNamespace(name, budget.Namespace)
		if first, ok := seenNamespace[ns]; ok {
			if first != "" && budgets[first].Requests != budget.Requests {
				return fmt.Errorf("host settings provider budgets %q and %q share namespace %q with request limits %d and %d",
					first, name, ns, budgets[first].Requests, budget.Requests)
			}
			continue
		}
		seenNamespace[ns] = name
	}
	return nil
}

// factoryClonePoolRoutes returns a copy of routes that shares no backing array
// with it, so an approval's frozen routes and the host settings cannot mutate
// one another.
func factoryClonePoolRoutes(routes []FactoryProviderPoolRoute) []FactoryProviderPoolRoute {
	if routes == nil {
		return nil
	}
	out := make([]FactoryProviderPoolRoute, len(routes))
	copy(out, routes)
	return out
}

// factoryPoolByName returns the routes of a named host pool, or false when the
// host defines none of that name.
func factoryPoolByName(settings FactoryHostSettings, name string) ([]FactoryProviderPoolRoute, bool) {
	for _, pool := range settings.ProviderPools {
		if pool.Name == name {
			return pool.Routes, true
		}
	}
	return nil, false
}

// factoryPoolProviderEngineSupported reports whether a provider profile's type
// is an inference adapter a factory implementer can run a turn through. An
// engine that is not one of Marshal's supported providers — a provider of a
// kind the agent cannot call — is refused for a pool route rather than stored
// in a pool the scheduler would silently skip.
func factoryPoolProviderEngineSupported(kind string) bool {
	switch kind {
	case "", "openai_compatible", "ollama", "anthropic", "openai_codex":
		return true
	}
	return false
}

// factoryApprovalPoolRoute is one route of an approved implementer pool, in the
// configuration's own route shape: the canonical {model, thinking} object a
// worker's session is started with. A route that names no thinking level states
// the model alone, exactly as factoryModelRouting writes a pinned route.
func factoryApprovalPoolRoute(route FactoryProviderPoolRoute) []byte {
	return []byte(`{"model":` + factoryQuoteJSON(route.Model) + `}`)
}

// factoryQuoteJSON renders a string as a JSON string literal, for the small
// fixed shapes built by concatenation above.
func factoryQuoteJSON(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
