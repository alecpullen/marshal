package bridge

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func init() {
	// Single-tick unit tests read settled state after one pass: wait for the
	// effects the pass dispatched before tick returns. Tests that deliberately
	// hold an effect open clear tickWait on their controller.
	factoryTickWaitsDispatched = true
}

// oneSlotEffects is a factory effects double whose host has a single free agent
// slot that a spawn or a resume claims. It answers the counted slot seam
// (factorySlotCounter) so the controller sees one free slot and subtracts its own
// pending dispatches.
type oneSlotEffects struct {
	*loopEffects
	gate    *effectGate
	pool    *slots
	mu      sync.Mutex
	seen    []string
	itemIDs []string
}

func (f *oneSlotEffects) slotsAvailable() int { return f.pool.available() }

func (f *oneSlotEffects) slotFree() bool { return f.pool.available() > 0 }

func (f *oneSlotEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if factoryLaneEffects[e.Kind] && !f.pool.tryAcquire() {
		// The slot was taken between the pass's check and this claim.
		return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("%w: all %d are in use", ErrFactoryNoSlot, f.pool.limit)
	}
	f.mu.Lock()
	f.seen = append(f.seen, e.Kind)
	f.itemIDs = append(f.itemIDs, i.ID)
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		gate.entered <- struct{}{}
		<-gate.release
	}
	return f.loopEffects.Execute(ctx, i, e)
}

func (f *oneSlotEffects) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *oneSlotEffects) executed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.itemIDs...)
}

// TestAsyncSpawnDoesNotOversubscribeSingleAgentSlot proves that with two lanes
// and one free agent slot, two items admitted in one pass dispatch only one
// spawn: the second records a slot wait and runs nothing until the first releases
// its slot (factory async dispatch design, decision D1).
func TestAsyncSpawnDoesNotOversubscribeSingleAgentSlot(t *testing.T) {
	r, pool := newSlotRig(t, 2, 5)
	// Two lanes run (five slots hold two workers each), but only one slot is
	// free: the other four are taken by agents this factory did not start.
	for n := 0; n < 4; n++ {
		if !pool.tryAcquire() {
			t.Fatalf("slot %d of 5 was not free", n)
		}
	}
	gate := newEffectGate()
	var releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(gate.release) }) }
	defer releaseGate()
	fx := &oneSlotEffects{loopEffects: r.f, gate: gate, pool: pool}
	r.c.effects = fx
	r.c.tickWait = false
	alpha := queueItem(t, r.c, r.s, "alpha", r.clock.advance(time.Minute))
	beta := queueItem(t, r.c, r.s, "beta", r.clock.advance(time.Minute))

	done := make(chan error, 1)
	go func() { done <- r.c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass waited for the agent slot")
	}
	// One spawn reached Execute; the other item did not.
	gate.awaitEntered(t, 1, "the first spawn")
	awaitTrue(t, "only one spawn to execute", func() bool { return len(fx.executed()) == 1 })
	first := fx.executed()[0]
	second := alpha.ID
	if first == alpha.ID {
		second = beta.ID
	}
	if last, ok := effectOfItem(r.s, second); ok && last.Kind == "spawn" && last.Status == "dispatched" {
		t.Fatalf("the second item's spawn was dispatched with no slot free: %+v", last)
	}
	if got := r.queueEntryOf(second).Waiting; got != factoryWaitSlot {
		t.Fatalf("the second item waits for %q, want %q", got, factoryWaitSlot)
	}
	if got := fx.kinds(); len(got) != 1 || got[0] != "spawn" {
		t.Fatalf("executed = %v, want only the one spawn", got)
	}

	// The first releases its slot: the next pass dispatches the second spawn.
	releaseGate()
	// Wait for the first spawn to settle before moving the shared clock: its
	// settlement reads c.now().
	r.c.active.Wait()
	pool.release()
	r.clock.advance(time.Second)
	r.tick()
	awaitTrue(t, "the second spawn to execute", func() bool {
		for _, id := range fx.executed() {
			if id == second {
				return true
			}
		}
		return false
	})
	if got := r.queueEntryOf(second).Waiting; got == factoryWaitSlot {
		t.Fatalf("the second item still waits for a slot after one freed")
	}
}

// slowItemEffects wraps loopEffects and blocks one item's effect of one kind in
// Execute, so a test can prove the pass returns while that effect is still
// running.
type slowItemEffects struct {
	*loopEffects
	blockItem string
	blockKind string
	entered   chan struct{}
	release   chan struct{}
	mu        sync.Mutex
	executed  []string
}

func newSlowItemEffects(base *loopEffects, itemID, kind string) *slowItemEffects {
	return &slowItemEffects{
		loopEffects: base,
		blockItem:   itemID,
		blockKind:   kind,
		entered:     make(chan struct{}, 1),
		release:     make(chan struct{}),
	}
}

func (f *slowItemEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.executed = append(f.executed, i.ID+":"+e.Kind)
	f.mu.Unlock()
	if i.ID == f.blockItem && e.Kind == f.blockKind {
		f.entered <- struct{}{}
		<-f.release
	}
	return f.loopEffects.Execute(ctx, i, e)
}

func (f *slowItemEffects) ran() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.executed...)
}

// awaitTrue polls cond until it holds, failing the test rather than hanging.
func awaitTrue(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s: condition did not hold", what)
}

// effectOfItem answers an item's newest effect without failing when it has none.
func effectOfItem(s *FactoryStore, id string) (FactoryEffect, bool) {
	i, err := s.Get(id)
	if err != nil || len(i.Effects) == 0 {
		return FactoryEffect{}, false
	}
	return i.Effects[len(i.Effects)-1], true
}

// TestSlowSpawnDoesNotBlockOtherItemsInTick proves a slow spawn on item A does
// not hold the pass: item B's effect on the second lane is dispatched while A's
// spawn is still blocked in Execute.
func TestSlowSpawnDoesNotBlockOtherItemsInTick(t *testing.T) {
	r := newLaneRig(t, 2)
	alpha := queueItem(t, r.c, r.s, "alpha", r.clock.advance(time.Minute))
	beta := queueItem(t, r.c, r.s, "beta", r.clock.advance(time.Minute))
	fx := newSlowItemEffects(r.f, alpha.ID, "spawn")
	r.c.effects = fx
	r.c.tickWait = false
	defer close(fx.release)

	done := make(chan error, 1)
	go func() { done <- r.c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass waited for the slow spawn")
	}
	select {
	case <-fx.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("alpha's spawn never reached Execute")
	}
	// B dispatched its own spawn while A's is still held.
	awaitTrue(t, "beta's spawn to be dispatched while alpha's is slow", func() bool {
		last, ok := effectOfItem(r.s, beta.ID)
		return ok && last.Kind == "spawn" && last.Status != "prepared"
	})
	// A's spawn is still held in Execute (the gate has not been released).
	if got := lastEffectOf(t, r.s, alpha.ID); got.Kind != "spawn" || got.Status != "dispatched" {
		t.Fatalf("alpha's spawn = %+v, want it dispatched while held in Execute", got)
	}
}

// TestSlowParkDoesNotBlockOtherItemsInTick proves a slow park on item A does
// not hold the pass: item B's spawn on the second lane is dispatched while A's
// park is still blocked in Execute.
func TestSlowParkDoesNotBlockOtherItemsInTick(t *testing.T) {
	r := newLaneRig(t, 2)
	r.f.observation = FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
	// alpha stopped for the person with a live implementer: its next step is a
	// park that gives the agent back.
	alpha := scheduleFixture(t, r.c, r.s, "alpha", r.clock.at, func(dst *FactoryItem) {
		spawn := "spawn-" + dst.ID
		w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn}
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "question", Reason: "which branch?", CreatedAt: dst.ApprovedAt}
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{
			{ID: spawn, Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: spawn, Confirmed: true, Worker: &w}},
		}
	})
	beta := queueItem(t, r.c, r.s, "beta", r.clock.advance(time.Minute))
	fx := newSlowItemEffects(r.f, alpha.ID, "park")
	r.c.effects = fx
	r.c.tickWait = false
	defer close(fx.release)

	done := make(chan error, 1)
	go func() { done <- r.c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass waited for the slow park")
	}
	select {
	case <-fx.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("alpha's park never reached Execute")
	}
	awaitTrue(t, "beta's spawn to be dispatched while alpha's park is slow", func() bool {
		last, ok := effectOfItem(r.s, beta.ID)
		return ok && last.Kind == "spawn" && last.Status != "prepared"
	})
	if got := lastEffectOf(t, r.s, alpha.ID); got.Kind != "park" || got.Status != "dispatched" {
		t.Fatalf("alpha's park = %+v, want it dispatched while held in Execute", got)
	}
	if got := strings.Join(fx.ran(), ","); !strings.Contains(got, alpha.ID+":park") {
		t.Fatalf("executed = %s, want alpha's park held in Execute", got)
	}
}

// TestQuiesceWaitsForAsyncNonTurnEffects proves Quiesce cancels and waits for
// an in-flight async spawn/park, settling it rather than leaving the goroutine
// running past shutdown.
func TestQuiesceWaitsForAsyncNonTurnEffects(t *testing.T) {
	r := newLaneRig(t, 2)
	queueItem(t, r.c, r.s, "alpha", r.clock.advance(time.Minute))
	fx := newSlowItemEffects(r.f, "", "") // never blocks; we use a channel effect
	_ = fx
	// An effect double that blocks in Execute until its context is cancelled,
	// proving Quiesce cancels the in-flight dispatch and waits for it.
	blocked := &cancelWaitEffects{loopEffects: r.f, entered: make(chan struct{}, 1), done: make(chan struct{})}
	r.c.effects = blocked
	r.c.tickWait = false
	done := make(chan error, 1)
	go func() { done <- r.c.tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass waited for the blocked effect")
	}
	select {
	case <-blocked.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the effect never reached Execute")
	}
	quiesced := make(chan error, 1)
	go func() { quiesced <- r.c.Quiesce() }()
	select {
	case err := <-quiesced:
		if err != nil {
			t.Fatalf("Quiesce: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Quiesce did not wait for the cancelled async effect to settle")
	}
	select {
	case <-blocked.done:
	default:
		t.Fatal("Quiesce returned before the in-flight effect settled")
	}
}

// cancelWaitEffects blocks Execute until its context is cancelled, then records
// that it settled.
type cancelWaitEffects struct {
	*loopEffects
	entered chan struct{}
	done    chan struct{}
}

func (f *cancelWaitEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.entered <- struct{}{}
	<-ctx.Done()
	close(f.done)
	return FactoryOutcome{EffectID: e.ID}, ctx.Err()
}
