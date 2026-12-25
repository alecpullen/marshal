package bridge

import (
	"encoding/json"
	"strings"
)

// factoryProviderOpenTo reports whether a provider with budget takes work by
// approved: it names nobody, by is ActorOwner, or by is a person it names.
func factoryProviderOpenTo(budget FactoryProviderBudget, by *Actor) bool {
	if len(budget.People) == 0 {
		return true
	}
	if by != nil && by.Kind == ActorOwner {
		return true
	}
	if by == nil || by.Kind != ActorPerson || by.Name == "" {
		return false
	}
	for _, login := range budget.People {
		if strings.EqualFold(by.Name, login) {
			return true
		}
	}
	return false
}

// factoryCheckRoutePeople refuses a configuration whose pinned model routes name
// a provider that does not take by's work. A route that names an agent, or a
// pool, is not its concern.
func (a *factoryAPI) factoryCheckRoutePeople(c FactoryConfig, by *Actor) error {
	if by != nil && by.Kind == ActorOwner {
		return nil
	}
	if a == nil || a.store == nil {
		return nil
	}
	settings, _, err := a.store.HostSettings()
	if err != nil {
		return nil
	}
	for _, spec := range []struct {
		field  string
		route  json.RawMessage
		pooled bool
	}{
		{"config.implementerRouting", c.ImplementerRouting, strings.TrimSpace(c.ImplementerPool) != ""},
		{"config.reviewerRouting", c.ReviewerRouting, strings.TrimSpace(c.ReviewerPool) != ""},
		{"config.followUpReviewerRouting", c.FollowUpReviewerRouting, false},
	} {
		if spec.pooled || len(spec.route) == 0 {
			continue
		}
		if _, isAgent := factoryAgentRouteOf(spec.route); isAgent {
			continue
		}
		var read factoryRouteRead
		if json.Unmarshal(spec.route, &read) != nil {
			continue
		}
		model := strings.TrimSpace(read.Model)
		provider, _, ok := parseBridgeModelRef(model)
		if !ok {
			continue
		}
		if !factoryProviderOpenTo(settings.ProviderBudgets[provider], by) {
			return factoryConfigRefusal(spec.field, provider+" is for other people", nil)
		}
	}
	return nil
}

// factoryRouteSelectionConfig is a configuration carrying only the routes a
// selection names, so a route change is checked for the people limit without
// re-checking routes it did not touch.
func factoryRouteSelectionConfig(sel factoryRouteSelection) FactoryConfig {
	var c FactoryConfig
	if sel.hasImplementer {
		c.ImplementerRouting = sel.implementer
	}
	if sel.hasReviewer {
		c.ReviewerRouting = sel.reviewer
	}
	if sel.hasFollowUpReviewer {
		c.FollowUpReviewerRouting = sel.followUpReviewer
	}
	return c
}
