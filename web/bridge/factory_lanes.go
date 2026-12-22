package bridge

import (
	"reflect"
	"sort"
	"time"
)

// Lane priority (spec §3.1).
//
// The factory runs a fixed number of lanes, and a spawn or a resume needs one.
// Two kinds of item ask for one:
//
//   - A started item: one that already has a worker, a round, a pull request,
//     or has left the queued state (see factoryLaneStarted). It is waiting for
//     its checks or its reviewer, and it only asks when its forge observation
//     comes round, which can be minutes apart.
//   - A queued item starting fresh. It needs no forge read to derive its first
//     spawn, so it asks on every pass.
//
// First come, first served would hand every freed lane to a queued item,
// because it is always the one asking, and the work already in flight would
// never be reviewed or merged. A lane is therefore taken only when no item of
// higher priority is waiting for one: started items before queued items that
// would start fresh, and within each group by queue rank (factoryRankLess).
//
// An item that is not derived on a pass is still known to be waiting. The
// scheduler remembers the want when a derivation reached a lane effect and no
// lane was free (noteLaneWant); the want is nothing the journal holds, so it
// can never count as a lane, and it is forgotten as soon as it stops being
// true: the item gets a lane, derives something else, changes state, is asked
// a question, stops being owned, or the want is not renewed within its time
// limit. A want that is not renewed cannot hold a lane back for ever.

// factoryLaneWantMin is the shortest time a remembered want stands without
// being renewed. A want lasts four of the item's poll intervals when that is
// longer, so an item observed on a slow cadence is not forgotten between two
// reads.
const factoryLaneWantMin = 5 * time.Minute

// factoryLaneWant is one item's remembered wait for a lane.
type factoryLaneWant struct {
	// state is the item's state when the want was made. A want is about the
	// step that state leads to, so it stops standing when the state moves.
	state string
	// at is when the item last found no lane for the step.
	at time.Time
	// reason is why the step did not run: factoryWaitLane when every lane is
	// held, factoryWaitDisk when the host has less free space than its disk
	// floor. A want is one wait either way, so the queue reads the same
	// remembered step and reports the reason the gate gave.
	reason string
	// kind and role name the step the gate refused: the effect kind that needs
	// the lane (spawn or resume) and the worker role it runs on. The queue's
	// claim order names each item's step from it, so the bridge says what the
	// item would run rather than a client deriving it (factory queue page
	// design D1).
	kind string
	role string
}

// factoryLaneStep names a lane step in the words a client maps: the effect
// kind and the worker role it runs on, e.g. spawn_implementer or
// resume_reviewer. A step that names no kind is empty.
func factoryLaneStep(kind, role string) string {
	switch {
	case kind == "":
		return ""
	case role == "":
		return kind
	default:
		return kind + "_" + role
	}
}

// The reasons a gated step did not run, as the queue reports them.
const (
	factoryWaitLane = "lane"
	factoryWaitDisk = "disk"
	// factoryWaitSlot is a step that found no agent slot: the host's lanes were
	// free, but every slot behind them was taken — by this factory's own workers
	// or by agents it did not start. It is not a lane wait, because a freed lane
	// would not let the step run, and it is not the person's: a slot comes free
	// when a worker finishes (factory reliability finding 2).
	factoryWaitSlot = "slot"
	// factoryWaitPool is a turn that found no route of its approved provider
	// pool free: every route was at its turn cap or temporarily unavailable
	// from a capacity limit. It is not the person's question and not a lane or
	// slot wait: a route settling or its wait lifting lets the turn run
	// (factory provider pools design).
	factoryWaitPool = "pool"
)

// factoryPlacedHost is the host an item is placed on, or empty when it is not
// placed yet (multi-host factory design H5, decision 3). A placement names the
// host; before placement, an approval pinned to a host name or the local host
// places the item there, and "any" leaves placement to choose.
func factoryPlacedHost(i FactoryItem) string {
	if i.Placement != nil && i.Placement.Name != "" {
		return i.Placement.Name
	}
	return factoryPinnedHost(i)
}

// factoryLaneHost is the host whose lanes an item holding a lane occupies: its
// placed host, or the local host for an item with no placement and no pin. A
// lane held before placement is counted on the local host by the queue context
// and the placement's free-lane count alike (multi-host factory design H6).
func factoryLaneHost(i FactoryItem) string {
	if host := factoryPlacedHost(i); host != "" {
		return host
	}
	return factoryHostLocal
}

// factoryLaneStarted reports whether the item has already started: it has a
// worker, a round or a pull request of its own, or it is past the queued state.
// A queued item with none of those starts fresh, whatever bookkeeping effects
// (a recorded stack) it has journalled.
func factoryLaneStarted(i FactoryItem) bool {
	return i.State != "queued" || len(i.Workers) > 0 || len(i.Rounds) > 0 || len(i.PRs) > 0
}

// factoryLaneBefore reports whether a has priority over b for a lane: the
// better effective priority first, then a started item before a fresh one, then
// within each group the item the queue reads first (priority design D3).
//
// Priority is the outermost key on purpose. A high or urgent item whose needs
// are met takes a freed lane ahead of a normal or low item that already started
// and is waiting to resume review or CI repair — which is what makes a drop-in
// fix land without pre-empting anything: the started item keeps its lane until
// it finishes its current step, and only the next freed lane is rationed.
// Within one tier, started work still goes first, which is what keeps the work
// already in flight moving.
func factoryLaneBefore(a, b FactoryItem, eff map[string]factoryEffectivePriority) bool {
	if pa, pb := eff[a.ID].weight(), eff[b.ID].weight(); pa != pb {
		return pa < pb // urgent(0) < high(1) < normal(2) < low(3)
	}
	if sa, sb := factoryLaneStarted(a), factoryLaneStarted(b); sa != sb {
		return sa
	}
	return factoryRankLess(a, b)
}

// factoryLaneWantTTL is how long the item's want stands without being renewed.
func (c *FactoryController) factoryLaneWantTTL(i FactoryItem) time.Duration {
	ttl := 4 * c.readyPollInterval(i)
	if ttl < factoryLaneWantMin {
		ttl = factoryLaneWantMin
	}
	return ttl
}

// factoryLaneWantStands reports whether the remembered want still describes the
// item as it is now. c.obsMu is not held.
func (c *FactoryController) factoryLaneWantStands(w factoryLaneWant, i FactoryItem, now time.Time, pauseUntil time.Time) bool {
	if !factoryOwnsState(i.State) || i.Decision != nil || i.State != w.state {
		return false
	}
	if factoryHoldsLane(i) || factoryEffectInFlight(i) {
		return false
	}
	// While the forge is rate limited no item is observed, so none can renew
	// its want: the limit's time does not count against it.
	last := w.at
	if pauseUntil.After(last) {
		last = pauseUntil
	}
	return now.Before(last.Add(c.factoryLaneWantTTL(i)))
}

// noteLaneWant remembers that the item's derivation reached a lane step and
// found no lane free. next is the item as derived, whose state is the one the
// item is in once the evidence is journalled. kind and role name the step the
// gate refused.
func (c *FactoryController) noteLaneWant(i, next FactoryItem, kind, role string) {
	c.noteStepWant(i, next, factoryWaitLane, kind, role)
}

// noteStepWant remembers that the item's derivation reached a step the gate
// refused, and why. A disk refusal is remembered the same way a lane one is:
// the queue reads the same want and says which reason the gate gave.
func (c *FactoryController) noteStepWant(i, next FactoryItem, reason, kind, role string) {
	state := i.State
	if factoryLaneStarted(i) {
		state = next.State
	}
	now := c.now()
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if c.obs.laneWants == nil {
		c.obs.laneWants = map[string]factoryLaneWant{}
	}
	c.obs.laneWants[i.ID] = factoryLaneWant{state: state, at: now, reason: reason, kind: kind, role: role}
}

// clearLaneWant forgets the item's want.
func (c *FactoryController) clearLaneWant(id string) {
	factoryLocked(&c.obsMu, func() { delete(c.obs.laneWants, id) })
}

// notePartnerWait remembers that the item's derivation reached a lane step
// that a not-alongside partner's lane refused. It is the lane want's twin, kept
// apart from it because it is no claim on a lane: an item whose partner holds
// one could not use a free lane, and it must not hold one back from anyone
// (laneWaitersAhead, in factory_queue_context.go). It is memory, not journal,
// and stands exactly as a lane want does: until the item's state moves, it is
// asked a question, takes a lane, or does not renew it in time.
func (c *FactoryController) notePartnerWait(i, next FactoryItem) {
	state := i.State
	if factoryLaneStarted(i) {
		state = next.State
	}
	now := c.now()
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if c.obs.partnerWaits == nil {
		c.obs.partnerWaits = map[string]factoryLaneWant{}
	}
	c.obs.partnerWaits[i.ID] = factoryLaneWant{state: state, at: now}
}

// clearPartnerWait forgets the item's wait for its partner.
func (c *FactoryController) clearPartnerWait(id string) {
	factoryLocked(&c.obsMu, func() { delete(c.obs.partnerWaits, id) })
}

// The helpers below answer one item from a context of its own, for the callers
// that ask about one item. A read that asks about many builds one context and
// calls the (factoryQueueContext) methods instead (fast statuses spec D3).

// factoryPartnerWaited reports whether the item is known to be waiting for a
// not-alongside partner to give back its lane: a derivation was refused for it
// and nothing has made that untrue since.
func (c *FactoryController) factoryPartnerWaited(i FactoryItem) bool {
	return c.newQueueContext().partnerWaited(i)
}

// factoryLaneWanted reports whether the item is known to be waiting for a lane:
// a derivation found none for it and nothing has made that untrue since. A want
// remembered for the disk floor is not a lane wait, so it answers false here
// and true from factoryDiskWanted.
func (c *FactoryController) factoryLaneWanted(i FactoryItem) bool {
	return c.factoryWantReason(i) == factoryWaitLane
}

// factoryDiskWanted reports whether the item is known to be waiting on the
// host's disk floor: a derivation reached a spawn and the host had less free
// space than its floor, and nothing has made that untrue since.
func (c *FactoryController) factoryDiskWanted(i FactoryItem) bool {
	return c.factoryWantReason(i) == factoryWaitDisk
}

// factorySlotWanted reports whether the item is known to be waiting for an agent
// slot: its step needed one, none was free, and nothing has made that untrue
// since. A want is one remembered wait whichever gate refused it, so the queue
// reads the same memory the lane and disk reasons do.
func (c *FactoryController) factorySlotWanted(i FactoryItem) bool {
	return c.factoryWantReason(i) == factoryWaitSlot
}

// factoryWantReason answers why the item's step is remembered as gated, or ""
// when no want stands. A want recorded before the reason existed reads as a
// lane wait, which is what every want was then.
func (c *FactoryController) factoryWantReason(i FactoryItem) string {
	return c.newQueueContext().wantReason(i)
}

// factoryLaneFree reports whether the item may take a lane now: the lanes every
// other item holds leave room for it, and for every item of higher priority
// that is waiting for one too (spec §3.1). The item asking is left out of the
// count, because the spawn or resume it waits to dispatch is what would be
// counted against itself, and an item that already holds a lane through a
// prepared effect is not queued behind anyone.
//
// The count is derived from the journal's items and the scheduler's remembered
// wants every time it is asked; nothing about lanes is journalled.
func (c *FactoryController) factoryLaneFree(itemID string) bool {
	return c.newQueueContext().laneFree(itemID)
}

// factorySameInSubstance reports whether next says nothing the journal's item
// does not already say. A fresh read of the same checks carries new observation
// times and nothing else, and recording it on every pass would write the same
// item for as long as it waits.
func factorySameInSubstance(next, i FactoryItem) bool {
	next = factoryCopy(next)
	for n := range next.Rounds {
		if n >= len(i.Rounds) || next.Rounds[n].CI == nil || i.Rounds[n].CI == nil {
			continue
		}
		if factoryCISameInSubstance(*next.Rounds[n].CI, *i.Rounds[n].CI) {
			next.Rounds[n].CI = i.Rounds[n].CI
		}
	}
	return reflect.DeepEqual(next, i)
}

// factoryCISameInSubstance compares two readings of a head's checks without the
// times they were read at or the order they arrived in.
func factoryCISameInSubstance(a, b FactoryCI) bool {
	a, b = factoryCopy(a), factoryCopy(b)
	for _, c := range []*FactoryCI{&a, &b} {
		c.ObservedAt = time.Time{}
		for n := range c.Checks {
			c.Checks[n].ObservedAt = time.Time{}
		}
		factorySortChecks(c.Checks)
	}
	return reflect.DeepEqual(a, b)
}

// factorySortChecks puts checks in one order, so the same facts from a forge
// that collects them in maps always give the same list (design D1).
func factorySortChecks(checks []FactoryCheck) {
	sort.Slice(checks, func(i, j int) bool {
		a, b := checks[i], checks[j]
		if a.Key.Kind != b.Key.Kind {
			return a.Key.Kind < b.Key.Kind
		}
		if a.Key.Name != b.Key.Name {
			return a.Key.Name < b.Key.Name
		}
		if a.Key.AppID != b.Key.AppID {
			return a.Key.AppID < b.Key.AppID
		}
		return a.ID < b.ID
	})
}
