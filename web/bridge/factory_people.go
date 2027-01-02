package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"marshal/web/bridge/contract"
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
func (a *factoryAPI) factoryCheckRoutePeople(ctx context.Context, c FactoryConfig, by *Actor) error {
	if by != nil && by.Kind == ActorOwner {
		return nil
	}
	if a == nil || a.store == nil {
		return nil
	}
	settings, _, err := a.store.HostSettings()
	if err != nil {
		return fmt.Errorf("%w: host provider budgets unavailable", ErrFactoryUnavailable)
	}
	var (
		modelConfig factoryModelConfig
		loaded      bool
		agents      map[string]contract.ExternalAgent
		agentsRead  bool
	)
	readAgents := func() (map[string]contract.ExternalAgent, error) {
		if agentsRead {
			return agents, nil
		}
		agentsRead = true
		if a.fleet == nil {
			return nil, nil
		}
		raw, err := a.fleet.controlCall(ctx, "config/external_agents", map[string]any{"root": c.ProjectRoot}, false)
		if err != nil {
			return nil, err
		}
		var answer contract.ExternalAgents
		if err := json.Unmarshal(raw, &answer); err != nil {
			return nil, fmt.Errorf("bridge: decode the external agents answer: %w", err)
		}
		agents = answer.Agents
		return agents, nil
	}
	// The backup route escalation moves the implementer to runs without a new
	// approval, so the approver answers for it here.
	var fallback json.RawMessage
	if c.Escalation != nil {
		fallback = factoryUnsetRoute(c.Escalation.ImplementerFallback)
	}
	for _, spec := range []struct {
		role string
		// override is the key a preset-era route resolves its override under,
		// the worker role: the follow-up reviewer's is "reviewer" too.
		override string
		field    string
		route    json.RawMessage
		pooled   bool
	}{
		{"implementer", "implementer", "config.implementerRouting", c.ImplementerRouting, strings.TrimSpace(c.ImplementerPool) != ""},
		{"reviewer", "reviewer", "config.reviewerRouting", c.ReviewerRouting, strings.TrimSpace(c.ReviewerPool) != ""},
		{"follow-up reviewer", "reviewer", "config.followUpReviewerRouting", c.FollowUpReviewerRouting, false},
		{"fallback implementer", "implementer", "config.escalation.implementerFallback", fallback, false},
	} {
		if spec.pooled || len(spec.route) == 0 {
			continue
		}
		if agent, isAgent := factoryAgentRouteOf(spec.route); isAgent {
			listed, err := readAgents()
			if err != nil {
				return err
			}
			if refusal := factoryAgentOwnerRefusal(listed, agent.Agent, by); refusal != nil {
				return refusal
			}
			continue
		}
		var read factoryRouteRead
		if json.Unmarshal(spec.route, &read) != nil {
			continue
		}
		model := strings.TrimSpace(read.Model)
		if model == "" {
			if strings.TrimSpace(read.Profile) == "" {
				continue
			}
			// The preset-era route: it resolves to its worker role's override,
			// else the configuration's default model, which is what runs.
			if model = strings.TrimSpace(read.Overrides[spec.override]); model == "" {
				if !loaded {
					modelConfig, err = a.factoryModelConfigFor(ctx)
					if err != nil {
						return err
					}
					loaded = true
				}
				model = strings.TrimSpace(modelConfig.Models.Default)
			}
			if model == "" {
				return factoryConfigRefusal(spec.field, "explicit "+spec.role+" model required", nil)
			}
		}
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

// factoryAgentRouteWithAgent returns route with only its "agent" field set to
// agent; its options and any other field stay as they were.
func factoryAgentRouteWithAgent(route json.RawMessage, agent string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(route, &fields); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(agent)
	if err != nil {
		return nil, err
	}
	fields["agent"] = encoded
	return json.Marshal(fields)
}

// factoryApproverConfig answers c with each external agent route moved to the
// approver's account of that agent, and whether anything moved. It answers c
// itself when the project does not ask for it or by is ActorOwner.
func (a *factoryAPI) factoryApproverConfig(ctx context.Context, c FactoryConfig, by *Actor) (FactoryConfig, bool, error) {
	if a == nil || a.fleet == nil || a.fleet.ws == nil {
		return c, false, nil
	}
	if a.fleet.ws.ProjectSettingsFor(c.ProjectRoot).AgentAccount != contract.AgentAccountApprover {
		return c, false, nil
	}
	if by != nil && by.Kind == ActorOwner {
		return c, false, nil
	}
	out := factoryCloneConfig(c)
	routes := []struct {
		field string
		route *json.RawMessage
	}{
		{"config.implementerRouting", &out.ImplementerRouting},
		{"config.reviewerRouting", &out.ReviewerRouting},
		{"config.followUpReviewerRouting", &out.FollowUpReviewerRouting},
	}
	needAccounts := false
	for _, spec := range routes {
		if _, ok := factoryAgentRouteOf(*spec.route); ok {
			needAccounts = true
			break
		}
	}
	if !needAccounts {
		return c, false, nil
	}
	raw, err := a.fleet.controlCall(ctx, "config/external_agents", map[string]any{"root": c.ProjectRoot}, false)
	if err != nil {
		return FactoryConfig{}, false, err
	}
	var answer contract.ExternalAgents
	if err := json.Unmarshal(raw, &answer); err != nil {
		return FactoryConfig{}, false, fmt.Errorf("bridge: decode the external agents answer: %w", err)
	}
	moved := false
	for _, spec := range routes {
		parsed, ok := factoryAgentRouteOf(*spec.route)
		if !ok {
			continue
		}
		agentName, _, _ := strings.Cut(parsed.Agent, "@")
		title := agentName
		if entry, ok := answer.Agents[agentName]; ok && entry.Title != "" {
			title = entry.Title
		}
		if by == nil || by.Kind != ActorPerson || by.Name == "" {
			return FactoryConfig{}, false, factoryConfigRefusal(spec.field,
				fmt.Sprintf("this project uses the approver's own %s, and Marshal cannot tell who is approving", title), nil)
		}
		chosen := ""
		if strings.Contains(parsed.Agent, "@") {
			if entry, ok := answer.Agents[parsed.Agent]; ok && samePerson(by, entry.Person) {
				chosen = parsed.Agent
			}
		}
		if chosen == "" {
			if entry, ok := answer.Agents[agentName]; ok && samePerson(by, entry.Person) {
				chosen = agentName
			}
		}
		if chosen == "" {
			prefix := agentName + "@"
			var names []string
			for name := range answer.Agents {
				if strings.HasPrefix(name, prefix) {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				if samePerson(by, answer.Agents[name].Person) {
					chosen = name
					break
				}
			}
		}
		if chosen == "" {
			return FactoryConfig{}, false, factoryConfigRefusal(spec.field,
				fmt.Sprintf("this project uses the approver's own %s, and %s has none here", title, by.Name), nil)
		}
		if chosen == parsed.Agent {
			continue
		}
		updated, err := factoryAgentRouteWithAgent(*spec.route, chosen)
		if err != nil {
			return FactoryConfig{}, false, err
		}
		*spec.route = updated
		moved = true
	}
	if !moved {
		return c, false, nil
	}
	return out, true, nil
}
