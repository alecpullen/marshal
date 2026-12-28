package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// The plan usage a host's providers report (subscription usage design U4, plan
// 2). A subscription sells a plan rather than tokens: a five-hour window, a
// week, a monthly allowance. The bridge is the one place on a host that asks
// for it, because it is the only place that can see every agent.

const (
	// planUsageInterval is how long the holdings stand before the bridge asks
	// its agents again. A provider's own endpoint is rationed, so the daemon
	// asks it no more than once a minute per host, whoever asks (decision 3).
	planUsageInterval = time.Minute
	// planUsageFresh is how old a reading may be and still count as fresh to
	// the factory (decision 5). A stale reading is shown as stale, never
	// hidden, and the factory behaves as it did before this design.
	planUsageFresh = 10 * time.Minute
	// planUsageControl names the control agent in a reading's provenance: it is
	// the one agent per host that polls a provider's endpoint.
	planUsageControl = "control"
)

// heldPlanUsage is one provider's newest reading on this host, the agent that
// reported it, and when it was observed.
type heldPlanUsage struct {
	usage    contract.ProviderUsage // AgeSeconds is computed when it is read
	observed time.Time
	// agent is which agent reported this reading, so a failed ask marks the
	// readings that agent supplied and no others (decision 4).
	agent string
}

// planUsageHolder keeps the newest plan-usage reading per provider that this
// host's agents have reported (decision 1). Newest is by observed time, so two
// agents that answer out of order cannot move a provider's usage backwards. The
// zero value is ready to use.
type planUsageHolder struct {
	mu       sync.Mutex
	readings map[string]heldPlanUsage // by provider name
	// askedAt is when the agents were last asked, and asking is true while one
	// caller's ask is in flight. Together they hold every caller — the route
	// and, in plan 4, the factory — to one ask a minute per host.
	askedAt time.Time
	asking  bool
}

// beginAsk reports whether this caller may ask the agents now, and records the
// ask when it may. An ask already in flight is not repeated: the second caller
// reads the holdings and lets the first answer.
func (h *planUsageHolder) beginAsk(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.asking {
		return false
	}
	if !h.askedAt.IsZero() && now.Sub(h.askedAt) < planUsageInterval {
		return false
	}
	h.asking = true
	h.askedAt = now
	return true
}

// endAsk closes an ask beginAsk opened.
func (h *planUsageHolder) endAsk() {
	h.mu.Lock()
	h.asking = false
	h.mu.Unlock()
}

// record merges one agent's answer into the holdings. A reading wins when it
// was observed later than the one held, so the newest reading per provider wins
// whichever agent reported it (decisions 1 and 2).
func (h *planUsageHolder) record(agent string, answer contract.ProviderUsageAnswer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readings == nil {
		h.readings = make(map[string]heldPlanUsage, len(answer.Providers))
	}
	for _, entry := range answer.Providers {
		if entry.Provider == "" {
			continue
		}
		// An entry with no observed time is a failure with no reading behind
		// it. It is recorded against a reading this host already holds, and a
		// provider with no reading at all stays absent (decision 4).
		if entry.ObservedAt == "" {
			if held, ok := h.readings[entry.Provider]; ok && entry.Error != "" {
				held.usage.Error = entry.Error
				h.readings[entry.Provider] = held
			}
			continue
		}
		observed, err := time.Parse(time.RFC3339, entry.ObservedAt)
		if err != nil {
			continue
		}
		if held, ok := h.readings[entry.Provider]; ok && !observed.After(held.observed) {
			switch {
			case entry.Error != "":
				// An older reading never replaces a newer one, but the
				// attempt's failure is still news about the newest reading
				// held (decision 4).
				held.usage.Error = entry.Error
				h.readings[entry.Provider] = held
			case held.agent == agent && observed.Equal(held.observed):
				// The agent that supplied this reading has answered cleanly
				// with the same reading. A response reader on an idle child
				// does not advance until the next response arrives, so this is
				// the ordinary way a transient failure stops being news: the
				// newest attempt succeeded, and decision 4 asks for the error
				// only when it did not.
				held.usage.Error = ""
				h.readings[entry.Provider] = held
			}
			continue
		}
		h.readings[entry.Provider] = heldPlanUsage{usage: entry, observed: observed, agent: agent}
	}
}

// fail records a failed ask from one agent against the readings that agent
// supplied: the last good reading is kept, and the error is reported beside it
// (decision 4).
func (h *planUsageHolder) fail(agent string, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for name, held := range h.readings {
		if held.agent != agent {
			continue
		}
		held.usage.Error = err.Error()
		h.readings[name] = held
	}
}

// list answers the holdings, in provider-name order.
func (h *planUsageHolder) list(now time.Time) contract.ProviderUsageAnswer {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := make([]string, 0, len(h.readings))
	for name := range h.readings {
		names = append(names, name)
	}
	sort.Strings(names)
	out := contract.ProviderUsageAnswer{Providers: make([]contract.ProviderUsage, 0, len(names))}
	for _, name := range names {
		out.Providers = append(out.Providers, h.readings[name].usage)
	}
	return out
}

// reading answers one provider's newest reading and whether it is fresh enough
// for the factory to act on (decision 5).
func (h *planUsageHolder) reading(provider string, now time.Time) (contract.ProviderUsage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	held, ok := h.readings[provider]
	if !ok {
		return contract.ProviderUsage{}, false
	}
	return held.usage, now.Sub(held.observed) < planUsageFresh
}

// bridgeInitializeParams is what the bridge declares in initialize on every
// child it starts: the daemon capability, which is what lets a host's agent
// answer config/provider_usage to the bridge that relays it (subscription
// usage design U4, plan 2 decision 2). It is not the marshal capability — the
// bridge is a plain ACP client for every other method, and declaring marshal
// would move its prompts, closes, watches and error sentences.
func bridgeInitializeParams() map[string]any {
	return map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"daemon": true,
		},
	}
}

// RefreshPlanUsage asks this host's agents for their plan usage, unless one was
// asked inside the minute (decision 3). It is what the route calls, and what
// the factory calls while it has turns running on a provider (plan 4).
//
// A failed ask leaves the last good reading in place with the error beside it:
// the caller keeps whatever it had.
func (f *Fleet) RefreshPlanUsage(ctx context.Context) {
	if !f.planUsage.beginAsk(f.now()) {
		return
	}
	defer f.planUsage.endAsk()
	f.askPlanUsage(ctx, planUsageControl, func(ctx context.Context) (json.RawMessage, error) {
		// The control agent polls: it is the one agent per host that asks a
		// provider's endpoint (decision 2).
		return f.controlCall(ctx, "config/provider_usage", nil, true)
	})
	for _, target := range f.planUsageChildren() {
		target := target
		f.askPlanUsage(ctx, target.root, func(ctx context.Context) (json.RawMessage, error) {
			// A project child answers from the readings its own sessions'
			// responses carried and never polls, so a provider's limit is
			// spent once per host rather than once per running child.
			raw, err := target.child.Request(ctx, "config/provider_usage", map[string]any{
				"sessionId": target.sessionID,
				"noPoll":    true,
			})
			if isMethodNotFound(err) {
				// A child that does not answer the method has nothing to
				// report, exactly as the control agent does not (see
				// controlRequest), rather than a failure to report against
				// whatever it supplied earlier.
				return nil, ErrUnsupported{Feature: featureOf("config/provider_usage")}
			}
			return raw, err
		})
	}
}

// askPlanUsage asks one agent and merges its answer, or records its failure
// against the readings it supplied.
func (f *Fleet) askPlanUsage(ctx context.Context, agent string, ask func(context.Context) (json.RawMessage, error)) {
	raw, err := ask(ctx)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			// An agent that does not answer the method has no reading to
			// report, which is not a failure to report either.
			return
		}
		if errors.Is(err, context.Canceled) {
			// The caller hung up — a Studio tab closed, a factory item moved
			// on — so the ask never got its answer. That is not news about
			// the provider, and recording it would leave "context canceled"
			// beside readings that are still good.
			return
		}
		f.planUsage.fail(agent, err)
		return
	}
	var answer contract.ProviderUsageAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		f.planUsage.fail(agent, fmt.Errorf("decode config/provider_usage: %w", err))
		return
	}
	f.planUsage.record(agent, answer)
	f.observePlanDays()
}

// observePlanDays records the newest reading the holder keeps for each provider
// in the daily-share ledger. The holder resolves answers that arrive out of
// order, newest wins; observing the raw answer would let a child's older figure
// move the ledger backwards and lift a used day's hold.
func (f *Fleet) observePlanDays() {
	if f.planDays == nil {
		return
	}
	now := f.now()
	for _, entry := range f.planUsage.list(now).Providers {
		f.planDays.observe(entry, now)
	}
}

// planUsageChild is one running project child and a session to ask it through.
type planUsageChild struct {
	root      string
	child     *Child
	sessionID string
}

// planUsageChildren lists the running project children, sorted by root so the
// ask order is stable. A stopped child is not called (task 2): it has no
// sessions whose responses could have carried a reading.
func (f *Fleet) planUsageChildren() []planUsageChild {
	f.projMu.Lock()
	children := make([]*projectChild, 0, len(f.projects))
	for _, pc := range f.projects {
		children = append(children, pc)
	}
	f.projMu.Unlock()

	out := make([]planUsageChild, 0, len(children))
	for _, pc := range children {
		pc.mu.Lock()
		child, reg := pc.child, pc.reg
		pc.mu.Unlock()
		if child == nil || reg == nil {
			continue
		}
		sessionID, ok := firstSession(reg.Sessions())
		if !ok {
			// A child with no session has no response reading to answer with.
			continue
		}
		out = append(out, planUsageChild{root: pc.root, child: child, sessionID: sessionID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].root < out[j].root })
	return out
}

// firstSession names one of the sessions a child tracks, in a stable order.
func firstSession(sessions map[string]sessionInfo) (string, bool) {
	if len(sessions) == 0 {
		return "", false
	}
	ids := make([]string, 0, len(sessions))
	for id := range sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids[0], true
}

// PlanUsage answers what this host's agents have reported, asking them first
// when the holdings are older than a minute (decision 4). It is GET
// /api/models/usage's whole answer.
func (f *Fleet) PlanUsage(ctx context.Context) contract.ProviderUsageAnswer {
	f.RefreshPlanUsage(ctx)
	return f.planUsage.list(f.now())
}

// PlanUsageReading answers one provider's newest reading and whether it is
// fresh — under ten minutes old — for the factory to plan around (decision 5).
func (f *Fleet) PlanUsageReading(provider string) (contract.ProviderUsage, bool) {
	return f.planUsage.reading(provider, f.now())
}
