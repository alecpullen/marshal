package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// laneRig is a factory with one lane, an effects double whose observation every
// item shares, and a clock the test moves.
type laneRig struct {
	t     *testing.T
	s     *FactoryStore
	f     *loopEffects
	c     *FactoryController
	clock *scheduleClock
}

func newLaneRig(t *testing.T, lanes int) *laneRig {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: lanes}, ""); err != nil {
		t.Fatalf("lanes: %v", err)
	}
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	c := NewFactoryController(s, f, clock.now)
	t.Cleanup(func() { _ = c.Quiesce() })
	c.admitAfterRecovery()
	return &laneRig{t: t, s: s, f: f, c: c, clock: clock}
}

// finishedChecks is what the forge says once a head's checks have finished.
func finishedChecks(at time.Time) FactoryObservation {
	return FactoryObservation{BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at}}
}

func (r *laneRig) tick() {
	r.t.Helper()
	if err := r.c.tick(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *laneRig) get(id string) FactoryItem {
	r.t.Helper()
	i, err := r.s.Get(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return i
}

// holder is an item that holds the lane for as long as the test wants it to:
// a live worker and an effect whose outcome is not known.
func (r *laneRig) holder(name string) FactoryItem {
	return scheduleFixture(r.t, r.c, r.s, name, r.clock.advance(time.Minute), scheduleUncertain)
}

// release gives the holder's lane back: it stops, and its worker parks.
func (r *laneRig) release(id string) {
	r.t.Helper()
	cur := r.get(id)
	if _, err := r.s.Update(id, "release", cur.Version, json.RawMessage(`{"release":true}`), func(dst *FactoryItem) error {
		dst.State = "stopped"
		for n := range dst.Workers {
			dst.Workers[n].Parked = true
		}
		for n := range dst.Effects {
			if dst.Effects[n].Status == "uncertain" {
				dst.Effects[n].Status = "completed"
			}
		}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		r.t.Fatal(err)
	}
}

// started is an item whose implementer parked after publishing: when the
// checks of its head finish it needs a lane to spawn its reviewer.
func (r *laneRig) started(name string) FactoryItem {
	return scheduleFixture(r.t, r.c, r.s, name, r.clock.advance(time.Minute), scheduleWaitingOnCI)
}

// unobserved keeps the item's forge read from happening until the clock moves
// a day: the item is not derived on the passes in between.
func (r *laneRig) unobserved(id string) {
	r.c.obsMu.Lock()
	defer r.c.obsMu.Unlock()
	if r.c.obs.failing == nil {
		r.c.obs.failing = map[string]*factoryObserveFailing{}
	}
	r.c.obs.failing[id] = &factoryObserveFailing{since: r.clock.at, count: 1, next: r.clock.at.Add(24 * time.Hour)}
}

func (r *laneRig) observed(id string) {
	r.c.obsMu.Lock()
	defer r.c.obsMu.Unlock()
	delete(r.c.obs.failing, id)
}

func (r *laneRig) reviewerSpawned(id string) bool {
	for _, e := range r.get(id).Effects {
		if e.Kind == "spawn" && e.WorkerRole == "reviewer" {
			return true
		}
	}
	return false
}

func (r *laneRig) holdsLive(id string) bool {
	for _, w := range r.get(id).Workers {
		if !w.Parked {
			return true
		}
	}
	return false
}

// TestFactoryFreedLaneGoesToStartedItemNotQueuedItems is the production
// starvation: the started item's checks have finished and it needs a lane for
// its reviewer, but its forge read is not due on the pass a lane frees, while
// the queued items ask on every pass. The lane must wait for the started item.
func TestFactoryFreedLaneGoesToStartedItemNotQueuedItems(t *testing.T) {
	r := newLaneRig(t, 1)
	// The queued items were approved first, so only priority can put the
	// started item ahead of them.
	q1 := queueItem(t, r.c, r.s, "q1", r.clock.advance(time.Minute))
	q2 := queueItem(t, r.c, r.s, "q2", r.clock.advance(time.Minute))
	h := r.holder("holder")
	s := r.started("started")
	r.f.observation = finishedChecks(r.clock.at)

	r.tick() // everyone asks for the one lane and the holder has it
	for _, id := range []string{q1.ID, q2.ID, s.ID} {
		if r.holdsLive(id) {
			t.Fatalf("%s took a lane the holder had", r.get(id).Title)
		}
	}

	// The lane frees on a pass where the started item is not read again.
	r.release(h.ID)
	r.unobserved(s.ID)
	r.tick()
	r.tick()
	for _, q := range []FactoryItem{q1, q2} {
		if got := r.get(q.ID); len(got.Workers) != 0 || len(got.Effects) != 0 {
			t.Fatalf("%s started on the freed lane while a started item waited for it: %+v", got.Title, got.Effects)
		}
	}

	// The started item's read comes round: it takes the lane.
	r.observed(s.ID)
	r.tick()
	if !r.reviewerSpawned(s.ID) {
		t.Fatalf("started item did not get its reviewer on the freed lane: %+v", r.get(s.ID).Effects)
	}
	r.tick()
	for _, q := range []FactoryItem{q1, q2} {
		if got := r.get(q.ID); len(got.Workers) != 0 {
			t.Fatalf("%s started although the lane went to the started item", got.Title)
		}
	}
}

// TestFactoryLaneGoesToHigherRankedStartedItem: among started items the queue's
// rank decides, even when the better ranked one is not read on this pass.
func TestFactoryLaneGoesToHigherRankedStartedItem(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	top := r.started("top")
	low := r.started("low")
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()

	r.release(h.ID)
	r.unobserved(top.ID)
	r.tick()
	if r.reviewerSpawned(low.ID) {
		t.Fatal("the lower ranked started item took the lane the top one waits for")
	}
	r.observed(top.ID)
	r.tick()
	if !r.reviewerSpawned(top.ID) || r.reviewerSpawned(low.ID) {
		t.Fatalf("top spawned=%v low spawned=%v, want only the top ranked", r.reviewerSpawned(top.ID), r.reviewerSpawned(low.ID))
	}
}

// TestFactoryLaneGoesToHigherRankedQueuedItem: among queued items the rank
// decides too, when the better ranked one is not read on this pass.
func TestFactoryLaneGoesToHigherRankedQueuedItem(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	top := queueItem(t, r.c, r.s, "top", r.clock.advance(time.Minute))
	low := queueItem(t, r.c, r.s, "low", r.clock.advance(time.Minute))
	r.tick() // both ask and wait

	r.release(h.ID)
	r.unobserved(top.ID)
	r.tick()
	if r.holdsLive(low.ID) {
		t.Fatal("the lower ranked queued item started ahead of the top one")
	}
	r.observed(top.ID)
	r.tick()
	if !r.holdsLive(top.ID) || r.holdsLive(low.ID) {
		t.Fatalf("top live=%v low live=%v, want only the top ranked", r.holdsLive(top.ID), r.holdsLive(low.ID))
	}
}

// TestFactoryQueuedItemStartsWhenNoStartedItemWaits: priority is not a hold on
// the queue. A started item that needs no lane (its checks are still running)
// leaves the free lane to a queued item.
func TestFactoryQueuedItemStartsWhenNoStartedItemWaits(t *testing.T) {
	r := newLaneRig(t, 1)
	s := r.started("started")
	q := queueItem(t, r.c, r.s, "q", r.clock.advance(time.Minute))
	// No CI evidence: the started item waits for checks, not for a lane.
	r.tick()
	if !r.holdsLive(q.ID) {
		t.Fatalf("queued item did not start on a free lane: %+v", r.get(q.ID))
	}
	if r.reviewerSpawned(s.ID) {
		t.Fatal("reviewer spawned without finished checks")
	}
}

// TestFactoryLaneWantClearsWhenItStopsBeingTrue: a started item's remembered
// want holds a lane back only while it stands. It does not outlive the item's
// decision, a state change, or the time limit it was given.
func TestFactoryLaneWantClearsWhenItStopsBeingTrue(t *testing.T) {
	setup := func(t *testing.T) (*laneRig, FactoryItem, FactoryItem, FactoryItem) {
		r := newLaneRig(t, 1)
		h := r.holder("holder")
		s := r.started("started")
		q := queueItem(t, r.c, r.s, "q", r.clock.advance(time.Minute))
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()
		if !r.c.factoryLaneWanted(r.get(s.ID)) {
			t.Fatal("the started item's want was not remembered")
		}
		r.release(h.ID)
		r.unobserved(s.ID)
		r.tick()
		if r.holdsLive(q.ID) {
			t.Fatal("queued item started ahead of the started item's want")
		}
		return r, h, s, q
	}
	t.Run("a decision", func(t *testing.T) {
		r, _, s, q := setup(t)
		cur := r.get(s.ID)
		if _, err := r.s.Update(s.ID, "ask", cur.Version, json.RawMessage(`{"ask":true}`), func(dst *FactoryItem) error {
			factoryDecision(dst, "question", "which one?", r.clock.at)
			return nil
		}, r.clock.advance(time.Second)); err != nil {
			t.Fatal(err)
		}
		r.tick()
		if !r.holdsLive(q.ID) {
			t.Fatal("a want outlived the decision that stopped the item")
		}
	})
	t.Run("a state change", func(t *testing.T) {
		r, _, s, q := setup(t)
		cur := r.get(s.ID)
		if _, err := r.s.Update(s.ID, "move", cur.Version, json.RawMessage(`{"move":true}`), func(dst *FactoryItem) error {
			dst.State = "needs_input"
			return nil
		}, r.clock.advance(time.Second)); err != nil {
			t.Fatal(err)
		}
		r.tick()
		if !r.holdsLive(q.ID) {
			t.Fatal("a want outlived the state it was made in")
		}
	})
	t.Run("the time limit", func(t *testing.T) {
		r, _, s, q := setup(t)
		r.clock.advance(r.c.factoryLaneWantTTL(r.get(s.ID)) + time.Second)
		if r.c.factoryLaneWanted(r.get(s.ID)) {
			t.Fatal("a want that was not renewed still stands after its time limit")
		}
		r.tick()
		if !r.holdsLive(q.ID) {
			t.Fatal("an expired want still held the lane back")
		}
	})
	t.Run("a different step", func(t *testing.T) {
		// The reviewer has reported and the checks are still running: the item
		// waits for them, which is no lane's business, so the want it kept for a
		// reviewer does not hold the lane back (design C3, decision 2).
		r := newLaneRig(t, 1)
		s := scheduleFixture(t, r.c, r.s, "started", r.clock.advance(time.Minute), scheduleReviewWaitingOnCI)
		q := queueItem(t, r.c, r.s, "q", r.clock.advance(time.Minute))
		r.c.obsMu.Lock()
		if r.c.obs.laneWants == nil {
			r.c.obs.laneWants = map[string]factoryLaneWant{}
		}
		r.c.obs.laneWants[s.ID] = factoryLaneWant{state: r.get(s.ID).State, at: r.clock.at, kind: "spawn", role: "reviewer"}
		r.c.obsMu.Unlock()
		r.f.observation = FactoryObservation{BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: r.clock.at, Checks: []FactoryCheck{{Key: FactoryCheckKey{Name: "ci"}, SHA: "head", Status: "in_progress"}}}}
		r.tick()
		if r.c.factoryLaneWanted(r.get(s.ID)) {
			t.Fatal("the want was kept although the item no longer needs a lane")
		}
		if !r.holdsLive(q.ID) {
			t.Fatal("queued item did not start although the started item no longer needs a lane")
		}
	})
	t.Run("the lane taken", func(t *testing.T) {
		r, _, s, q := setup(t)
		r.observed(s.ID)
		r.tick()
		if !r.reviewerSpawned(s.ID) {
			t.Fatal("the started item did not take the lane")
		}
		if r.c.factoryLaneWanted(r.get(s.ID)) {
			t.Fatal("the want was kept after the item got its lane")
		}
		if r.holdsLive(q.ID) {
			t.Fatal("queued item started on the lane the started item took")
		}
	})
}

// TestFactoryNotAlongsideStillRefusesAndDoesNotHoldBackOthers: a started item
// whose partner holds a lane is refused as it always was, and, since it could
// not use a free lane, its want does not keep the lane from a queued item.
func TestFactoryNotAlongsideStillRefusesAndDoesNotHoldBackOthers(t *testing.T) {
	r := newLaneRig(t, 2)
	partner := r.holder("partner")
	other := r.holder("other")
	s := r.started("started")
	q := queueItem(t, r.c, r.s, "q", r.clock.advance(time.Minute))
	cur := r.get(s.ID)
	if _, err := r.s.Update(s.ID, "edge", cur.Version, json.RawMessage(`{"edge":true}`), func(dst *FactoryItem) error {
		dst.NotAlongside = []string{partner.ID}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.f.observation = finishedChecks(r.clock.at)
	r.tick() // both lanes are held: the started item wants one
	if !r.c.factoryLaneWanted(r.get(s.ID)) {
		t.Fatal("the started item's want was not remembered")
	}

	// The want stands but cannot be served, because the partner holds a lane.
	r.release(other.ID)
	r.unobserved(s.ID)
	r.tick()
	if !r.holdsLive(q.ID) {
		t.Fatal("a want that cannot be served beside its partner held a free lane back from the queue")
	}
}

// TestFactoryNotAlongsideStartedItemStillWaitsForItsPartner: a free lane does
// not let a started item spawn while its not-alongside partner holds one.
func TestFactoryNotAlongsideStartedItemStillWaitsForItsPartner(t *testing.T) {
	r := newLaneRig(t, 2)
	partner := r.holder("partner")
	s := r.started("started")
	cur := r.get(s.ID)
	if _, err := r.s.Update(s.ID, "edge", cur.Version, json.RawMessage(`{"edge":true}`), func(dst *FactoryItem) error {
		dst.NotAlongside = []string{partner.ID}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	r.tick()
	if r.reviewerSpawned(s.ID) {
		t.Fatal("started item spawned beside its not-alongside partner")
	}
	r.release(partner.ID)
	r.tick()
	if !r.reviewerSpawned(s.ID) {
		t.Fatalf("started item did not spawn once its partner let go: %+v", r.get(s.ID).Effects)
	}
}

// TestFactoryWaitingForALaneRecordsEvidenceOnce: an item whose derived step has
// no lane keeps the new CI evidence in its round, once, without a prepared lane
// effect, and says it waits for the lane rather than for its checks.
func TestFactoryWaitingForALaneRecordsEvidenceOnce(t *testing.T) {
	r := newLaneRig(t, 1)
	r.holder("holder")
	s := r.started("started")
	r.f.observation = finishedChecks(r.clock.at)
	before := r.get(s.ID)
	if before.Rounds[0].CI != nil {
		t.Fatal("fixture already carries CI evidence")
	}

	r.tick()
	first := r.get(s.ID)
	if first.Rounds[0].CI == nil || !first.Rounds[0].CI.Complete {
		t.Fatalf("the finished checks were not recorded while waiting for a lane: %+v", first.Rounds[0].CI)
	}
	if len(first.Effects) != len(before.Effects) {
		t.Fatalf("effects = %+v, want no prepared effect while there is no lane", first.Effects)
	}
	if factoryHoldsLane(first) {
		t.Fatal("waiting for a lane counts as holding one")
	}
	if first.Version != before.Version+1 {
		t.Fatalf("version %d -> %d, want one write", before.Version, first.Version)
	}

	// The same checks read again, later: the item says the same thing, so
	// nothing is written.
	for n := 0; n < 3; n++ {
		r.clock.advance(time.Minute)
		r.f.observation = finishedChecks(r.clock.at)
		r.tick()
	}
	if again := r.get(s.ID); again.Version != first.Version {
		t.Fatalf("version %d -> %d, want no write while nothing changed", first.Version, again.Version)
	}

	if on, _ := r.c.factoryWaitingOn(r.get(s.ID), r.clock.at); on != contract.FactoryWaitingLane {
		t.Fatalf("waitingOn = %q, want lane", on)
	}
	entry := r.c.Queue().Items
	var found bool
	for _, e := range entry {
		if e.ItemID == s.ID {
			found = true
			if e.Waiting != "lane" {
				t.Fatalf("queue says %q, want lane", e.Waiting)
			}
		}
	}
	if !found {
		t.Fatal("started item missing from the queue")
	}
}

// TestFactoryFreshItemWaitingForALaneRecordsNothing: a queued item that has not
// started keeps nothing while it waits, so its base is fixed when it starts.
func TestFactoryFreshItemWaitingForALaneRecordsNothing(t *testing.T) {
	r := newLaneRig(t, 1)
	r.holder("holder")
	q := queueItem(t, r.c, r.s, "q", r.clock.advance(time.Minute))
	before := r.get(q.ID)
	r.tick()
	r.tick()
	if after := r.get(q.ID); after.Version != before.Version || after.BaseSHA != "" {
		t.Fatalf("queued item recorded something while waiting: version %d -> %d, base %q", before.Version, after.Version, after.BaseSHA)
	}
}

// queueEntryOf is the queue's entry for id, failing the test when the queue
// leaves the item out.
func (r *laneRig) queueEntryOf(id string) FactoryQueueEntry {
	r.t.Helper()
	for _, e := range r.c.Queue().Items {
		if e.ItemID == id {
			return e
		}
	}
	r.t.Fatalf("item %s missing from the queue", id)
	return FactoryQueueEntry{}
}

// notAlongside joins id to partner by a not-alongside edge.
func (r *laneRig) notAlongside(id, partner string) {
	r.t.Helper()
	cur := r.get(id)
	if _, err := r.s.Update(id, "edge", cur.Version, json.RawMessage(`{"edge":true}`), func(dst *FactoryItem) error {
		dst.NotAlongside = []string{partner}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		r.t.Fatal(err)
	}
}

// TestFactoryStartedItemGatedByPartnerSaysSo is the strix incident of 13
// December: started items whose next step was a spawn or a resume sat behind a
// not-alongside partner holding a lane, and the queue said nothing about why.
// A started item gated that way reports `not_alongside` with the partner named,
// its waitingOn reads as waiting on another item, and the report clears once
// the partner gives its lane back.
func TestFactoryStartedItemGatedByPartnerSaysSo(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shape func(*FactoryItem)
		obs   func(time.Time) FactoryObservation
		step  func(FactoryItem) bool
	}{
		{
			name:  "spawn",
			shape: scheduleWaitingOnCI,
			obs:   finishedChecks,
			step: func(i FactoryItem) bool {
				for _, e := range i.Effects {
					if e.Kind == "spawn" && e.WorkerRole == "reviewer" {
						return true
					}
				}
				return false
			},
		},
		{
			name:  "resume",
			shape: scheduleParkedImplementer,
			obs:   func(time.Time) FactoryObservation { return FactoryObservation{BaseSHA: "base"} },
			step: func(i FactoryItem) bool {
				for _, e := range i.Effects {
					if e.Kind == "resume" {
						return true
					}
				}
				return false
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLaneRig(t, 2)
			partner := r.holder("partner")
			s := scheduleFixture(t, r.c, r.s, "started", r.clock.advance(time.Minute), tc.shape)
			r.notAlongside(s.ID, partner.ID)
			r.f.observation = tc.obs(r.clock.at)
			r.tick()
			if tc.step(r.get(s.ID)) {
				t.Fatalf("started item took its step beside its partner: %+v", r.get(s.ID).Effects)
			}

			entry := r.queueEntryOf(s.ID)
			if entry.Lane || entry.Waiting != "not_alongside" || len(entry.On) != 1 || entry.On[0] != partner.ID {
				t.Fatalf("queue entry = %+v, want not_alongside on %s", entry, partner.ID)
			}
			if on, _ := r.c.factoryWaitingOn(r.get(s.ID), r.clock.at); on != contract.FactoryWaitingNotAlongside {
				t.Fatalf("waitingOn = %q, want %q: the next move is another item's", on, contract.FactoryWaitingNotAlongside)
			}
			// The wait is memory, never a lane or a claim on one.
			if r.c.factoryLaneWanted(r.get(s.ID)) {
				t.Fatal("a wait for a partner was remembered as a want for a lane")
			}

			r.release(partner.ID)
			if entry := r.queueEntryOf(s.ID); entry.Waiting == "not_alongside" {
				t.Fatalf("queue entry = %+v after the partner let go, want the report cleared", entry)
			}
			r.tick()
			if !tc.step(r.get(s.ID)) {
				t.Fatalf("started item did not take its step once its partner let go: %+v", r.get(s.ID).Effects)
			}
		})
	}
}

// TestFactoryStartedItemGatedByLaneCountStillSaysLane: a started item with no
// partner whose step finds every lane held still reports `lane`, and names no
// item.
func TestFactoryStartedItemGatedByLaneCountStillSaysLane(t *testing.T) {
	r := newLaneRig(t, 1)
	r.holder("holder")
	s := r.started("started")
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	if entry := r.queueEntryOf(s.ID); entry.Waiting != "lane" || len(entry.On) != 0 {
		t.Fatalf("queue entry = %+v, want lane naming nothing", entry)
	}
}

// priority gives an item one of the queue's tiers, through the store, as a
// person's `set_priority` would: the tests below need items of two tiers that
// are otherwise identical.
func (r *laneRig) priority(i FactoryItem, tier string) FactoryItem {
	r.t.Helper()
	saved, err := r.s.Update(i.ID, "priority-"+i.ID+"-"+tier, i.Version, json.RawMessage(`{"priority":"`+tier+`"}`), func(dst *FactoryItem) error {
		dst.Priority = tier
		dst.Draft.Priority = tier
		return nil
	}, r.clock.advance(time.Second))
	if err != nil {
		r.t.Fatalf("set priority %s on %s: %v", tier, i.Title, err)
	}
	return saved
}

// TestFactoryHigherPriorityQueuedTakesLaneAheadOfLowerPriorityStarted is the
// production case priority exists for: a low-priority background item already
// started and waiting to resume holds nothing back when an urgent fix is
// approved and asks for the same lane (design D3, consequence 1).
func TestFactoryHigherPriorityQueuedTakesLaneAheadOfLowerPriorityStarted(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	// The started item was approved and started first, so its want stands and
	// only the tier can put the fresh item ahead of it.
	low := r.priority(r.started("low-started"), contract.FactoryPriorityLow)
	urgent := r.priority(queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute)), contract.FactoryPriorityUrgent)
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	if !r.c.factoryLaneWanted(r.get(low.ID)) {
		t.Fatal("the low-priority started item's lane want was not remembered")
	}

	r.release(h.ID)
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	r.tick()
	if !r.holdsLive(urgent.ID) {
		t.Fatalf("the urgent queued item did not take the freed lane: %+v", r.get(urgent.ID).Effects)
	}
	if r.reviewerSpawned(low.ID) {
		t.Fatal("the low-priority started item took the lane the urgent item needed")
	}
}

// TestFactoryHigherPriorityStartedHoldsLaneFromLowerPriorityQueued is the other
// half of the same rule: a higher-tier started item still holds a free lane
// back from lower-tier fresh work, so the work already in flight is not starved
// by the tier change (design D3, consequence 4).
func TestFactoryHigherPriorityStartedHoldsLaneFromLowerPriorityQueued(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	high := r.priority(r.started("high-started"), contract.FactoryPriorityHigh)
	normal := queueItem(t, r.c, r.s, "normal", r.clock.advance(time.Minute))
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()

	r.release(h.ID)
	r.tick()
	if r.holdsLive(normal.ID) {
		t.Fatal("the normal queued item took the lane the high-priority started item waits for")
	}
	r.tick()
	if !r.reviewerSpawned(high.ID) {
		t.Fatalf("the high-priority started item did not get its reviewer: %+v", r.get(high.ID).Effects)
	}
}

// TestFactoryInheritedUrgentNeedTakesLaneAheadOfNormalStarted proves the derived
// priority reaches the lane gate: a normal item that an urgent item needs is
// urgent for scheduling purposes, so it takes a freed lane ahead of a normal
// item that started first (design D2, D3).
func TestFactoryInheritedUrgentNeedTakesLaneAheadOfNormalStarted(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	started := r.started("normal-started")
	dependency := queueItem(t, r.c, r.s, "dependency", r.clock.advance(time.Minute))
	urgent := r.priority(queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute)), contract.FactoryPriorityUrgent)
	// The urgent item needs the dependency, so the dependency inherits urgent
	// while the urgent item is still live.
	cur := r.get(urgent.ID)
	if _, err := r.s.Update(urgent.ID, "needs-dependency", cur.Version, json.RawMessage(`{"needs":"dependency"}`), func(dst *FactoryItem) error {
		dst.Needs = []string{dependency.ID}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.f.observation = finishedChecks(r.clock.at)
	r.tick()
	eff := factoryEffectivePriorities(r.s.List())
	if eff[dependency.ID].Effective != contract.FactoryPriorityUrgent || eff[dependency.ID].InheritedFrom != urgent.ID {
		t.Fatalf("dependency priority = %+v, want urgent inherited from %q", eff[dependency.ID], urgent.ID)
	}

	r.release(h.ID)
	r.tick()
	r.tick()
	if !r.holdsLive(dependency.ID) {
		t.Fatalf("the inherited-urgent dependency did not take the freed lane: %+v", r.get(dependency.ID).Effects)
	}
	if r.reviewerSpawned(started.ID) {
		t.Fatal("the normal started item took the lane ahead of the inherited-urgent dependency")
	}
}

// TestFactoryQueuedWaiterWithNewUnmetNeedDoesNotHoldLane closes the interaction
// between a remembered lane want and a later `set_edges`: a fresh item that
// gained an unmet need can never use a free lane, so its want must stop holding
// one back from the item behind it (design D3, consequence 5).
func TestFactoryQueuedWaiterWithNewUnmetNeedDoesNotHoldLane(t *testing.T) {
	r := newLaneRig(t, 1)
	h := r.holder("holder")
	top := queueItem(t, r.c, r.s, "top", r.clock.advance(time.Minute))
	next := queueItem(t, r.c, r.s, "next", r.clock.advance(time.Minute))
	r.tick() // both ask for the one lane the holder has
	if !r.c.factoryLaneWanted(r.get(top.ID)) {
		t.Fatal("the top item's lane want was not remembered")
	}

	// The top item gains an unmet need after its want was recorded. It will be
	// refused by the needs gate on its next pass, so it must not hold the lane.
	cur := r.get(top.ID)
	if _, err := r.s.Update(top.ID, "gain-need", cur.Version, json.RawMessage(`{"gain":"need"}`), func(dst *FactoryItem) error {
		dst.Needs = []string{next.ID}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}

	r.release(h.ID)
	r.tick()
	r.tick()
	if !r.holdsLive(next.ID) {
		t.Fatalf("the item behind a need-blocked waiter never started: %+v", r.get(next.ID).Effects)
	}
	if r.holdsLive(top.ID) {
		t.Fatal("the need-blocked item started without its need")
	}
}

// TestFactoryLiveLowerPriorityWorkerIsNotPreempted pins the boundary priority
// does not cross: it governs the next freed lane, never a lane a live worker
// already holds (design D3, consequence 3).
func TestFactoryLiveLowerPriorityWorkerIsNotPreempted(t *testing.T) {
	r := newLaneRig(t, 1)
	live := r.priority(r.holder("live-low"), contract.FactoryPriorityLow)
	urgent := r.priority(queueItem(t, r.c, r.s, "urgent", r.clock.advance(time.Minute)), contract.FactoryPriorityUrgent)
	r.tick()
	r.tick()
	if !r.holdsLive(live.ID) {
		t.Fatal("the live low-priority worker gave up its lane")
	}
	if r.holdsLive(urgent.ID) {
		t.Fatal("the urgent item started while the only lane was held by a live worker")
	}
}

func TestCISameInSubstanceIgnoresOrder(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	checks := []FactoryCheck{
		{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, ID: "1", SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: at},
		{Key: FactoryCheckKey{Kind: "check_run", Name: "test", AppID: 1}, ID: "2", SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: at},
		{Key: FactoryCheckKey{Kind: "commit_status", Name: "ci/lint"}, ID: "3", SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: at},
	}
	a := FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: checks}
	b := FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at.Add(time.Minute), Checks: []FactoryCheck{checks[2], checks[0], checks[1]}}
	if !factoryCISameInSubstance(a, b) {
		t.Fatal("the same checks in another order read as a change")
	}
	if !factoryCISameInSubstance(a, a) {
		t.Fatal("the same reading read as a change")
	}
}

func TestCISameInSubstanceSeesChanges(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	check := func(name, conclusion string) FactoryCheck {
		return FactoryCheck{Key: FactoryCheckKey{Kind: "check_run", Name: name, AppID: 1}, ID: name, SHA: "head", Status: "completed", Conclusion: conclusion, ObservedAt: at}
	}
	a := FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: []FactoryCheck{check("build", "success"), check("test", "success")}}
	for _, tc := range []struct {
		name string
		b    FactoryCI
	}{
		{"new conclusion", FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: []FactoryCheck{check("build", "failure"), check("test", "success")}}},
		{"added check", FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: []FactoryCheck{check("build", "success"), check("test", "success"), check("lint", "success")}}},
		{"removed check", FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: []FactoryCheck{check("build", "success")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if factoryCISameInSubstance(a, tc.b) {
				t.Fatal("a change read as the same checks")
			}
			if factoryCISameInSubstance(tc.b, a) {
				t.Fatal("a change read as the same checks in reverse")
			}
		})
	}
}

// TestUnchangedChecksWriteNothing proves two controller passes over a parked
// item, with its checks shuffled between them, leave its version unchanged: the
// forge returns the checks in a fixed order and the comparison ignores order
// (design D1, D2).
func TestUnchangedChecksWriteNothing(t *testing.T) {
	r := newLaneRig(t, 1)
	r.holder("holder")
	s := r.started("started")
	checks := []FactoryCheck{
		{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, ID: "1", SHA: "head", Status: "completed", Conclusion: "success"},
		{Key: FactoryCheckKey{Kind: "check_run", Name: "test", AppID: 1}, ID: "2", SHA: "head", Status: "completed", Conclusion: "success"},
		{Key: FactoryCheckKey{Kind: "commit_status", Name: "ci/lint"}, ID: "3", SHA: "head", Status: "completed", Conclusion: "success"},
	}
	observe := func(order []int, at time.Time) FactoryObservation {
		c := make([]FactoryCheck, 0, len(checks))
		for _, n := range order {
			check := checks[n]
			check.ObservedAt = at
			c = append(c, check)
		}
		return FactoryObservation{BaseSHA: "base", CI: &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: c}}
	}
	r.f.observation = observe([]int{0, 1, 2}, r.clock.at)
	r.tick()
	first := r.get(s.ID)
	if first.Rounds[0].CI == nil || !first.Rounds[0].CI.Complete {
		t.Fatalf("the finished checks were not recorded while waiting for a lane: %+v", first.Rounds[0].CI)
	}
	for n, order := range [][]int{{2, 0, 1}, {1, 2, 0}} {
		r.clock.advance(time.Minute)
		r.f.observation = observe(order, r.clock.at)
		r.tick()
		if after := r.get(s.ID); after.Version != first.Version {
			t.Fatalf("pass %d: version %d -> %d, want no write while the same checks were shuffled", n+1, first.Version, after.Version)
		}
	}
}
