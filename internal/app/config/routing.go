package config

import (
	"marshal/internal/llm/routing"
)

// RoutingConfig converts the Config into a routing.Config for the static
// router. It maps agent role configurations to context budgets and copies the
// flat model slots, the sparse override table, the custom agents, and the
// provider base URLs the locality answer is derived from.
//
// A session that named its own model has that model in SessionRouting.Model;
// it replaces [models] default for the session's turns, while the fast and
// reviewer slots keep serving background work.
func (c Config) RoutingConfig() routing.Config {
	contextBudgets := make(map[routing.AgentRole]routing.ContextBudget, len(c.Agents))
	for role, agentCfg := range c.Agents {
		contextBudgets[role] = agentCfg.Context
	}
	providerBaseURLs := make(map[string]string, len(c.Providers))
	for name, p := range c.Providers {
		providerBaseURLs[name] = p.BaseURL
	}
	defaultModel := c.Models.Default
	if c.SessionRouting.Model != "" {
		defaultModel = c.SessionRouting.Model
	}
	return routing.Config{
		RemoteAllowed:    c.Privacy.RemoteProvidersAllowed,
		CustomAgents:     c.CustomAgents,
		ContextBudgets:   contextBudgets,
		ProviderBaseURLs: providerBaseURLs,
		DefaultModel:     defaultModel,
		FastModel:        c.Models.Fast,
		ReviewerModel:    c.Models.Reviewer,
		MarshalModel:     c.Models.Marshal,
		ThreadModel:      c.Models.Thread,
		EmbeddingModel:   c.Indexing.EmbeddingModel,
		SessionThinking:  c.SessionRouting.Thinking,
		Overrides:        c.Models.Overrides,
	}
}
