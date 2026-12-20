package bridge

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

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
		if historyHas(got, "backfill_started") {
			t.Fatalf("an item started with no free slot was journalled backfill_started: state=%s workers=%v effects=%v hist=%v", got.State, got.Workers, got.Effects, got.History)
		}

		pool.release()
		awaitTick(t, r.c)

		if !r.holdsLive(item.ID) {
			t.Fatalf("backfill did not start on the freed slot: %+v", r.get(item.ID))
		}
	})
}
