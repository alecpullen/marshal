package bridge

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The factory plans around a provider's plan (subscription usage design U6,
// plan 4).
//
// A subscription provider sells a plan rather than tokens: a window of a few
// hours, a week, a month. A provider near the end of a window refuses the turns
// sent to it, and every item running on it fails at once — the night described
// at the top of factory_provider_limits.go cost eight of fourteen lanes. So the
// factory reads the plan before it spends a turn on it:
//
//   - a limit a turn actually hit pauses the provider until the window the
//     reading names resets, instead of until a guessed backoff runs out
//     (decision 1);
//   - a window at or above the host's threshold holds the next worker turn
//     before it is sent, so the turn is not spent on a refusal, and the item
//     holds no lane while it waits (decisions 2 and 3);
//   - a turn already running is never stopped by a reading (decision 4), and a
//     provider with no reading — or a stale one — is treated exactly as it was
//     before this design (decision 5).

const (
	// factoryProviderFullWindow is the used fraction of a window at or above
	// which a pause ends at the window's own reset rather than at a guessed
	// backoff (decision 1). It is not the host's threshold: a limit a turn hit
	// is proof the window is full, so the pause needs only the design's own "at
	// or near full", and a host that turned the threshold hold off still gets
	// its pauses right.
	factoryProviderFullWindow = 0.95

	// factoryProviderLimitPercentDefault is the threshold a host that never set
	// one runs (decision 3): a window within five points of full holds the next
	// turn.
	factoryProviderLimitPercentDefault = 95

	// factoryProviderLimitMinPercent and factoryProviderLimitMaxPercent bound
	// the host's threshold. 100 turns the hold off (decision 3).
	factoryProviderLimitMinPercent = 50
	factoryProviderLimitMaxPercent = 100
)

// factoryPoolRouteModel is the model part of a pool route's canonical
// "<provider>/<model>" reference.
func factoryPoolRouteModel(route FactoryProviderPoolRoute) string {
	_, model, ok := parseBridgeModelRef(strings.TrimSpace(route.Model))
	if !ok {
		return ""
	}
	return model
}

// factoryModelUsageGroup is the quota group a model belongs to: a model whose
// id starts with claude- or gpt- uses Claude and GPT's windows, any other uses
// Gemini's.
func factoryModelUsageGroup(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.HasPrefix(lower, "claude-") || strings.HasPrefix(lower, "gpt-") {
		return "claude"
	}
	return "gemini"
}

// factoryWindowIsClaudeAndGPT reports whether a usage window's label is one of
// Antigravity's Claude and GPT windows.
func factoryWindowIsClaudeAndGPT(label string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(label)), ", claude and gpt")
}

// factoryUsageHasGroupWindows reports whether a reading carries Antigravity's
// separate Claude and GPT windows.
func factoryUsageHasGroupWindows(usage contract.ProviderUsage) bool {
	for _, w := range usage.Windows {
		if factoryWindowIsClaudeAndGPT(w.Label) {
			return true
		}
	}
	return false
}

// factoryUsageIsGrouped reports whether a reading's windows belong to
// Antigravity's quota groups: it carries Claude and GPT windows, or names an
// Antigravity provider at all (whose plain windows are Gemini's).
func factoryUsageIsGrouped(usage contract.ProviderUsage) bool {
	if factoryUsageHasGroupWindows(usage) {
		return true
	}
	base, _, _ := factoryAgentProviderParts(usage.Provider)
	return factoryAntigravityAgent(strings.TrimPrefix(base, factoryPoolAgentPrefix))
}

// factoryUsageForModel reads a usage reading as it applies to one model: a
// Claude and GPT window counts only for those models, and the plain windows
// only for the others. A reading without group windows, or a check that names
// no model, is judged as it was.
func factoryUsageForModel(usage contract.ProviderUsage, model string) contract.ProviderUsage {
	if model == "" || !factoryUsageIsGrouped(usage) {
		return usage
	}
	wantClaude := factoryModelUsageGroup(model) == "claude"
	out := usage
	out.Windows = make([]contract.UsageWindow, 0, len(usage.Windows))
	for _, w := range usage.Windows {
		if factoryWindowIsClaudeAndGPT(w.Label) == wantClaude {
			out.Windows = append(out.Windows, w)
		}
	}
	return out
}

// factoryAntigravityAgent reports whether the agent name is Antigravity, or
// one of its accounts.
func factoryAntigravityAgent(agent string) bool {
	return agent == "antigravity" || strings.HasPrefix(agent, "antigravity@")
}

// factoryAgentGroupPauseName is the pause name that holds every model of one
// quota group of an Antigravity agent, or "" for any other agent.
func factoryAgentGroupPauseName(agent, model string) string {
	if !factoryAntigravityAgent(agent) || model == "" {
		return ""
	}
	return factoryAgentProvider(agent, "") + "#" + factoryModelUsageGroup(model)
}

// factoryAgentProviderParts splits an agent provider name that also names a
// model ("agent:antigravity/claude-sonnet-4") into the agent's own provider
// name and the model.
func factoryAgentProviderParts(provider string) (base, model string, ok bool) {
	if !strings.HasPrefix(provider, factoryPoolAgentPrefix) {
		return provider, "", false
	}
	name, model, found := strings.Cut(strings.TrimPrefix(provider, factoryPoolAgentPrefix), "/")
	if !found || name == "" || model == "" {
		return provider, "", false
	}
	return factoryPoolAgentPrefix + name, model, true
}

// factoryAntigravityGroupPauseFor is the group pause name to mirror when
// provider names one of Antigravity's models, or "" otherwise.
func factoryAntigravityGroupPauseFor(provider string) string {
	base, model, ok := factoryAgentProviderParts(provider)
	if !ok || !strings.HasPrefix(base, factoryPoolAgentPrefix) {
		return ""
	}
	return factoryAgentGroupPauseName(strings.TrimPrefix(base, factoryPoolAgentPrefix), model)
}

// factoryProviderCapacityKey is the key one route's observed capacity and
// reservations are stored under: its provider profile, and for Antigravity's
// provider also the quota group the model belongs to.
func factoryProviderCapacityKey(provider, model string) string {
	if provider == "" || !factoryAntigravityAgent(strings.TrimPrefix(provider, factoryPoolAgentPrefix)) {
		return provider
	}
	return provider + "\x00" + factoryModelUsageGroup(model)
}

// factoryPoolRouteCapacityKey is the key a route's observed capacity is stored
// under: its provider profile, and for Antigravity's routes also the quota
// group the model belongs to.
func factoryPoolRouteCapacityKey(route FactoryProviderPoolRoute) string {
	return factoryProviderCapacityKey(factoryPoolRouteProfile(route), factoryPoolRouteModel(route))
}

// factoryProviderTurnSteps are the steps a provider's plan can hold back: the
// two a worker runs a model turn for, and the two that start the worker whose
// turn it will be. A step that spends no provider — a publish, a merge, a park
// — is never held by a reading, however full the plan is.
var factoryProviderTurnSteps = map[string]bool{
	"implement": true,
	"describe":  true,
	"review":    true,
	"spawn":     true,
	"resume":    true,
}

// factoryPlanUsage is what the factory needs of this host's plan-usage holder
// (planusage.go, plan 2): one provider's newest reading and whether it is fresh
// enough to act on, every reading this host holds, and an ask for new ones.
//
// It is a seam of functions rather than the holder itself because the controller
// is built before the fleet that owns the holder wires it, and because a test
// states a host's plan with no agent behind it. Every field may be nil, and a
// nil field is a host with no reader: the factory then plans exactly as it did
// before this design (decision 5).
type factoryPlanUsage struct {
	// reading answers one provider's newest reading and whether it is fresh.
	reading func(provider string) (contract.ProviderUsage, bool)
	// list answers every reading this host holds. Each reading carries the time
	// it was observed, and an old one is not acted on. It never asks the
	// agents for a new one: a health read is not a reason to spend a
	// provider's quota.
	list func() contract.ProviderUsageAnswer
	// refresh asks the host's agents for new readings. The holder rations the
	// ask to one a minute per host (planusage.go, plan 2 decision 3), so a
	// caller needs no memory of its own.
	refresh func(ctx context.Context)
	// day answers how a provider's plan is spread over its days for one model
	// ("" for the whole provider).
	day func(provider, model string) (contract.ProviderDay, bool)
}

// SetPlanUsage installs the plan-usage seam: this host's holder, which answers
// what its agents reported and asks them for more. It is called once, when the
// fleet wires its controller, and a controller built without it plans exactly
// as it did before this design.
func (c *FactoryController) SetPlanUsage(usage factoryPlanUsage) {
	c.planUsageMu.Lock()
	defer c.planUsageMu.Unlock()
	c.planUsage = usage
}

// planUsageSeam reads the seam under its own lock. It is never the controller's
// main lock: a hold is asked for from inside paths that already hold that one.
func (c *FactoryController) planUsageSeam() factoryPlanUsage {
	if c == nil {
		return factoryPlanUsage{}
	}
	c.planUsageMu.Lock()
	defer c.planUsageMu.Unlock()
	return c.planUsage
}

// factoryProviderLimitPercent is the host's threshold: the used percentage of a
// plan window at or above which the factory starts no worker turn on that
// provider (decision 3). A host that never set one runs the default, and 100
// turns the hold off.
func (c *FactoryController) factoryProviderLimitPercent() int {
	return factoryProviderLimitPercentFor(c.factoryHostSettings())
}

// factoryProviderLimitPercentFor is the host's threshold from the settings it
// already read: a host that never set one runs the default, and 100 turns the
// hold off.
func factoryProviderLimitPercentFor(settings FactoryHostSettings) int {
	percent := settings.ProviderLimitPercent
	if percent == 0 {
		percent = factoryProviderLimitPercentDefault
	}
	if percent < factoryProviderLimitMinPercent {
		percent = factoryProviderLimitMinPercent
	}
	if percent > factoryProviderLimitMaxPercent {
		percent = factoryProviderLimitMaxPercent
	}
	return percent
}

// providerShareUsed reports whether today's share is used for an ordinary
// factory turn. It is the one rule the hold and the status answer share.
func providerShareUsed(day contract.ProviderDay) bool {
	return !day.Ignored && day.DaysLeft > 1 && day.Today >= day.Room-0.0005
}

// factoryProviderHold is why a provider keeps the item's next worker turn from
// starting, as the queue and the status report it.
type factoryProviderHold struct {
	// provider is the model provider's name, as the agent's configuration has it.
	provider string
	// step is the kind of the step that waits: the prepared turn's own, or the
	// step the item would derive next.
	step string
	// until is when the window that is full resets, or zero when the reading
	// named no reset.
	until time.Time
	// window is the plan's own label for the window that is full, e.g. "5
	// hours" or "week".
	window string
	// used is that window's used fraction, 0 to 1.
	used float64
	// share is why today's share of the window keeps the turn from starting.
	share bool
}

// factoryHostSettings reads the host's settings, or the zero value when they
// cannot be read.
func (c *FactoryController) factoryHostSettings() FactoryHostSettings {
	if c == nil || c.store == nil {
		return FactoryHostSettings{}
	}
	settings, _, err := c.store.HostSettings()
	if err != nil {
		return FactoryHostSettings{}
	}
	return settings
}

// itemTier answers the tier of the item's turns when it is asked. Reading the
// effective priority walks every item, so it is done only when the share is
// used.
func (c *FactoryController) itemTier(i FactoryItem) func() string {
	return func() string {
		var items []FactoryItem
		if c != nil && c.store != nil {
			items = c.store.List()
		}
		return factoryPoolTier(i, items)
	}
}

// providerStop is why no new turn may start on provider now: a window of a
// fresh reading at the host's limit, or today's share, used. The limit comes
// first. tier is asked only when the share is used, because it reads every
// item.
func (c *FactoryController) providerStop(settings FactoryHostSettings, provider, model string, tier func() string, now time.Time) (factoryProviderHold, bool) {
	seam := c.planUsageSeam()
	percent := factoryProviderLimitPercentFor(settings)
	if percent < factoryProviderLimitMaxPercent && seam.reading != nil {
		if usage, fresh := seam.reading(provider); fresh {
			usage = factoryUsageForModel(usage, model)
			if hold, ok := factoryProviderWindow(usage, provider, float64(percent)/100, now); ok {
				return hold, true
			}
		}
	}
	budget, ok := settings.ProviderBudgets[provider]
	if !ok || !budget.DailyShare || seam.day == nil {
		return factoryProviderHold{}, false
	}
	day, ok := seam.day(provider, model)
	if !ok || !providerShareUsed(day) {
		return factoryProviderHold{}, false
	}
	if tier != nil && tier() == contract.FactoryPriorityUrgent && !settings.UrgentKeepsShare {
		return factoryProviderHold{}, false
	}
	return factoryProviderHold{
		provider: provider,
		window:   day.Window,
		until:    day.Until,
		used:     day.Today,
		share:    true,
	}, true
}

// factoryProviderStepKind is the pooled turn kind a step of kind runs on: a
// review is the reviewer's, an implement or describe is the implementer's, and
// a spawn or resume is the turn of the worker it starts, read from the step's
// own role (falling back to factoryStepRole when the caller gave none).
func factoryProviderStepKind(kind, role string) string {
	switch kind {
	case "review", "implement":
		return kind
	case "describe":
		return "implement"
	case "spawn", "resume":
		if role == "" {
			role = factoryStepRole(kind)
		}
		if role == "reviewer" {
			return "review"
		}
		return "implement"
	}
	return ""
}

// providerHeld reports whether the item's step of kind and role is held because
// the provider it would run on reports a plan window at or above the host's
// threshold (decisions 2, 3 and 5). The role is the step's own — a spawn or
// resume of a reviewer draws from the reviewer's pool, never the one the last
// effect happened to use. It answers false for every step that spends no
// provider, for an item whose next move is not the factory's, and for a
// provider with no reader, no reading or a stale one.
func (c *FactoryController) providerHeld(i FactoryItem, kind, role string) (factoryProviderHold, bool) {
	if c == nil || !factoryProviderTurnSteps[kind] {
		return factoryProviderHold{}, false
	}
	if !factoryOwnsState(i.State) || i.State == "stopping" || i.Decision != nil {
		return factoryProviderHold{}, false
	}
	seam := c.planUsageSeam()
	if seam.reading == nil && seam.day == nil {
		return factoryProviderHold{}, false
	}
	stepRole := role
	if stepRole == "" {
		stepRole = factoryStepRole(kind)
	}
	if stepRole == "" {
		return factoryProviderHold{}, false
	}
	now := c.now()
	settings := c.factoryHostSettings()
	if routes := c.factoryWaitRoutes(i, factoryProviderStepKind(kind, stepRole)); len(routes) > 0 {
		return c.poolProviderHeld(i, routes, kind, settings, now)
	}
	provider := factoryRouteProvider(i, stepRole)
	if provider == "" {
		return factoryProviderHold{}, false
	}
	hold, ok := c.providerStop(settings, provider, factoryRouteModel(i, stepRole), c.itemTier(i), now)
	if !ok {
		return factoryProviderHold{}, false
	}
	hold.step = kind
	return hold, true
}

// poolProviderHeld holds a pooled implementer step only when every route of its
// approved pool is unavailable — at its plan threshold or paused — so an open
// overflow route lets the turn start rather than waiting on a full primary.
func (c *FactoryController) poolProviderHeld(i FactoryItem, routes []FactoryProviderPoolRoute, kind string, settings FactoryHostSettings, now time.Time) (factoryProviderHold, bool) {
	paused := map[string]bool{}
	c.obsMu.Lock()
	for _, route := range routes {
		profile := factoryPoolRouteProfile(route)
		if profile == "" {
			continue
		}
		if _, held := c.poolRoutePausedLocked(route, now); held {
			paused[factoryPoolRouteCapacityKey(route)] = true
		}
	}
	c.obsMu.Unlock()
	tier := c.itemTier(i)
	var best factoryProviderHold
	found := false
	for _, route := range routes {
		profile := factoryPoolRouteProfile(route)
		if profile == "" {
			continue
		}
		if paused[factoryPoolRouteCapacityKey(route)] {
			continue
		}
		hold, stopped := c.providerStop(settings, profile, factoryPoolRouteModel(route), tier, now)
		if !stopped {
			return factoryProviderHold{}, false
		}
		if !found || (!hold.until.IsZero() && (best.until.IsZero() || hold.until.Before(best.until))) {
			best, found = hold, true
		}
	}
	if !found {
		return factoryProviderHold{}, false
	}
	best.step = kind
	return best, true
}

// factoryProviderWindow answers the window of a fresh reading that is at or
// above threshold, and when the last of the full windows resets: a plan that is
// full in two places comes back when the later of them does. A window whose
// reset has already passed no longer holds anything — the plan has begun again,
// and the reading is the one from before it did (decision 2's "reconsidered
// when the reset passes").
func factoryProviderWindow(usage contract.ProviderUsage, provider string, threshold float64, now time.Time) (factoryProviderHold, bool) {
	hold := factoryProviderHold{provider: provider}
	full := false
	for _, w := range usage.Windows {
		if w.Used < threshold {
			continue
		}
		reset, _ := time.Parse(time.RFC3339, w.ResetAt)
		if !reset.IsZero() && !reset.After(now) {
			continue
		}
		if !full || w.Used > hold.used {
			hold.window, hold.used = w.Label, w.Used
		}
		if reset.After(hold.until) {
			hold.until = reset
		}
		full = true
	}
	return hold, full
}

// factoryNextWorkerTurn is the step the item would run next and the worker role
// it runs as, or "" when the item's next step spends no provider. It is what the
// queue and the status report a hold for: a prepared step's own kind, the spawn
// an item that has not started asks for, else the step the item's journal
// continues into.
func (c *FactoryController) factoryNextWorkerTurn(i FactoryItem) (string, string) {
	kind, role := "", ""
	switch e := factoryLastEffect(i); {
	case e != nil && e.Status == "prepared":
		kind, role = e.Kind, e.WorkerRole
		if !factoryProviderTurnSteps[kind] && e.Kind == "park" && factoryProviderTurnSteps[e.ResumeTo] {
			// A prepared park spends no provider itself; the turn it hands the
			// item to does. Its role is the destination step's, never the
			// parked worker's: a reviewer park hands off to the implementer's
			// repair, not to a reviewer turn, and an implementer park after a
			// publish hands off to the reviewer's spawn.
			kind, role = e.ResumeTo, ""
			if kind == "spawn" || kind == "resume" {
				// A spawn or a resume names no role of its own, and a park is
				// prepared with the ResumeTo its derivation gave on the journal
				// before it: derive that step again from the same journal to
				// read the role, as the destination's step would.
				role = c.factoryParkResumeRole(i, kind)
			}
		}
	case !factoryLaneStarted(i):
		// An item that has not started asks for a spawn first, whatever
		// bookkeeping steps (a recorded stack, a seed) it still owes: the spawn
		// is the step that takes the lane and starts the worker whose turn it
		// will be (factory_lanes.go).
		kind, role = "spawn", "implementer"
	default:
		if next := factoryResumeEffect(i, c.now()); next != nil {
			kind, role = next.Kind, next.WorkerRole
		}
	}
	if !factoryProviderTurnSteps[kind] {
		return "", ""
	}
	if role == "" {
		role = factoryStepRole(kind)
	}
	return kind, role
}

// factoryParkResumeRole is the worker role of the step a prepared park hands
// the item to, for a destination of kind that names no role of its own (a
// spawn, a resume). The park recorded its ResumeTo from the derivation on the
// journal before it was prepared, so the role is read from that same
// derivation: without it an implementer park after a publish, which hands off
// to the reviewer's spawn, would be read as the implementer's turn.
func (c *FactoryController) factoryParkResumeRole(i FactoryItem, kind string) string {
	if len(i.Effects) > 0 {
		prior := factoryCopy(i)
		prior.Effects = prior.Effects[:len(prior.Effects)-1]
		if next := factoryResumeEffect(prior, c.now()); next != nil && next.Kind == kind {
			return next.WorkerRole
		}
	}
	return factoryStepRole(kind)
}

// providerLimitWait reports whether the item's next worker turn waits on a
// provider at or above the host's threshold, and which provider, step and reset
// it waits for. It is what the queue says the item waits on and what the status
// reports as its hold.
//
// The cheap refusals come first. Deriving the step the item continues into is
// work of its own, so it is only done for a host that has a reader and has not
// turned the hold off — which is every host before this design, and every host
// after it that never configured a subscription.
func (c *FactoryController) providerLimitWait(i FactoryItem) (factoryProviderHold, bool) {
	if !c.planHoldPossible() {
		return factoryProviderHold{}, false
	}
	kind, role := c.factoryNextWorkerTurn(i)
	if kind == "" {
		return factoryProviderHold{}, false
	}
	return c.providerHeld(i, kind, role)
}

// planHoldPossible reports whether a plan reading could hold any turn on this
// host at all: it has a reader, and the host has not turned the hold off.
func (c *FactoryController) planHoldPossible() bool {
	if c == nil {
		return false
	}
	seam := c.planUsageSeam()
	if c.factoryProviderLimitPercent() < factoryProviderLimitMaxPercent && seam.reading != nil {
		return true
	}
	if seam.day == nil {
		return false
	}
	for _, budget := range c.factoryHostSettings().ProviderBudgets {
		if budget.DailyShare {
			return true
		}
	}
	return false
}

// providerResetWait is when a pause the provider's own plan explains ends: one
// minute after the latest reset among the windows a fresh reading reports at or
// above full (decision 1). It answers false when there is no reader, no fresh
// reading, no window that full, or no reset in the future — and the pause then
// keeps its guessed backoff.
func (c *FactoryController) providerResetWait(provider string, now time.Time) (time.Time, bool) {
	seam := c.planUsageSeam()
	if seam.reading == nil {
		return time.Time{}, false
	}
	base, model, split := factoryAgentProviderParts(provider)
	usage, fresh := seam.reading(base)
	if !fresh {
		return time.Time{}, false
	}
	if split {
		usage = factoryUsageForModel(usage, model)
	}
	hold, ok := factoryProviderWindow(usage, provider, factoryProviderFullWindow, now)
	if !ok || hold.until.IsZero() {
		return time.Time{}, false
	}
	// A minute past the reset, not at it: the provider's own clock and this
	// host's are not the same one, and a turn sent at the exact reset is the
	// turn that is refused.
	return hold.until.Add(time.Minute), true
}

// providerHolds are the providers a fresh reading holds the factory off, the
// one resetting last first, as health reports them (decision 7).
func (c *FactoryController) providerHolds() []FactoryProviderHold {
	seam := c.planUsageSeam()
	if c == nil || seam.list == nil {
		return nil
	}
	settings := c.factoryHostSettings()
	now := c.now()
	tier := func() string { return contract.FactoryPriorityNormal }
	var out []FactoryProviderHold
	for _, usage := range seam.list().Providers {
		if usage.Provider == "" {
			continue
		}
		hold, ok := c.providerStop(settings, usage.Provider, "", tier, now)
		if !ok {
			continue
		}
		reason := factoryProviderHoldReason(hold)
		if hold.share {
			reason = fmt.Sprintf("today's share of its %s is used", hold.window)
		}
		out = append(out, FactoryProviderHold{
			Provider: hold.provider,
			Reason:   reason,
			Until:    hold.until,
		})
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].Until.Equal(out[b].Until) {
			return out[a].Until.After(out[b].Until)
		}
		return out[a].Provider < out[b].Provider
	})
	return out
}

// factoryProviderHoldReason is a hold in words: which window of the plan is
// full, and by how much.
func factoryProviderHoldReason(hold factoryProviderHold) string {
	percent := int(hold.used*100 + 0.5)
	if hold.window == "" {
		return fmt.Sprintf("a plan window is %d%% used", percent)
	}
	return fmt.Sprintf("its %s window is %d%% used", hold.window, percent)
}

// askPlanUsage keeps a running turn's provider reading fresh: while the factory
// has a worker turn running, it asks the holder for a new reading each minute, so
// a hold sees the window climb rather than acting on the reading from before the
// turn (decision 6).
//
// It is asked for whenever a turn runs, not only for a provider already known to
// have a reader: a provider's first reading can only arrive from an ask, and the
// agents answer for whichever of their providers has a reader (plan 2 decision
// 2). The holder rations the asks to one a minute per host, so the goroutine a
// busy pass starts returns at once while one asks.
func (c *FactoryController) askPlanUsage(ctx context.Context, items []FactoryItem) {
	seam := c.planUsageSeam()
	if seam.refresh == nil {
		return
	}
	for _, i := range items {
		if !factoryOwnsState(i.State) || i.State == "stopping" {
			continue
		}
		e := factoryLastEffect(i)
		if e == nil || (e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review") || (e.Status != "dispatched" && e.Status != "uncertain") {
			continue
		}
		go seam.refresh(ctx)
		return
	}
}
