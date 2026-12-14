package bridge

import (
	"reflect"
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
)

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
// item is in once the evidence is journalled.
func (c *FactoryController) noteLaneWant(i, next FactoryItem) {
	c.noteStepWant(i, next, factoryWaitLane)
}

// noteStepWant remembers that the item's derivation reached a step the gate
// refused, and why. A disk refusal is remembered the same way a lane one is:
// the queue reads the same want and says which reason the gate gave.
func (c *FactoryController) noteStepWant(i, next FactoryItem, reason string) {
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
	c.obs.laneWants[i.ID] = factoryLaneWant{state: state, at: now, reason: reason}
}

// clearLaneWant forgets the item's want.
func (c *FactoryController) clearLaneWant(id string) {
	c.obsMu.Lock()
	delete(c.obs.laneWants, id)
	c.obsMu.Unlock()
}

// notePartnerWait remembers that the item's derivation reached a lane step
// that a not-alongside partner's lane refused. It is the lane want's twin, kept
// apart from it because it is no claim on a lane: an item whose partner holds
// one could not use a free lane, and it must not hold one back from anyone
// (factoryLaneWaitersAhead). It is memory, not journal, and stands exactly as a
// lane want does: until the item's state moves, it is asked a question, takes a
// lane, or does not renew it in time.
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
	c.obsMu.Lock()
	delete(c.obs.partnerWaits, id)
	c.obsMu.Unlock()
}

// factoryPartnerWaited reports whether the item is known to be waiting for a
// not-alongside partner to give back its lane: a derivation was refused for it
// and nothing has made that untrue since.
func (c *FactoryController) factoryPartnerWaited(i FactoryItem) bool {
	if c == nil {
		return false
	}
	c.obsMu.Lock()
	w, ok := c.obs.partnerWaits[i.ID]
	pause := c.obs.pauseUntil
	c.obsMu.Unlock()
	return ok && c.factoryLaneWantStands(w, i, c.now(), pause)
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
	if c == nil {
		return ""
	}
	c.obsMu.Lock()
	w, ok := c.obs.laneWants[i.ID]
	pause := c.obs.pauseUntil
	c.obsMu.Unlock()
	if !ok || !c.factoryLaneWantStands(w, i, c.now(), pause) {
		return ""
	}
	switch w.reason {
	case factoryWaitDisk, factoryWaitSlot:
		return w.reason
	}
	return factoryWaitLane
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
	if c == nil || c.store == nil {
		return 0 < c.factoryLanesNow()
	}
	items := c.store.List()
	var self *FactoryItem
	held := 0
	for n := range items {
		if items[n].ID == itemID {
			self = &items[n]
			continue
		}
		if factoryHoldsLane(items[n]) {
			held++
		}
	}
	free := c.factoryLanesNow() - held
	if free <= 0 {
		return false
	}
	if self == nil || factoryHoldsLane(*self) {
		return true
	}
	return free > c.factoryLaneWaitersAhead(*self, items)
}

// factoryLaneWaitersAhead counts the items that hold no lane, are known to be
// waiting for one, and have priority over self — by the same comparator the
// scheduler visits items in, so a lane gate and a visit order can never
// disagree about who is next.
//
// An item whose not-alongside partner holds a lane could not use a free lane, so
// it does not hold one back. So does a fresh queued item that gained an unmet
// need after it recorded its want: it will be refused by the needs gate on its
// next pass, and it must not hold a lane back until its want expires.
func (c *FactoryController) factoryLaneWaitersAhead(self FactoryItem, items []FactoryItem) int {
	c.obsMu.Lock()
	wants := make(map[string]factoryLaneWant, len(c.obs.laneWants))
	for id, w := range c.obs.laneWants {
		wants[id] = w
	}
	pause := c.obs.pauseUntil
	c.obsMu.Unlock()
	if len(wants) == 0 {
		return 0
	}
	eff := factoryEffectivePriorities(items)
	view := func(id string) (FactoryItem, bool) {
		for _, item := range items {
			if item.ID == id {
				return item, true
			}
		}
		return FactoryItem{}, false
	}
	now := c.now()
	ahead := 0
	for _, other := range items {
		w, ok := wants[other.ID]
		if !ok || other.ID == self.ID || !c.factoryLaneWantStands(w, other, now, pause) || !factoryLaneBefore(other, self, eff) {
			continue
		}
		if other.State == "queued" && len(other.Needs) > 0 {
			if met, _, _ := factoryNeedsMet(view, other); !met {
				continue
			}
		}
		blocked := false
		for _, partner := range items {
			if partner.ID != other.ID && factoryNotAlongsidePartner(other, partner) && factoryHoldsLane(partner) {
				blocked = true
				break
			}
		}
		if !blocked {
			ahead++
		}
	}
	return ahead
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
// times they were read at.
func factoryCISameInSubstance(a, b FactoryCI) bool {
	a, b = factoryCopy(a), factoryCopy(b)
	for _, c := range []*FactoryCI{&a, &b} {
		c.ObservedAt = time.Time{}
		for n := range c.Checks {
			c.Checks[n].ObservedAt = time.Time{}
		}
	}
	return reflect.DeepEqual(a, b)
}
