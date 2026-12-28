package bridge

import (
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

// Model groups (model groups G1, G4): a group is one model at several
// providers, and a pool that names groups draws its routes from them. The
// daemon writes such a pool's routes and keeps its per-tier orders in step.

// factoryApplyModelGroups writes the routes of each pool that names groups, and
// puts the models a group gained since prev into the pool's orders.
func factoryApplyModelGroups(next, prev FactoryHostSettings) FactoryHostSettings {
	next = factoryCloneHostSettings(next)
	groups := map[string]FactoryModelGroup{}
	for _, g := range next.ModelGroups {
		groups[g.Name] = g
	}
	prevGroups := map[string]map[string]bool{}
	for _, g := range prev.ModelGroups {
		models := map[string]bool{}
		for _, m := range g.Models {
			models[m.Model] = true
		}
		prevGroups[g.Name] = models
	}
	prevPools := map[string]FactoryProviderPool{}
	for _, p := range prev.ProviderPools {
		prevPools[p.Name] = p
	}

	for i := range next.ProviderPools {
		pool := &next.ProviderPools[i]
		if len(pool.Groups) == 0 {
			continue
		}
		// The routes the groups give, in the order the pool lists them, and
		// which group each model belongs to.
		groupOf := map[string]string{}
		type orderedRoute struct {
			route contract.FactoryProviderPoolRoute
			group string
		}
		var groupRoutes []orderedRoute
		for _, pg := range pool.Groups {
			g, ok := groups[pg.Name]
			if !ok {
				continue
			}
			for _, m := range g.Models {
				groupOf[m.Model] = pg.Name
				groupRoutes = append(groupRoutes, orderedRoute{
					route: contract.FactoryProviderPoolRoute{Model: m.Model, Thinking: pg.Thinking},
					group: pg.Name,
				})
			}
		}
		desired := map[string]contract.FactoryProviderPoolRoute{}
		for _, gr := range groupRoutes {
			desired[gr.route.Model] = gr.route
		}

		// Routes that were routes before keep their order; new ones go after
		// the last route of their group, or at the end when there is none.
		out := make([]contract.FactoryProviderPoolRoute, 0, len(groupRoutes))
		added := map[string]bool{}
		if prevPool, ok := prevPools[pool.Name]; ok {
			for _, r := range prevPool.Routes {
				if d, ok := desired[r.Model]; ok && !added[r.Model] {
					out = append(out, d)
					added[r.Model] = true
				}
			}
		}
		for _, gr := range groupRoutes {
			model := gr.route.Model
			if added[model] {
				continue
			}
			idx := -1
			for n, r := range out {
				if groupOf[r.Model] == gr.group {
					idx = n
				}
			}
			if idx >= 0 {
				out = append(out, contract.FactoryProviderPoolRoute{})
				copy(out[idx+2:], out[idx+1:])
				out[idx+1] = gr.route
			} else {
				out = append(out, gr.route)
			}
			added[model] = true
		}
		pool.Routes = out

		// Orders: a model that left the groups leaves the orders, and an order
		// that becomes empty is removed.
		orders := factoryClonePoolOrders(pool.Orders)
		inNewOrders := map[string]bool{}
		for _, order := range pool.Orders {
			for _, ref := range order {
				inNewOrders[ref] = true
			}
		}
		for tier, order := range orders {
			kept := make([]string, 0, len(order))
			for _, ref := range order {
				if _, ok := desired[ref]; ok {
					kept = append(kept, ref)
				}
			}
			if len(kept) == 0 {
				delete(orders, tier)
			} else {
				orders[tier] = kept
			}
		}
		// A model a group gained goes into each order, unless this save's
		// orders already take the choice as written (they name the model) or
		// the model was in the group before.
		for _, gr := range groupRoutes {
			model := gr.route.Model
			if inNewOrders[model] {
				continue
			}
			if prevGroups[gr.group][model] {
				continue
			}
			kind := factoryPoolModelKind(next.ProviderBudgets, model)
			for tier, order := range orders {
				if factoryOrderContains(order, model) {
					continue
				}
				idx := -1
				for n, ref := range order {
					if groupOf[ref] == gr.group && factoryPoolModelKind(next.ProviderBudgets, ref) == kind {
						idx = n
					}
				}
				if idx >= 0 {
					order = append(order, "")
					copy(order[idx+2:], order[idx+1:])
					order[idx+1] = model
				} else {
					order = append(order, model)
				}
				orders[tier] = order
			}
		}
		if len(orders) == 0 {
			pool.Orders = nil
		} else {
			pool.Orders = orders
		}
	}
	return next
}

func factoryOrderContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// factoryPoolModelKind is the provider kind a model belongs to, metered when
// the host states no kind.
func factoryPoolModelKind(budgets map[string]FactoryProviderBudget, model string) string {
	provider, _, ok := parseBridgeModelRef(model)
	if !ok {
		return contract.FactoryProviderMetered
	}
	kind := budgets[provider].Kind
	if kind == "" {
		return contract.FactoryProviderMetered
	}
	return kind
}

// factoryValidateModelGroups refuses model groups a pool could not draw from:
// a group with no name or a name twice, a group with no model, two models of
// one provider, a reference that is not canonical, a pool that names an unknown
// group or one twice, two groups of one pool that share a provider, a group
// with an invalid thinking level, and a default pool that does not exist.
func factoryValidateModelGroups(s FactoryHostSettings) error {
	groups := map[string]FactoryModelGroup{}
	for _, g := range s.ModelGroups {
		name := g.Name
		if name == "" {
			return fmt.Errorf("host settings model group with no name")
		}
		if name != strings.TrimSpace(name) {
			return fmt.Errorf("host settings model group %q has surrounding whitespace", name)
		}
		if _, ok := groups[name]; ok {
			return fmt.Errorf("host settings model group %q defined twice", name)
		}
		groups[name] = g
		if len(g.Models) == 0 {
			return fmt.Errorf("host settings model group %q has no models", name)
		}
		providers := map[string]bool{}
		for _, m := range g.Models {
			ref := m.Model
			if ref != strings.TrimSpace(ref) {
				return fmt.Errorf("host settings model group %q model %q has surrounding whitespace", name, ref)
			}
			provider, _, ok := parseBridgeModelRef(ref)
			if !ok {
				return fmt.Errorf("host settings model group %q model %q is not a canonical provider/model reference", name, ref)
			}
			if providers[provider] {
				return fmt.Errorf("host settings model group %q names provider %q twice", name, provider)
			}
			providers[provider] = true
		}
	}

	pools := map[string]bool{}
	for _, pool := range s.ProviderPools {
		pools[pool.Name] = true
	}
	for _, pool := range s.ProviderPools {
		seen := map[string]bool{}
		providerGroup := map[string]string{}
		for _, pg := range pool.Groups {
			g, ok := groups[pg.Name]
			if !ok {
				return fmt.Errorf("host settings provider pool %q names unknown model group %q", pool.Name, pg.Name)
			}
			if seen[pg.Name] {
				return fmt.Errorf("host settings provider pool %q names model group %q twice", pool.Name, pg.Name)
			}
			seen[pg.Name] = true
			if !factoryThinkingValid(pg.Thinking) {
				return fmt.Errorf("host settings provider pool %q model group %q has an invalid thinking level", pool.Name, pg.Name)
			}
			for _, m := range g.Models {
				provider, _, ok := parseBridgeModelRef(m.Model)
				if !ok {
					continue
				}
				if earlier, ok := providerGroup[provider]; ok {
					return fmt.Errorf("host settings provider pool %q names provider %q in both model group %q and %q", pool.Name, provider, earlier, pg.Name)
				}
				providerGroup[provider] = pg.Name
			}
		}
	}
	if s.DefaultImplementerPool != "" && !pools[s.DefaultImplementerPool] {
		return fmt.Errorf("host settings default implementer pool %q does not exist", s.DefaultImplementerPool)
	}
	if s.DefaultReviewerPool != "" && !pools[s.DefaultReviewerPool] {
		return fmt.Errorf("host settings default reviewer pool %q does not exist", s.DefaultReviewerPool)
	}
	return nil
}
