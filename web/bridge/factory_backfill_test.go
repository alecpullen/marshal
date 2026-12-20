package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// backfillSlotEffects is the factory's effects double with an agent-slot pool
// behind it, offering the backfill pass the slot count seam the production
// adapter offers (factorySlotPool), so a test can watch the host's reserve for
// higher-priority work hold slots back.
type backfillSlotEffects struct {
	*slotEffects
}

// slotCapacity answers the host's slot limit and how many slots are free now.
func (f *backfillSlotEffects) slotCapacity() (free, limit int) {
	limit, free = f.pool.capacity()
	return free, limit
}

// drainHeldEffects is a factory's effects double whose drain holds admission:
// it answers the seam the backfill pass reads before journalling anything.
type drainHeldEffects struct {
	*loopEffects
	open bool
}

// drainAdmissionOpen answers whether new work may be admitted now.
func (f *drainHeldEffects) drainAdmissionOpen() bool { return f.open }

// blockedPriorityChain creates an urgent item stopped on the person and an urgent
// child that needs it: the highest-priority chain is blocked on needs_input
// before anything of it can run.
func blockedPriorityChain(t *testing.T, r *laneRig, name string) (blocked, child FactoryItem) {
	t.Helper()
	blocked = r.priority(queueItem(t, r.c, r.s, name, r.clock.advance(time.Minute)), contract.FactoryPriorityUrgent)
	cur := r.get(blocked.ID)
	if _, err := r.s.Update(blocked.ID, "ask-"+name, cur.Version, json.RawMessage(`{"ask":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		factoryDecision(dst, "question", "which way?", r.clock.at)
		for n := range dst.Workers {
			dst.Workers[n].Parked = true
		}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}
	child = r.priority(queueItem(t, r.c, r.s, name+"-child", r.clock.advance(time.Minute)), contract.FactoryPriorityUrgent)
	if _, err := factoryEdgesOf(t, r.c, r.s, child.ID, "needs-"+name+"-child", []string{blocked.ID}, nil); err != nil {
		t.Fatal(err)
	}
	return blocked, child
}

// TestBackfillStartsApprovedIndependentItemWhenPriorityChainBlocked pins the
// idle-slot backfill lane (spec D1, D3): an approved item with no unmet need
// starts on idle capacity while the highest-priority chain is blocked on
// needs_input, its history says why, and the blocked chain is left alone.
func TestBackfillStartsApprovedIndependentItemWhenPriorityChainBlocked(t *testing.T) {
	r := newLaneRig(t, 2)
	blocked, child := blockedPriorityChain(t, r, "blocked")
	indep := queueItem(t, r.c, r.s, "indep", r.clock.advance(time.Minute))

	r.tick()

	if !r.holdsLive(indep.ID) {
		t.Fatalf("approved independent item did not start on idle capacity: %+v", r.get(indep.ID))
	}
	if !historyHas(r.get(indep.ID), "backfill_started") {
		t.Fatalf("independent item's history = %+v, want backfill_started", r.get(indep.ID).History)
	}
	if got := r.get(blocked.ID); got.State != "needs_input" || got.Decision == nil {
		t.Fatalf("blocked chain item moved off the person's question: %+v", got)
	}
	if got := r.get(child.ID); len(got.Workers) != 0 || len(got.Effects) != 0 {
		t.Fatalf("the chain child started while its need was unresolved: workers=%v effects=%v", got.Workers, got.Effects)
	}
	if historyHas(r.get(child.ID), "backfill_started") {
		t.Fatal("the chain child was started as backfill although its need is unmet")
	}
}

// TestBackfillNeverAutoApprovesDrafts pins the constraint: idle capacity never
// approves a draft or promotes a backlog item, however much capacity sits free.
func TestBackfillNeverAutoApprovesDrafts(t *testing.T) {
	r := newLaneRig(t, 2)
	draft := queueDraft(t, r.s, "draft", r.clock.advance(time.Minute))
	if free := r.c.Queue().Free; free == 0 {
		t.Fatalf("the fixture has no idle capacity: %+v", r.c.Queue())
	}
	for n := 0; n < 3; n++ {
		r.tick()
		r.clock.advance(time.Minute)
	}
	got := r.get(draft.ID)
	if got.State != "draft" {
		t.Fatalf("draft state = %q, want draft", got.State)
	}
	if len(got.Workers) != 0 || len(got.Effects) != 0 {
		t.Fatalf("draft started on idle capacity: workers=%v effects=%v", got.Workers, got.Effects)
	}
	if len(got.Approvals) != 0 {
		t.Fatalf("draft was approved without a person: %+v", got.Approvals)
	}
	if historyHas(got, "backfill_started") {
		t.Fatal("draft's history carries backfill_started")
	}
}

// TestBackfillRespectsProviderHoldAndPause pins the gates the backfill pass
// obeys: a held provider, a paused item and a forge pause each keep an approved
// item queued rather than started on idle capacity.
func TestBackfillRespectsProviderHoldAndPause(t *testing.T) {
	t.Run("a held provider", func(t *testing.T) {
		r := newLaneRig(t, 2)
		item := queueItem(t, r.c, r.s, "held", r.clock.advance(time.Minute))
		r.c.pauseProvider(item.ID, &FactoryProviderLimitedError{Provider: "ollama-cloud", Cause: errors.New("HTTP 429")})

		r.tick()

		got := r.get(item.ID)
		if r.holdsLive(item.ID) || len(got.Effects) != 0 {
			t.Fatalf("backfill started an item whose provider is held: workers=%v effects=%v", got.Workers, got.Effects)
		}
		if historyHas(got, "backfill_started") {
			t.Fatal("a provider-held item was journalled backfill_started")
		}
	})
	t.Run("a paused item", func(t *testing.T) {
		r := newLaneRig(t, 2)
		item := queueItem(t, r.c, r.s, "paused", r.clock.advance(time.Minute))
		cur := r.get(item.ID)
		if _, err := r.s.Update(item.ID, "pause-proposal", cur.Version, json.RawMessage(`{"pause":true}`), func(dst *FactoryItem) error {
			active := dst.Approvals[len(dst.Approvals)-1]
			plan, spec := "revised plan\n", "revised spec"
			id := factoryRevisionProposalID(dst.ID, "backfill-pause")
			now := r.clock.at
			dst.Proposals = []FactoryRevisionProposal{{
				ID: id, Version: 1, BaseRevision: active.Revision, BaseHash: active.PlanHash,
				Plan: plan, Spec: spec, CandidateHash: FactoryPlanHash(plan, spec),
				CreatedBy: "studio", AutoAssess: true, Status: "proposed",
				AssessmentState: "not_requested", PauseState: "paused",
				PauseRequestID: factoryRevisionPauseRequestID(dst.ID, id),
				CreatedAt:      now, UpdatedAt: now,
			}}
			return nil
		}, r.clock.advance(time.Second)); err != nil {
			t.Fatal(err)
		}

		r.tick()

		got := r.get(item.ID)
		if r.holdsLive(item.ID) || len(got.Effects) != 0 {
			t.Fatalf("backfill started a paused item: workers=%v effects=%v", got.Workers, got.Effects)
		}
		if historyHas(got, "backfill_started") {
			t.Fatal("a paused item was journalled backfill_started")
		}
	})
	t.Run("a forge pause", func(t *testing.T) {
		r := newLaneRig(t, 2)
		item := queueItem(t, r.c, r.s, "forge-paused", r.clock.advance(time.Minute))
		r.c.obsMu.Lock()
		r.c.obs.pauseUntil = r.clock.at.Add(time.Hour)
		r.c.obsMu.Unlock()

		r.tick()

		got := r.get(item.ID)
		if r.holdsLive(item.ID) || len(got.Effects) != 0 {
			t.Fatalf("backfill started an item while the forge pause held: workers=%v effects=%v", got.Workers, got.Effects)
		}
		if historyHas(got, "backfill_started") {
			t.Fatal("an item started while the forge pause held was journalled backfill_started")
		}
	})
	t.Run("a drain", func(t *testing.T) {
		r := newLaneRig(t, 2)
		held := &drainHeldEffects{loopEffects: r.f, open: false}
		r.c.effects = held
		item := queueItem(t, r.c, r.s, "drained", r.clock.advance(time.Minute))

		r.tick()

		got := r.get(item.ID)
		if r.holdsLive(item.ID) || len(got.Effects) != 0 {
			t.Fatalf("backfill started while a drain held admission: workers=%v effects=%v", got.Workers, got.Effects)
		}
		if historyHas(got, "backfill_started") {
			t.Fatal("an item started while a drain held admission was journalled backfill_started")
		}
		// A drain that settles admits the item again: the backfill pass starts
		// it and journals why.
		held.open = true
		r.tick()
		if !r.holdsLive(item.ID) {
			t.Fatalf("backfill did not start once admission opened: %+v", r.get(item.ID))
		}
		if !historyHas(r.get(item.ID), "backfill_started") {
			t.Fatal("the item started after the drain settled without backfill_started")
		}
	})
}

// TestBackfillRespectsNotAlongside pins the lease gate: an approved item joined
// to a not-alongside holder waits while the holder sits on a lane, and starts as
// backfill once the holder gives it back.
func TestBackfillRespectsNotAlongside(t *testing.T) {
	r := newLaneRig(t, 2)
	holder := r.holder("holder")
	item := queueItem(t, r.c, r.s, "beside-holder", r.clock.advance(time.Minute))
	r.notAlongside(item.ID, holder.ID)

	r.tick()

	got := r.get(item.ID)
	if r.holdsLive(item.ID) || len(got.Effects) != 0 {
		t.Fatalf("backfill started an item beside a not-alongside holder: workers=%v effects=%v", got.Workers, got.Effects)
	}
	if historyHas(got, "backfill_started") {
		t.Fatal("a not-alongside item was journalled backfill_started")
	}

	r.release(holder.ID)
	r.tick()

	if !r.holdsLive(item.ID) {
		t.Fatalf("backfill did not start the item once its partner let go: %+v", r.get(item.ID))
	}
	if !historyHas(r.get(item.ID), "backfill_started") {
		t.Fatal("the item started on idle capacity without backfill_started")
	}
}

// TestBackfillRespectsConcurrencyLimit pins D2: backfill starts nothing while
// every lane or every agent slot is taken, and starts the first pass after
// capacity frees without pre-empting anything.
func TestBackfillRespectsConcurrencyLimit(t *testing.T) {
	t.Run("every lane held", func(t *testing.T) {
		r := newLaneRig(t, 1)
		holder := r.holder("holder")
		item := queueItem(t, r.c, r.s, "queued", r.clock.advance(time.Minute))

		r.tick()

		if r.holdsLive(item.ID) {
			t.Fatalf("backfill started on a lane the holder held: %+v", r.get(item.ID).Effects)
		}
		if historyHas(r.get(item.ID), "backfill_started") {
			t.Fatal("an item started with no free lane was journalled backfill_started")
		}

		r.release(holder.ID)
		r.tick()

		if !r.holdsLive(item.ID) {
			t.Fatalf("backfill did not start on the freed lane: %+v", r.get(item.ID))
		}
		if !historyHas(r.get(item.ID), "backfill_started") {
			t.Fatal("the backfilled item's history carries no backfill_started")
		}
	})
	t.Run("every agent slot taken", func(t *testing.T) {
		r, pool := newSlotRig(t, 2, 4)
		r.c.effects = &backfillSlotEffects{slotEffects: r.c.effects.(*slotEffects)}
		for n := 0; n < 4; n++ {
			if !pool.tryAcquire() {
				t.Fatalf("slot %d of 4 was not free", n)
			}
		}
		item := queueItem(t, r.c, r.s, "slots", r.clock.advance(time.Minute))

		awaitTick(t, r.c)

		got := r.get(item.ID)
		if r.holdsLive(item.ID) {
			t.Fatalf("backfill started with every agent slot taken: workers=%v effects=%v", got.Workers, got.Effects)
		}
		if len(got.Effects) != 0 {
			t.Fatalf("backfill left a prepared step holding a lane with no slot free: %+v", got.Effects)
		}
		if historyHas(got, "backfill_started") {
			t.Fatalf("an item started with no free slot was journalled backfill_started: state=%s workers=%v effects=%v hist=%v", got.State, got.Workers, got.Effects, got.History)
		}

		pool.release()
		awaitTick(t, r.c)

		if !r.holdsLive(item.ID) {
			t.Fatalf("backfill did not start on the freed slot: %+v", r.get(item.ID))
		}
		if !historyHas(r.get(item.ID), "backfill_started") {
			t.Fatal("the backfilled item's history carries no backfill_started")
		}
	})
}

// TestBackfillLeavesReservedSlotsFreeForPriority pins D2's host setting:
// reserveSlotsForPriority keeps that many agent slots free when backfill starts
// work, and its absence (0) keeps every slot available.
func TestBackfillLeavesReservedSlotsFreeForPriority(t *testing.T) {
	queueFour := func(t *testing.T, reserve int) (started, freeSlots int) {
		t.Helper()
		r, pool := newSlotRig(t, 4, 8)
		r.c.effects = &backfillSlotEffects{slotEffects: r.c.effects.(*slotEffects)}
		if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 4, ReserveSlotsForPriority: reserve}, ""); err != nil {
			t.Fatalf("host settings: %v", err)
		}
		for n := 0; n < 4; n++ {
			if !pool.tryAcquire() {
				t.Fatalf("slot %d of 8 was not free", n)
			}
		}
		items := make([]FactoryItem, 4)
		for n := range items {
			items[n] = queueItem(t, r.c, r.s, fmt.Sprintf("queued-%d", n), r.clock.advance(time.Minute))
		}
		awaitTick(t, r.c)
		for _, item := range items {
			if r.holdsLive(item.ID) {
				started++
			}
		}
		return started, pool.available()
	}
	t.Run("the reserve is left free", func(t *testing.T) {
		started, free := queueFour(t, 2)
		if started != 2 {
			t.Fatalf("backfill started %d items, want 2 with 2 slots reserved for priority", started)
		}
		if free != 2 {
			t.Fatalf("free slots = %d, want the 2 reserved slots left free", free)
		}
	})
	t.Run("default keeps every slot available", func(t *testing.T) {
		started, free := queueFour(t, 0)
		if started != 4 {
			t.Fatalf("backfill started %d items, want 4 with no reserve", started)
		}
		if free != 0 {
			t.Fatalf("free slots = %d, want all 4 slots taken by backfill", free)
		}
	})
	t.Run("a negative reserve is refused", func(t *testing.T) {
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, ReserveSlotsForPriority: -1}, ""); err == nil {
			t.Fatal("a negative reserveSlotsForPriority was accepted")
		}
	})
}

// TestBackfillRespectsReserveWithPreparedLane pins the reserve against the
// candidate that already holds the only lane through a prepared step: it counts
// itself as a lane holder, so no lane is free behind it, and the reserve is the
// only thing that withholds it — backfill leaves it prepared and unjournalled
// rather than dispatching it past the reserve, and starts it once the reserve
// leaves a slot.
func TestBackfillRespectsReserveWithPreparedLane(t *testing.T) {
	r, pool := newSlotRig(t, 1, 4)
	r.c.effects = &backfillSlotEffects{slotEffects: r.c.effects.(*slotEffects)}
	// Two slots are reserved for higher-priority work and three are taken by
	// agents the factory did not start: one slot is free, and the reserve
	// withholds it.
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 1, ReserveSlotsForPriority: 2}, ""); err != nil {
		t.Fatalf("host settings: %v", err)
	}
	for n := 0; n < 3; n++ {
		if !pool.tryAcquire() {
			t.Fatalf("slot %d of 4 was not free", n)
		}
	}
	item := queueItem(t, r.c, r.s, "prepared", r.clock.advance(time.Minute))
	cur := r.get(item.ID)
	if _, err := r.s.Update(item.ID, "prepare", cur.Version, json.RawMessage(`{"prepare":true}`), func(dst *FactoryItem) error {
		dst.Effects = []FactoryEffect{{ID: "spawn-" + dst.ID, Kind: "spawn", Status: "prepared", WorkerRole: "implementer", CreatedAt: r.clock.at}}
		return nil
	}, r.clock.advance(time.Second)); err != nil {
		t.Fatal(err)
	}

	r.tick()

	got := r.get(item.ID)
	if r.holdsLive(item.ID) {
		t.Fatalf("backfill dispatched a prepared step past the reserve: workers=%v effects=%v", got.Workers, got.Effects)
	}
	if historyHas(got, "backfill_started") {
		t.Fatal("a prepared step started past the reserve was journalled backfill_started")
	}
	if len(got.Effects) != 1 || got.Effects[0].Status != "prepared" {
		t.Fatalf("the candidate's step left preparation: %+v", got.Effects)
	}

	// The reserve gives the slot back: the prepared step starts on it, and the
	// journal says why.
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 1, ReserveSlotsForPriority: 0}, ""); err != nil {
		t.Fatalf("host settings: %v", err)
	}
	r.tick()

	if !r.holdsLive(item.ID) {
		t.Fatalf("backfill did not start the prepared step once the reserve freed a slot: %+v", r.get(item.ID))
	}
	if !historyHas(r.get(item.ID), "backfill_started") {
		t.Fatal("the prepared step started on idle capacity without backfill_started")
	}
}

// TestBackfillUnboundedSlotPoolKeepsLanes pins the reserve against a pool with
// no finite limit: an unbounded pool always has room, so there is no slot cap to
// reserve against and the lanes bound backfill alone.
func TestBackfillUnboundedSlotPoolKeepsLanes(t *testing.T) {
	// Two lanes: the unbounded pool has a slot limit of zero, which the
	// controller reads as its default, so the lanes are what the rig runs.
	r, _ := newSlotRig(t, 2, 0)
	r.c.effects = &backfillSlotEffects{slotEffects: r.c.effects.(*slotEffects)}
	if _, _, err := r.s.PutHostSettings(FactoryHostSettings{Lanes: 2, ReserveSlotsForPriority: 2}, ""); err != nil {
		t.Fatalf("host settings: %v", err)
	}
	items := make([]FactoryItem, 2)
	for n := range items {
		items[n] = queueItem(t, r.c, r.s, fmt.Sprintf("queued-%d", n), r.clock.advance(time.Minute))
	}

	awaitTick(t, r.c)

	started := 0
	for _, item := range items {
		if r.holdsLive(item.ID) {
			started++
		}
		if !historyHas(r.get(item.ID), "backfill_started") {
			t.Fatalf("the item started on the unbounded pool without backfill_started: %+v", r.get(item.ID).History)
		}
	}
	if started != 2 {
		t.Fatalf("backfill started %d items, want 2 on an unbounded slot pool with a reserve", started)
	}
}

// TestBackfillQueueReportsIdleSlots pins spec D3's queue summary: a host whose
// capacity is free and whose queued items have none eligible to start on it
// reports how many agent slots sit idle, and reports none once an approved
// independent item can take them or no slot is free.
func TestBackfillQueueReportsIdleSlots(t *testing.T) {
	r, pool := newSlotRig(t, 2, 4)
	r.c.effects = &backfillSlotEffects{slotEffects: r.c.effects.(*slotEffects)}
	blockedPriorityChain(t, r, "blocked")
	// One slot is taken by an agent the factory did not start, leaving three
	// free with nothing in the queue eligible for them.
	if !pool.tryAcquire() {
		t.Fatal("the first slot of 4 was not free")
	}

	r.tick()

	if got := r.c.Queue().IdleSlots; got != 3 {
		t.Fatalf("idle slots = %d, want the 3 free agent slots with nothing eligible", got)
	}

	// An approved item with no need can take the idle slots: the capacity is
	// usable rather than idle.
	indep := queueItem(t, r.c, r.s, "indep", r.clock.advance(time.Minute))
	if got := r.c.Queue().IdleSlots; got != 0 {
		t.Fatalf("idle slots = %d, want none while %s can start on them", got, indep.ID)
	}

	// The independent item starts on the idle capacity and takes a slot: with
	// nothing queued behind it, the slots left free are idle again.
	r.tick()
	if !r.holdsLive(indep.ID) {
		t.Fatalf("the independent item did not start on the idle capacity: %+v", r.get(indep.ID))
	}
	if got := r.c.Queue().IdleSlots; got != 2 {
		t.Fatalf("idle slots = %d, want the 2 slots left free once %s started", got, indep.ID)
	}

	// Every slot taken: no capacity sits idle either.
	for n := 0; n < 2; n++ {
		if !pool.tryAcquire() {
			t.Fatalf("slot %d of the 2 left free was not free", n)
		}
	}
	if got := r.c.Queue().IdleSlots; got != 0 {
		t.Fatalf("idle slots = %d, want none with every slot taken", got)
	}
}
