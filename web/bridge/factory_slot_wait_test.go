package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// slotEffects is the factory's effects double with an agent-slot pool behind it.
// It offers the controller the seam a real factory offers it (factoryEffects'
// slotFree) and claims a slot for a spawn or a resume exactly as the fleet does,
// so a test can fill a host's slots and watch what a pass does with none left.
type slotEffects struct {
	*loopEffects
	pool *slots
}

// slotFree answers the controller's own check.
func (f *slotEffects) slotFree() bool { return f.pool.available() > 0 }

// Execute claims a slot for the lane effects, as Fleet.spawn and the fleet's
// resume do: a spawn or a resume is what takes a slot, and it takes one without
// waiting, because a pass has nobody to wait for.
func (f *slotEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if factoryLaneEffects[e.Kind] && !f.pool.tryAcquire() {
		return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("%w: all %d are in use", ErrFactoryNoSlot, f.pool.limit)
	}
	return f.loopEffects.Execute(ctx, i, e)
}

// newSlotRig is a lane rig whose effects claim agent slots from a pool of
// slotsN, and whose controller knows the host has that many.
func newSlotRig(t *testing.T, lanes, slotsN int) (*laneRig, *slots) {
	t.Helper()
	r := newLaneRig(t, lanes)
	pool := newSlots(slotsN)
	r.c.effects = &slotEffects{loopEffects: r.f, pool: pool}
	r.c.SetSlotLimit(slotsN)
	return r, pool
}

// lastEffectOf answers one item's newest effect.
func lastEffectOf(t *testing.T, s *FactoryStore, id string) FactoryEffect {
	t.Helper()
	i, err := s.Get(id)
	if err != nil {
		t.Fatalf("read %s: %v", id, err)
	}
	if len(i.Effects) == 0 {
		t.Fatalf("%s has no effect journalled", id)
	}
	return i.Effects[len(i.Effects)-1]
}

// effectByID answers one named effect of an item.
func effectByID(t *testing.T, s *FactoryStore, itemID, effectID string) FactoryEffect {
	t.Helper()
	i, err := s.Get(itemID)
	if err != nil {
		t.Fatalf("read %s: %v", itemID, err)
	}
	for _, e := range i.Effects {
		if e.ID == effectID {
			return e
		}
	}
	t.Fatalf("%s has no effect %s", itemID, effectID)
	return FactoryEffect{}
}

// awaitTick runs one pass and fails if it does not return: a pass that waits for
// an agent slot never comes back, so the test must not hang with it.
func awaitTick(t *testing.T, c *FactoryController) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the pass failed: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass did not return with every agent slot taken, so it is waiting for one")
	}
}

// TestFactoryPassNeverWaitsForAnAgentSlot is finding 2 of the factory
// reliability spec. A pass dispatches its effects synchronously and the workers
// it started earlier in the same pass are idle until it sends their prompts, so
// a pass blocked on an agent slot is one nothing releases: on strix the first
// pass with 16 lanes took every slot and then blocked inside a resume, and the
// daemon's own restart waited on the same step.
//
// The pass must return with every slot taken, the step that found none must stay
// prepared — not dispatched, not uncertain, no question raised — and the first
// pass after a slot frees must send it.
func TestFactoryPassNeverWaitsForAnAgentSlot(t *testing.T) {
	// Six slots run three lanes: the two workers an item may hold at once divide
	// the host's slots (task 2's cap), and the third item still has a lane.
	r, pool := newSlotRig(t, 3, 6)
	alpha := scheduleFixture(t, r.c, r.s, "alpha", r.clock.advance(time.Minute), scheduleLiveImplementer)
	beta := scheduleFixture(t, r.c, r.s, "beta", r.clock.advance(time.Minute), scheduleLiveImplementer)
	// gamma's next step is a repair that resumes its parked implementer: a step
	// that needs an agent slot of its own.
	gamma := scheduleFixture(t, r.c, r.s, "gamma", r.clock.advance(time.Minute), scheduleParkedImplementer)

	// Every slot is taken — two by this factory's own workers, the rest by
	// agents the factory did not start (an interactive session, another
	// project's child) — which is the state a pass has to survive.
	for n := 0; n < 6; n++ {
		if !pool.tryAcquire() {
			t.Fatalf("slot %d of 6 was not free", n)
		}
	}

	awaitTick(t, r.c)

	// The items whose workers hold slots were prompted in the same pass.
	for _, item := range []FactoryItem{alpha, beta} {
		last := lastEffectOf(t, r.s, item.ID)
		if last.Kind != "implement" || last.Status == "prepared" {
			t.Fatalf("%s: newest effect is %s/%s, want its implement sent", item.Title, last.Kind, last.Status)
		}
	}

	// The third item's resume is still prepared: it was never dispatched, no
	// outcome was claimed for it, and nothing was asked of a person.
	waiting := lastEffectOf(t, r.s, gamma.ID)
	if waiting.Kind != "resume" || waiting.Status != "prepared" {
		t.Fatalf("gamma: newest effect is %s/%s, want its resume left prepared", waiting.Kind, waiting.Status)
	}
	if saved := r.get(gamma.ID); saved.Decision != nil {
		t.Fatalf("a step that found no slot raised a question: %q", saved.Decision.Reason)
	}

	// A slot comes free: the next pass sends the step it left prepared.
	pool.release()
	r.clock.advance(time.Second)
	r.tick()
	if got := effectByID(t, r.s, gamma.ID, waiting.ID).Status; got == "prepared" {
		t.Fatalf("gamma's resume is still prepared after a slot came free")
	}
}

// TestFactoryQueueNamesTheSlotWait is task 3 of the factory reliability plan:
// the queue says an item waits for an agent slot rather than for a lane or for a
// person, and the status route's closed vocabulary says the same. A person
// reading "waiting for a lane" would look for lanes to free; what they need to
// know is that the host's slots are full (finding 2).
func TestFactoryQueueNamesTheSlotWait(t *testing.T) {
	r, pool := newSlotRig(t, 3, 6)
	item := scheduleFixture(t, r.c, r.s, "waiting", r.clock.advance(time.Minute), scheduleParkedImplementer)
	// Every slot is taken by agents the factory did not start, so its lane is
	// free and its step still cannot run.
	for n := 0; n < 6; n++ {
		if !pool.tryAcquire() {
			t.Fatalf("slot %d of 6 was not free", n)
		}
	}
	awaitTick(t, r.c)

	if last := lastEffectOf(t, r.s, item.ID); last.Kind != "resume" || last.Status != "prepared" {
		t.Fatalf("newest effect is %s/%s, want its resume left prepared", last.Kind, last.Status)
	}

	// The queue says the slot is what it waits for, and says it once: a lane
	// wait would send a reader looking for the wrong thing.
	var entry *FactoryQueueEntry
	for _, got := range r.c.Queue().Items {
		if got.ItemID == item.ID {
			entry = &got
		}
	}
	if entry == nil {
		t.Fatalf("the queue does not list %s", item.ID)
	}
	if entry.Waiting != factoryWaitSlot {
		t.Fatalf("queue entry waits for %q, want %q", entry.Waiting, factoryWaitSlot)
	}
	// The item holds its lane while it waits — its resume is prepared, and a
	// prepared lane effect holds one from the moment it is prepared. That is
	// exactly why the reason has to be its own: a reader told "waiting for a
	// lane" would look for a lane to free, and this item's lane is not what it
	// is missing.
	if !entry.Lane {
		t.Fatal("a prepared resume stopped holding its lane")
	}

	// The status route's closed vocabulary names the same wait, so a client
	// switches on one reason rather than parsing prose.
	if on, _ := r.c.factoryWaitingOn(r.get(item.ID), r.clock.at); on != contract.FactoryWaitingSlot {
		t.Fatalf("waitingOn = %q, want %q", on, contract.FactoryWaitingSlot)
	}

	// A slot comes free: the wait is gone and the step runs.
	pool.release()
	r.clock.advance(time.Second)
	r.tick()
	if entry := r.queueEntryOf(item.ID); entry.Waiting == factoryWaitSlot {
		t.Fatalf("queue entry still waits for a slot after one came free: %+v", entry)
	}
}

// TestFactoryWorkerResumeDoesNotWaitForAnAgentSlot proves the factory's own
// resume claims a slot without waiting, while Fleet.Resume — the operator's —
// still waits, so a person resuming an agent is answered by a slot rather than
// by a refusal.
func TestFactoryWorkerResumeDoesNotWaitForAnAgentSlot(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	// The worker's process died with the daemon, so a resume would start it, and
	// the pool's one slot is already taken.
	f.mu.Lock()
	delete(f.runtimes, w.AgentID)
	f.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := f.ResumeFactoryWorker(ctx, w.AgentID); !errors.Is(err, ErrFactoryNoSlot) {
		t.Fatalf("factory resume with no slot = %v, want ErrFactoryNoSlot", err)
	}
	if err := f.Resume(ctx, w.AgentID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("operator resume with no slot = %v, want a wait that ends with its context", err)
	}
}

// TestFactorySpawnFailureFromNoSlotIsAWait: a spawn that found no slot started
// nothing, so it is a wait a later pass retries — never an uncertain outcome that
// raises a recovery question, and never a refusal a person is asked to retry.
func TestFactorySpawnFailureFromNoSlotIsAWait(t *testing.T) {
	err := factorySpawnFailure(fmt.Errorf("%w: all 4 are in use", ErrFactoryNoSlot))
	if !errors.Is(err, ErrFactoryNoSlot) {
		t.Fatalf("no slot = %v, want an error the dispatcher recognises as a wait", err)
	}
	if errors.Is(err, ErrFactoryUncertain) || errors.Is(err, ErrFactoryRefused) {
		t.Fatalf("no slot = %v, want neither an uncertain outcome nor a refusal", err)
	}
}
