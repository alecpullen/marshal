package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Factory provider pools (factory provider pools design, task 3).
//
// A host defines ordered inference routes in named provider pools, and a draft
// selects one by name; the approval freezes the ordered routes it resolved. At
// each newly admitted implementer turn the controller picks the first route of
// that approved pool whose profile has a reservation free and is not
// temporarily unavailable, records it on the effect in the same append that
// dispatches the turn, and releases it only when the turn settles.
//
// A turn's reservation is derived from the journal rather than counted in
// memory: every unresolved implementer effect with a selected route holds one,
// including its delegated children and continuation, and a restart recovers the
// same reservations from the records the journal holds.
//
// A worker turn whose provider refuses it with HTTP 429 carrying one of the
// capacity error codes the operator configured for its profile is typed
// capacity exhaustion: the route is temporarily unavailable, the turn is sent
// again (on overflow when the turn did nothing), and it is kept apart from the
// timed provider pause an unlisted or missing code still gets.

// factoryApprovedPoolRoutes is the ordered routes the item's latest approval
// froze for a step of kind: the reviewer's for "review", the implementer's for
// "implement", and nil for any other kind or when no pool was selected. An
// approval that pinned its route instead keeps it and freezes nothing here.
func factoryApprovedPoolRoutes(i FactoryItem, kind string) []FactoryProviderPoolRoute {
	if len(i.Approvals) == 0 {
		return nil
	}
	last := i.Approvals[len(i.Approvals)-1]
	switch kind {
	case "review":
		return last.ReviewerPoolRoutes
	case "implement":
		return last.ImplementerPoolRoutes
	}
	return nil
}

// factoryPooledTurn reports whether a step of kind may draw from a pool: an
// implementer's turn or a reviewer's.
func factoryPooledTurn(kind string) bool {
	return kind == "implement" || kind == "review"
}

// factoryItemPoolRoute is the route the item's newest implement or review turn
// drew from its pool, or nil when that turn drew from none: a turn from before
// the item was pinned to a model does not name the route it runs on now. An
// implementer spawn decides only when it drew a pool route of its own: a spawn
// on the Marshal models has none and leaves the newest turn's route standing.
func factoryItemPoolRoute(item FactoryItem) *FactoryProviderPoolRoute {
	for n := len(item.Effects) - 1; n >= 0; n-- {
		e := item.Effects[n]
		if !factoryPooledTurn(e.Kind) && !(e.Kind == "spawn" && e.WorkerRole == "implementer" && e.PoolRoute != nil) {
			continue
		}
		if e.PoolRoute == nil {
			return nil
		}
		route := *e.PoolRoute
		return &route
	}
	return nil
}

// factoryItemPoolReason is the PoolReason of the turn factoryItemPoolRoute
// names, or "" when that turn drew from no pool (background lanes D4).
func factoryItemPoolReason(item FactoryItem) string {
	for n := len(item.Effects) - 1; n >= 0; n-- {
		e := item.Effects[n]
		if !factoryPooledTurn(e.Kind) && !(e.Kind == "spawn" && e.WorkerRole == "implementer" && e.PoolRoute != nil) {
			continue
		}
		if e.PoolRoute == nil {
			return ""
		}
		return e.PoolReason
	}
	return ""
}

// SetProviderSlotProbe installs the seam that reads one provider profile's
// requests now in flight from the shared request-slot lease state: the fleet's
// lease directories, so a health read reports them rather than inferring them
// from turns (factory provider pools design). A controller built without it
// serves no count, so an unreadable count is never shown as zero.
func (c *FactoryController) SetProviderSlotProbe(fn func(provider string, slots int) (int, bool)) {
	factoryLocked(&c.obsMu, func() { c.providerSlotProbe = fn })
}

// SetMarshalTurn installs the seam that names the provider the always-on
// Marshal thread is running a turn on now, or "" when it runs none or its
// provider is not known. It is called under the controller's lock, so it must
// answer from memory.
func (c *FactoryController) SetMarshalTurn(fn func() string) {
	factoryLocked(&c.obsMu, func() { c.marshalTurn = fn })
}

// factoryMarshalTurnProvider calls the Marshal-turn seam once, reading the seam
// under obsMu and calling it with no lock held.
func (c *FactoryController) factoryMarshalTurnProvider() string {
	fn := factoryLockedRead(&c.obsMu, func() func() string { return c.marshalTurn })
	if fn == nil {
		return ""
	}
	return fn()
}

// providerPoolStatus is the host's provider profiles as the factory is using
// them: each profile that is capped, pooled, has implementer turns reserved
// or requests in flight, with its caps, the turns reserved, the requests now
// in flight, and when a temporary capacity wait on its route lifts. A profile
// that is none of these is omitted; none at all is nil.
func (c *FactoryController) providerPoolStatus() []FactoryProviderPoolStatus {
	if c == nil || c.store == nil {
		return nil
	}
	settings, _, err := c.store.HostSettings()
	if err != nil {
		return nil
	}
	reserved := factoryPoolReservedTurns(c.store.List())
	profiles := make([]string, 0, len(settings.ProviderBudgets))
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		profiles = append(profiles, name)
	}
	for name := range settings.ProviderBudgets {
		add(name)
	}
	for _, pool := range settings.ProviderPools {
		for _, route := range pool.Routes {
			add(factoryPoolRouteProfile(route))
		}
	}
	if len(profiles) == 0 {
		return nil
	}
	sort.Strings(profiles)
	probe := factoryLockedRead(&c.obsMu, func() func(string, int) (int, bool) { return c.providerSlotProbe })
	marshalProvider := c.factoryMarshalTurnProvider()
	out := make([]FactoryProviderPoolStatus, 0, len(profiles))
	for _, profile := range profiles {
		budget := settings.ProviderBudgets[profile]
		status := FactoryProviderPoolStatus{
			Provider:       profile,
			Turns:          budget.Turns,
			Reserved:       factoryPoolReservedForProfile(reserved, profile),
			Requests:       budget.Requests,
			FullSpeedTurns: budget.FullSpeedTurns,
			MarshalTurn:    marshalProvider != "" && marshalProvider == profile,
		}
		if probe != nil {
			status.InFlight, status.InFlightKnown = probe(profile, budget.Requests)
		}
		if until, ok := c.providerRouteUnavailable(profile); ok {
			status.RetryAt = until
		}
		out = append(out, status)
	}
	return out
}

// factoryPoolRouteProfile returns the provider profile one pool route names,
// read from its canonical "<provider>/<model>" reference, or "" when the route
// names none.
func factoryPoolRouteProfile(route FactoryProviderPoolRoute) string {
	provider, _, ok := parseBridgeModelRef(strings.TrimSpace(route.Model))
	if !ok {
		return ""
	}
	return provider
}

// factoryPoolReserves reports whether effect e holds a pooled turn's route
// reservation: an implement or review turn with a selected route that is live
// or unresolved. Its delegated children and continuation are turns of the same
// effect, so they hold the reservation until it settles; the reservation is
// released only at confirmed settlement.
func factoryPoolReserves(e FactoryEffect) bool {
	if !factoryPooledTurn(e.Kind) || e.PoolRoute == nil {
		return false
	}
	switch e.Status {
	case "prepared", "dispatched", "uncertain":
		return true
	case "completed":
		// A completed effect keeps its reservation until its outcome is
		// confirmed: an unconfirmed outcome is still the recovery path's to
		// reconcile.
		return e.Outcome == nil || !e.Outcome.Confirmed
	}
	return false
}

// factoryPoolReservedTurns counts, per route capacity key, the pooled turns —
// implementer and reviewer — that currently hold a route reservation across
// every item of the journal. A non-Antigravity route's key is its provider
// profile; an Antigravity route's is its profile and quota group, keeping the
// two quota pools apart.
func factoryPoolReservedTurns(items []FactoryItem) map[string]int {
	out := map[string]int{}
	for _, i := range items {
		for _, e := range i.Effects {
			if !factoryPoolReserves(e) {
				continue
			}
			if key := factoryPoolRouteCapacityKey(*e.PoolRoute); key != "" {
				out[key]++
			}
		}
	}
	return out
}

// factoryPoolReservedForProfile totals the reservations held against every
// quota group of one provider profile.
func factoryPoolReservedForProfile(reserved map[string]int, profile string) int {
	if profile == "" {
		return 0
	}
	n := reserved[profile]
	for key, count := range reserved {
		if strings.HasPrefix(key, profile+"\x00") {
			n += count
		}
	}
	return n
}

// factoryPoolCapacity is what one provider profile has been observed to allow
// at this admission: the host's turn cap for it (zero when uncapped), how many
// of those turns run at full speed, the implementer turns already reserving
// it, and when a temporary capacity limit on it lifts.
type factoryPoolCapacity struct {
	Turns     int
	FullSpeed int
	Reserved  int
	Until     time.Time
	Held      bool
	Share     bool
}

// factorySelectPoolRoute picks the first planned route whose profile has room
// and is not temporarily unavailable. A planned route marked FullSpeed also
// needs a full-speed lane free. extra is true when the chosen route was taken
// beyond the provider's full-speed lanes. It is pure: the caller states the
// planned routes and the capacity it has observed, and nothing here reads the
// journal or the clock.
func factorySelectPoolRoute(planned []factoryPlannedRoute, capacity map[string]factoryPoolCapacity, now time.Time) (route FactoryProviderPoolRoute, extra, ok bool) {
	for _, plan := range planned {
		profile := factoryPoolRouteProfile(plan.Route)
		if profile == "" {
			continue
		}
		c := capacity[factoryPoolRouteCapacityKey(plan.Route)]
		if c.Held || now.Before(c.Until) {
			continue
		}
		// A host edit cannot silently add a destination provider to an
		// approved item: the pool was frozen on the approval, and its routes
		// were validated through the model catalog then.
		if c.Turns > 0 && c.Reserved >= c.Turns {
			continue
		}
		if plan.FullSpeed && c.FullSpeed > 0 && c.Reserved >= c.FullSpeed {
			continue
		}
		return plan.Route, c.FullSpeed > 0 && c.Reserved >= c.FullSpeed, true
	}
	return FactoryProviderPoolRoute{}, false, false
}

// notePoolWant remembers that the item's implementer turn found no route of
// its approved provider pool free. It is the lane want's twin, kept apart from
// it because a live worker holds its lane while the turn waits between rounds.
func (c *FactoryController) notePoolWant(i FactoryItem, kind, role string) {
	now := c.now()
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if c.obs.poolWants == nil {
		c.obs.poolWants = map[string]factoryLaneWant{}
	}
	c.obs.poolWants[i.ID] = factoryLaneWant{state: i.State, at: now, reason: factoryWaitPool, kind: kind, role: role}
}

// clearPoolWant forgets the item's wait for a route of its pool.
func (c *FactoryController) clearPoolWant(id string) {
	factoryLocked(&c.obsMu, func() { delete(c.obs.poolWants, id) })
}

// factoryPoolWantStands reports whether the remembered pool wait still
// describes the item as it is now. c.obsMu is not held.
func (c *FactoryController) factoryPoolWantStands(w factoryLaneWant, i FactoryItem, now time.Time, pauseUntil time.Time) bool {
	if !factoryOwnsState(i.State) || i.Decision != nil || i.State != w.state {
		return false
	}
	last := w.at
	if pauseUntil.After(last) {
		last = pauseUntil
	}
	return now.Before(last.Add(c.factoryLaneWantTTL(i)))
}

// factoryPoolCapacityFor reads the observed capacity of every profile one
// approved pool names: the host's turn cap and the temporary capacity limits
// the controller holds, with the reservations derived from the journal.
func (c *FactoryController) factoryPoolCapacityFor(routes []FactoryProviderPoolRoute, items []FactoryItem, settings FactoryHostSettings, tier func() string, now time.Time) map[string]factoryPoolCapacity {
	reserved := factoryPoolReservedTurns(items)
	// The Marshal thread's own turn takes one lane of the provider it runs on
	// (priority routing R7), so its provider is read once before obsMu is taken.
	marshalProvider := c.factoryMarshalTurnProvider()
	out := map[string]factoryPoolCapacity{}
	routeOf := map[string]FactoryProviderPoolRoute{}
	factoryLocked(&c.obsMu, func() {
		for _, route := range routes {
			profile := factoryPoolRouteProfile(route)
			if profile == "" {
				continue
			}
			key := factoryPoolRouteCapacityKey(route)
			if _, ok := out[key]; ok {
				continue
			}
			routeOf[key] = route
			budget := settings.ProviderBudgets[profile]
			fullSpeed := budget.FullSpeedTurns
			if fullSpeed == 0 {
				fullSpeed = budget.Turns
			}
			reservedTurns := factoryPoolReservedForProfile(reserved, profile)
			if marshalProvider != "" && marshalProvider == profile {
				reservedTurns++
			}
			cap := factoryPoolCapacity{Turns: budget.Turns, FullSpeed: fullSpeed, Reserved: reservedTurns}
			if until, ok := c.obs.routeCapacityUntil[profile]; ok {
				cap.Until = until
			}
			if until, held := c.poolRoutePausedLocked(route, now); held && until.After(cap.Until) {
				cap.Until = until
			}
			out[key] = cap
		}
	})
	for key, cap := range out {
		route := routeOf[key]
		profile := factoryPoolRouteProfile(route)
		hold, ok := c.providerStop(settings, profile, factoryPoolRouteModel(route), tier, now)
		if !ok {
			continue
		}
		cap.Held = true
		cap.Share = hold.share
		if !hold.until.IsZero() && hold.until.After(cap.Until) {
			cap.Until = hold.until
		}
		out[key] = cap
	}
	return out
}

// factoryHostProviderBudgets reads the host's provider budgets from the
// journal, or nil when the settings cannot be read.
func (c *FactoryController) factoryHostProviderBudgets() map[string]FactoryProviderBudget {
	if c == nil || c.store == nil {
		return nil
	}
	settings, _, err := c.store.HostSettings()
	if err != nil {
		return nil
	}
	return settings.ProviderBudgets
}

// The wait after a profile refuses a turn with a configured capacity code
// when the provider names no time: long enough that a burst of turns does not
// hammer the saturated route, short enough that the next planned turn finds it
// eligible again.
const (
	factoryProviderCapacityWait = 30 * time.Second
	factoryProviderCapacityMin  = 5 * time.Second
	factoryProviderCapacityMax  = 5 * time.Minute
	// factoryEventProviderCapacity is the history kind a worker turn the
	// provider's capacity limit ended is journalled under.
	factoryEventProviderCapacity = "provider_capacity"
)

// FactoryProviderCapacityError is a worker turn a provider profile refused
// with one of the capacity error codes the operator configured for it. It is
// the provider's temporary concurrency saturation, kept distinct from the
// timed provider pause a rate, usage or quota limit sets: the route is
// temporarily unavailable, not the provider.
type FactoryProviderCapacityError struct {
	// Provider is the provider the turn failed against.
	Provider string
	// Code is the exact machine-readable code the 429 body carried.
	Code string
	// RetryAfter is the wait the provider named, or zero when it named none.
	RetryAfter time.Duration
	// Progressed reports whether the turn did anything before the refusal:
	// a completed tool action or visible model output. A refusal before any
	// of that is settled by sending the turn again on another route; one
	// after it reuses the park and resume the provider pause uses.
	Progressed bool
	// Cause is the error the turn answered with.
	Cause error
}

func (e *FactoryProviderCapacityError) Error() string {
	return fmt.Sprintf("provider %q refused the worker turn with capacity code %q: %v", e.Provider, e.Code, e.Cause)
}

func (e *FactoryProviderCapacityError) Unwrap() error { return e.Cause }

// isFactoryProviderCapacity reports whether err is a worker turn a provider
// profile's capacity limit ended, which a worker adapter returns as it is.
func isFactoryProviderCapacity(err error) bool {
	var capacity *FactoryProviderCapacityError
	return errors.As(err, &capacity)
}

// factoryProviderCapacityOf classifies a worker turn's error as temporary
// capacity exhaustion of one provider profile: the agent's own answer (code
// -32000), HTTP 429, and a body carrying one of the exact machine-readable
// codes the operator configured for the profile. An unlisted or missing code
// is not capacity, and stays on the existing rate-limit policy.
func factoryProviderCapacityOf(err error, budgets map[string]FactoryProviderBudget) *FactoryProviderCapacityError {
	if err == nil || len(budgets) == 0 {
		return nil
	}
	var capacity *FactoryProviderCapacityError
	if errors.As(err, &capacity) {
		return capacity
	}
	var rpc *rpcError
	if !errors.As(err, &rpc) || rpc.Code != -32000 {
		return nil
	}
	m := factoryProviderTurnFailure.FindStringSubmatch(rpc.Message)
	if m == nil {
		return nil
	}
	status, perr := strconv.Atoi(m[2])
	if perr != nil || status != http.StatusTooManyRequests {
		return nil
	}
	provider := m[1]
	budget, ok := budgets[provider]
	if !ok || len(budget.CapacityErrorCodes) == 0 {
		return nil
	}
	for _, code := range budget.CapacityErrorCodes {
		if factoryProviderBodyHasCode(m[3], code) {
			return &FactoryProviderCapacityError{Provider: provider, Code: code, RetryAfter: factoryProviderRetryAfterIn(m[3]), Cause: err}
		}
	}
	return nil
}

// factoryProviderBodyHasCode reports whether a provider's 429 body carries
// the exact machine-readable error code given: a JSON body's string value
// equal to the code, or a body that is not JSON whose whole trimmed text is
// the code. A phrase that merely mentions the code in a sentence is not one.
func factoryProviderBodyHasCode(body, code string) bool {
	if code == "" {
		return false
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return false
	}
	if trimmed == code {
		return true
	}
	var decoded any
	if json.Unmarshal([]byte(trimmed), &decoded) != nil {
		return false
	}
	return factoryJSONHasString(decoded, code)
}

// factoryJSONHasString reports whether a decoded JSON value holds exactly the
// string given, at any depth.
func factoryJSONHasString(v any, want string) bool {
	switch t := v.(type) {
	case string:
		return t == want
	case []any:
		for _, x := range t {
			if factoryJSONHasString(x, want) {
				return true
			}
		}
	case map[string]any:
		for _, x := range t {
			if factoryJSONHasString(x, want) {
				return true
			}
		}
	}
	return false
}

// factoryProviderCapacityWaitFor is the wait a capacity refusal holds for: the
// time the provider named, held to the floor and the cap, or the default when
// it named none.
func factoryProviderCapacityWaitFor(retryAfter time.Duration) time.Duration {
	if retryAfter <= 0 {
		return factoryProviderCapacityWait
	}
	return min(max(retryAfter, factoryProviderCapacityMin), factoryProviderCapacityMax)
}

// coolProviderRoute marks one provider profile's route temporarily
// unavailable until the wait lifts, and returns when that is. A later refusal
// while the route is already unavailable does not lengthen the wait; only a
// refusal after it lifted starts a new one.
func (c *FactoryController) coolProviderRoute(profile string, retryAfter time.Duration) time.Time {
	now := c.now()
	until := now.Add(factoryProviderCapacityWaitFor(retryAfter))
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if c.obs.routeCapacityUntil == nil {
		c.obs.routeCapacityUntil = map[string]time.Time{}
	}
	if held, ok := c.obs.routeCapacityUntil[profile]; ok && now.Before(held) {
		return held
	}
	c.obs.routeCapacityUntil[profile] = until
	return until
}

// providerRouteUnavailable reports whether one provider profile's route is
// temporarily unavailable now, and until when.
func (c *FactoryController) providerRouteUnavailable(profile string) (time.Time, bool) {
	now := c.now()
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	until, ok := c.obs.routeCapacityUntil[profile]
	if !ok {
		return time.Time{}, false
	}
	if now.Before(until) {
		return until, true
	}
	delete(c.obs.routeCapacityUntil, profile)
	return time.Time{}, false
}

// settleProviderCapacity records a worker turn a provider profile refused with
// its capacity code. The route is temporarily unavailable; the provider is not
// paused, and nothing is asked of a person.
//
// A refusal before the turn did anything (a full plan, a saturated route at
// admission) is settled by sending the turn again, so the effect goes back to
// prepared and the next admission skips the saturated route for overflow. A
// refusal after the turn progressed reuses the provider pause's park and
// resume, keeping the item, round, worktree and session; where that proof
// fails, the existing recovery handling stands instead of replaying a prompt
// that may have done tool work.
//
// The caller holds c.mu.
func (c *FactoryController) settleProviderCapacity(item FactoryItem, e FactoryEffect, capacity *FactoryProviderCapacityError) error {
	until := c.coolProviderRoute(capacity.Provider, capacity.RetryAfter)
	now := c.now()
	msg := fmt.Sprintf("provider %q refused the %s turn with capacity code %q, so the factory holds that route until %s and sends the turn again then: %s",
		capacity.Provider, e.Kind, capacity.Code, until.UTC().Format(time.RFC3339), capacity.Cause.Error())
	_, err := c.internalUpdate(item, "provider_capacity", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		if d := last.Delegated; d != nil && d.State == factoryDelegatedDispatched {
			next := *d
			next.State = factoryDelegatedPrepared
			last.Delegated = &next
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderCapacity, EffectID: e.ID, Message: msg})
			return nil
		}
		if dst.State == "stopping" {
			last.Status = "completed"
			last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderCapacity, EffectID: e.ID, Message: msg})
			return nil
		}
		if !capacity.Progressed {
			// Nothing ran: the turn is sent again as it was, and the selected
			// route is released so the next admission skips the saturated
			// route for overflow.
			last.Status = "prepared"
			last.PoolRoute = nil
			last.PoolReason = ""
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderCapacity, EffectID: e.ID, Message: msg})
			return nil
		}
		stopped := *last
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderCapacity, EffectID: e.ID, Message: msg})
		if !factorySettleParkedTurn(dst, stopped, msg, now, true) {
			// The park and resume cannot prove the same step: preserve the
			// existing recovery handling rather than guess or replay a prompt
			// that may have done tool work.
			dst.Effects[len(dst.Effects)-1].Status = "uncertain"
			dst.Effects[len(dst.Effects)-1].PoolRoute = nil
			dst.Effects[len(dst.Effects)-1].PoolReason = ""
			factoryDecision(dst, "recovery", msg, now)
		}
		return nil
	})
	if err == nil {
		c.Wake()
	}
	return err
}
