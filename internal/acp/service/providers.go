package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/schema"
)

// currentState returns the current session's state, or nil when the host has
// none.
func (h *Host) currentState() *session.State {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current == nil {
		return nil
	}
	return h.current.state
}

// modelCacheDir is Deps.ModelCacheDir: the directory the TUI used to pass to
// every cache call.
func (h *Host) modelCacheDir() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.deps.ModelCacheDir
}

// client builds the provider client a probe uses. Name, pc and the resolver
// are the caller's; the data directory and the thinking budget margin are the
// runtime's. pc's masked key is restored to the stored key it stands for; a
// mask with nothing behind it drops the key, so the probe runs unkeyed as an
// unconfigured provider's does.
func (h *Host) client(name string, pc config.ProviderConfig) (provider.Provider, error) {
	return h.clientWithSession(name, pc, "")
}

// clientWithSession is client with a conversation identifier threaded into the
// provider. A stateless chat call (AnswerOnce) is still a chat request, and
// OpenCode Zen refuses one without x-opencode-session, so it needs an
// identifier of its own; a probe or listing has no conversation and passes "".
func (h *Host) clientWithSession(name string, pc config.ProviderConfig, sessionID string) (provider.Provider, error) {
	margin := 0
	if st := h.currentState(); st != nil {
		margin = st.ConfigSnapshot().Agent.ThinkingBudgetMargin
	}
	if restored, ok := config.RestoreProviderKey(name, pc, nil, h.stored()...); ok {
		pc = restored
	} else {
		pc.APIKey = ""
	}
	return provider.NewFromConfigWithAuth(name, pc, h.modelCacheDir(), margin, sessionID, h.AuthResolver())
}

// ProviderTemplates lists the provider catalog, sorted by ID, each with every
// field.
func (h *Host) ProviderTemplates() []acpwire.ProviderTemplate {
	templates := provider.All()
	out := make([]acpwire.ProviderTemplate, 0, len(templates))
	for _, tpl := range templates {
		out = append(out, templateWire(tpl))
	}
	return out
}

// ProbeProvider lists the models pc's endpoint reports.
func (h *Host) ProbeProvider(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error) {
	p, err := h.client(name, pc)
	if err != nil {
		return nil, err
	}
	return p.Models(ctx)
}

// CanProbeModel reports whether ProbeModel can tell anything about a model of
// pc.
func (h *Host) CanProbeModel(ctx context.Context, name string, pc config.ProviderConfig) bool {
	p, err := h.client(name, pc)
	if err != nil {
		return false
	}
	_, ok := p.(provider.CapabilityProber)
	return ok
}

// ProbeModel probes one model's capabilities.
func (h *Host) ProbeModel(ctx context.Context, name string, pc config.ProviderConfig, model string) (acpwire.ModelCapabilities, error) {
	p, err := h.client(name, pc)
	if err != nil {
		return acpwire.ModelCapabilities{}, err
	}
	prober, ok := p.(provider.CapabilityProber)
	if !ok {
		return acpwire.ModelCapabilities{}, nil
	}
	return capsWire(prober.ProbeCapabilities(ctx, model)), nil
}

// ListModels returns the cached list for name when the cache holds a fresh one
// for the provider's current config.
func (h *Host) ListModels(ctx context.Context, name string) ([]schema.ModelInfo, bool) {
	dir := h.modelCacheDir()
	if dir == "" {
		return nil, false
	}
	st := h.currentState()
	if st == nil {
		return nil, false
	}
	pc, ok := st.ConfigSnapshot().Providers[name]
	if !ok {
		return nil, false
	}
	return modelcache.Load(dir).Lookup(name, pc, modelcache.DefaultTTL, time.Now())
}

// SaveModels caches models for name, keyed by its current config.
//
// A list carrying a static fallback is not a discovery and is not cached:
// writing it would stamp a guess with the current time, present it to the
// picker as a fresh catalog, and keep it alive across launches even though the
// live fetch that would have replaced it keeps failing.
func (h *Host) SaveModels(ctx context.Context, name string, models []schema.ModelInfo) error {
	dir := h.modelCacheDir()
	if dir == "" || len(models) == 0 || schema.HasFallback(models) {
		return nil
	}
	st := h.currentState()
	if st == nil {
		return nil
	}
	pc, ok := st.ConfigSnapshot().Providers[name]
	if !ok {
		return nil
	}
	c := modelcache.Load(dir)
	c.Providers[name] = modelcache.Entry{
		ConfigHash: modelcache.HashProvider(pc),
		Models:     models,
		FetchedAt:  time.Now(),
	}
	return modelcache.Save(dir, c)
}

// ForgetModels drops the cached list for name.
func (h *Host) ForgetModels(ctx context.Context, name string) error {
	dir := h.modelCacheDir()
	if dir == "" {
		return nil
	}
	c := modelcache.Load(dir)
	if _, ok := c.Providers[name]; !ok {
		return nil
	}
	delete(c.Providers, name)
	return modelcache.Save(dir, c)
}

// RenameModels moves the cached list of from to to.
func (h *Host) RenameModels(ctx context.Context, from, to string) error {
	dir := h.modelCacheDir()
	if dir == "" {
		return nil
	}
	c := modelcache.Load(dir)
	entry, ok := c.Providers[from]
	if !ok {
		return nil
	}
	delete(c.Providers, from)
	c.Providers[to] = entry
	return modelcache.Save(dir, c)
}

// templateWire copies a catalog entry onto the wire.
func templateWire(tpl provider.ProviderTemplate) acpwire.ProviderTemplate {
	return acpwire.ProviderTemplate{
		ID:                tpl.ID,
		Label:             tpl.Label,
		Type:              tpl.Type,
		BaseURL:           tpl.BaseURL,
		Local:             tpl.Local,
		ToolCalling:       tpl.ToolCalling,
		StructuredOutput:  tpl.StructuredOutput,
		TemperatureLocked: tpl.TemperatureLocked,
		Auth:              tpl.Auth,
		KeyEnv:            tpl.KeyEnv,
		KeyHint:           tpl.KeyHint,
		Models:            tpl.Models,
	}
}

// capsWire copies a capability probe's result onto the wire.
func capsWire(caps provider.ModelCapabilities) acpwire.ModelCapabilities {
	return acpwire.ModelCapabilities{
		ToolCalling:   caps.ToolCalling,
		ContextWindow: caps.ContextWindow,
		Reasoning:     caps.Reasoning,
	}
}

// ProviderUsage answers the plan usage each configured provider reports
// (subscription usage design U1–U3, plan 1 decision 6): for every provider, the
// newest of the reading its responses carried and the reading its endpoint
// answered.
//
// A provider with no reader and no response reading is left out, never answered
// with an empty meter. A poll that fails is an error sentence beside the last
// good reading, if there is one. provider names a single provider; empty asks
// about all of them, in name order.
func (h *Host) ProviderUsage(ctx context.Context, provider string) (acpwire.ProviderUsageResult, error) {
	return h.providerUsage(ctx, provider, true)
}

// ProviderUsagePoll is ProviderUsage with poll controlling whether a
// provider's endpoint is asked. poll false answers from the response readings
// alone and never asks a provider's endpoint. It is how a project child
// answers its daemon: the daemon's control agent is the one agent per host
// that polls, so a provider's own limit is spent once rather than once per
// running child (subscription usage plan 2, decision 2).
func (h *Host) ProviderUsagePoll(ctx context.Context, only string, poll bool) (acpwire.ProviderUsageResult, error) {
	return h.providerUsage(ctx, only, poll)
}

// providerUsage is ProviderUsagePoll's body.
func (h *Host) providerUsage(ctx context.Context, only string, poll bool) (acpwire.ProviderUsageResult, error) {
	st := h.currentState()
	if st == nil {
		return acpwire.ProviderUsageResult{}, errors.New("provider usage: the session has no state")
	}
	snapshot := st.ConfigSnapshot()
	providers := snapshot.Providers
	names := make([]string, 0, len(providers))
	if only != "" {
		if _, ok := providers[only]; !ok {
			return acpwire.ProviderUsageResult{}, fmt.Errorf("unknown provider: %s", only)
		}
		names = append(names, only)
	} else {
		for name := range providers {
			names = append(names, name)
		}
		sort.Strings(names)
	}

	out := make([]acpwire.ProviderUsage, 0, len(names))
	for _, name := range names {
		pc := providers[name]
		// The key is the provider's own, restored from the stored config the
		// way every other host call restores it, and it never enters an answer.
		if restored, ok := config.RestoreProviderKey(name, pc, nil, h.stored()...); ok {
			pc = restored
		} else {
			pc.APIKey = ""
		}

		entry := acpwire.ProviderUsage{Provider: name}
		var newest *schema.UsageReading
		if reading, ok := h.usageStore.Latest(name); ok {
			newest = &reading
		}
		if poll && provider.PollsUsage(pc) {
			polled, err := h.usagePoll.Poll(ctx, name, pc)
			if err != nil {
				entry.Error = err.Error()
			}
			if polled != nil && (newest == nil || polled.ObservedAt.After(newest.ObservedAt)) {
				newest = polled
			}
		}
		if newest == nil {
			// Nothing to show: no reader, or a reader that has not reported
			// yet. A failure is still worth saying, so it is the one entry a
			// provider with no reading may have.
			if entry.Error != "" {
				out = append(out, entry)
			}
			continue
		}
		entry.Plan = newest.Plan
		entry.ObservedAt = newest.ObservedAt.UTC().Format(time.RFC3339)
		entry.Source = newest.Source
		entry.Windows = usageWindowsWire(newest.Windows)
		entry.Balances = usageBalancesWire(newest.Balances)
		out = append(out, entry)
	}
	if poll && only == "" && h.agentUsage != nil {
		out = append(out, h.agentUsage.read(ctx, snapshot)...)
	}
	return acpwire.ProviderUsageResult{Providers: out}, nil
}

// usageWindowsWire mirrors a reading's windows onto the wire, with resets as
// RFC 3339.
func usageWindowsWire(in []schema.UsageWindow) []acpwire.UsageWindow {
	if len(in) == 0 {
		return nil
	}
	out := make([]acpwire.UsageWindow, 0, len(in))
	for _, w := range in {
		window := acpwire.UsageWindow{Label: w.Label, Used: w.Used}
		if w.ResetsAt != nil {
			window.ResetAt = w.ResetsAt.UTC().Format(time.RFC3339)
		}
		if w.Limited != nil {
			limited := *w.Limited
			window.Limited = &limited
		}
		out = append(out, window)
	}
	return out
}

// usageBalancesWire mirrors a reading's balances onto the wire.
func usageBalancesWire(in []schema.UsageBalance) []acpwire.UsageBalance {
	if len(in) == 0 {
		return nil
	}
	out := make([]acpwire.UsageBalance, 0, len(in))
	for _, b := range in {
		out = append(out, acpwire.UsageBalance{
			Label:     b.Label,
			Remaining: b.Remaining,
			Allowance: b.Allowance,
			Currency:  b.Currency,
		})
	}
	return out
}
