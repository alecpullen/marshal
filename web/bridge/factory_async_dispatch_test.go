package bridge

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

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
	alpha := queueItem(t, r.c, r.s, "alpha", r.clock.advance(time.Minute))
	beta := queueItem(t, r.c, r.s, "beta", r.clock.advance(time.Minute))

	done := make(chan error, 1)
	go func() { done <- r.c.tick(context.Background()) }()
	gate.awaitEntered(t, 1, "the first spawn")
	// Only one spawn reached Execute; the other item did not.
	if got := fx.kinds(); len(got) != 1 || got[0] != "spawn" {
		t.Fatalf("executed = %v, want only the one spawn", got)
	}
	first := fx.executed()[0]
	second := alpha.ID
	if first == alpha.ID {
		second = beta.ID
	}
	// The first releases its slot: the pass finishes with the second still
	// waiting for a slot.
	releaseGate()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the pass did not finish after the first spawn was released")
	}
	r.c.active.Wait()
	if last, ok := effectOfItem(r.s, second); ok && last.Kind == "spawn" && last.Status == "dispatched" {
		t.Fatalf("the second item's spawn was dispatched with no slot free: %+v", last)
	}
	if got := r.queueEntryOf(second).Waiting; got != factoryWaitSlot {
		t.Fatalf("the second item waits for %q, want %q", got, factoryWaitSlot)
	}
	if got := fx.kinds(); len(got) != 1 {
		t.Fatalf("executed = %v, want only the one spawn", got)
	}

	// A slot frees: the next pass dispatches the second spawn.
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

// awaitTrue polls cond until it holds, failing rather than hanging.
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
