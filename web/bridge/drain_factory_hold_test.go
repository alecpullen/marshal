package bridge

// What a Factory item does while a restart drain holds admission, and what the
// drain waits on for it.
//
// On a real host an implementer finished during a drain and the item's next step,
// a publish, was journalled prepared and then refused by the closed gate. The
// item stayed "implementing", so every surface drew it as running, and the drain
// listed an operation that was in fact running as "not registered yet".

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// preparedPublish is the effect an implement leaves behind: journalled, never
// dispatched.
func preparedPublish() FactoryEffect {
	return FactoryEffect{ID: "op7", Kind: "publish", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"}
}

// scriptedFactoryEffects dispatches the way the controller does for an adapter
// with no bridge behind it: no drain account to reserve with, which is what the
// new daemon's adapter is once admission has reopened.
type scriptedFactoryEffects struct {
	ran chan FactoryEffect
}

func (s *scriptedFactoryEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	s.ran <- e
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, errors.New("stop here")
}

func (s *scriptedFactoryEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

// TestDrainHoldsAPreparedFactoryStep: a journalled step the gate refused waits
// across the restart. It is not running work, so it does not block activation,
// the item says it is held while the gate is closed, and the step is dispatched
// once admission is open again.
func TestDrainHoldsAPreparedFactoryStep(t *testing.T) {
	x := newDrainEffectsFixture(t)
	ctx := ctlContext(t)
	effects := newBlockedFactoryEffects(x.f)
	controller := NewFactoryController(x.store, effects, time.Now)
	api := &factoryAPI{store: x.store, controller: controller, fleet: x.f}

	item := x.item(t, "implementing", preparedPublish())
	if got := api.Statuses(ctx).Statuses[item.ID].Held; got != nil {
		t.Fatalf("an item is held with no drain in flight: %+v", got)
	}

	opID := x.start(t)
	x.f.InstallDrainGates(ctx)

	if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("a refused dispatch must report nothing was started, got %v", err)
	}
	effects.neverEntered(t, "a held step")
	if got := x.lastEffect(t, item.ID); got.Status != "prepared" {
		t.Fatalf("the held effect is %q, want it left prepared for the next daemon", got.Status)
	}

	t.Run("it does not block activation", func(t *testing.T) {
		if blockers := x.blockers(); len(blockers) != 0 {
			t.Fatalf("a journalled, unstarted step is counted as work: %+v", blockers)
		}
		st, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1")
		if errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation is refused over a held step: %v (status %+v)", err, st)
		}
	})

	t.Run("the item says it is held, and only for the deploy", func(t *testing.T) {
		held := api.Statuses(ctx).Statuses[item.ID].Held
		if held == nil || held.Reason != contract.FactoryHoldDaemonUpdate || held.Step != "publish" || held.DrainID != opID {
			t.Fatalf("held = %+v, want the daemon update holding the publish step of drain %q", held, opID)
		}
		view := (&Server{fleet: x.f}).factoryToolDetail("project", item)
		if view.Held == nil || view.Held.Step != "publish" || !strings.Contains(view.Held.Message, "Waiting for the daemon update") {
			t.Fatalf("factory_get held = %+v, want it to say the item waits for the daemon update", view.Held)
		}

		// A person's question is not the deploy's hold.
		asked := item
		asked.Decision = &FactoryDecision{ID: "d1", Kind: "question"}
		if got := x.f.factoryHold(asked, nil); got != nil {
			t.Fatalf("an item waiting on a person is reported held by the deploy: %+v", got)
		}
		// Work that is running is not held: its effect is dispatched.
		running := item
		running.Effects = []FactoryEffect{{ID: "op6", Kind: "implement", Status: "dispatched"}}
		if got := x.f.factoryHold(running, nil); got != nil {
			t.Fatalf("a dispatched effect is reported held: %+v", got)
		}
	})

	t.Run("the new daemon dispatches it", func(t *testing.T) {
		// The replacement daemon opens with admission open and its own adapter;
		// what it reads is the journal, where the step is still prepared.
		ran := &scriptedFactoryEffects{ran: make(chan FactoryEffect, 1)}
		next := NewFactoryController(x.store, ran, time.Now)
		saved, err := x.store.Get(item.ID)
		if err != nil {
			t.Fatalf("read the item: %v", err)
		}
		_ = next.dispatch(ctx, saved, saved.Effects[len(saved.Effects)-1])
		select {
		case e := <-ran.ran:
			if e.ID != "op7" || e.Kind != "publish" {
				t.Fatalf("dispatched %+v, want the journalled publish", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the held step was never dispatched once admission was open")
		}
	})
}

// TestFactoryHoldEndsWithTheGate: the hold is derived from the gate, so a
// withdrawn drain releases the item at once.
func TestFactoryHoldEndsWithTheGate(t *testing.T) {
	x := newDrainEffectsFixture(t)
	ctx := ctlContext(t)
	api := &factoryAPI{store: x.store, fleet: x.f}
	item := x.item(t, "implementing", preparedPublish())
	opID := x.start(t)
	if api.Statuses(ctx).Statuses[item.ID].Held == nil {
		t.Fatal("the item is not held while the gate is closed")
	}
	x.withdraw(t, opID)
	if got := api.Statuses(ctx).Statuses[item.ID].Held; got != nil {
		t.Fatalf("an item is held after admission reopened: %+v", got)
	}
}

// TestDrainReservationDescribesAnInFlightEffect: the reservation a dispatched
// effect holds is the operation's, kept until its outcome is durable. While the
// turn runs it says so rather than that the work "has not been registered", and
// the moment the outcome is recorded it is released.
func TestDrainReservationDescribesAnInFlightEffect(t *testing.T) {
	x := newDrainEffectsFixture(t)
	ctx := ctlContext(t)
	effects := newBlockedFactoryEffects(x.f)
	controller := NewFactoryController(x.store, effects, time.Now)

	item := x.item(t, "implementing", FactoryEffect{ID: "op6", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"})
	if err := controller.dispatch(ctx, item, item.Effects[0]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	select {
	case <-effects.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the effect never reached the adapter")
	}
	x.start(t)

	blockers := x.blockers()
	if len(blockers) != 1 {
		t.Fatalf("blockers = %+v, want the one in-flight operation", blockers)
	}
	for _, b := range blockers {
		if strings.Contains(b.Detail, "not been registered") || !strings.Contains(b.Detail, "factory:"+item.ID+"/op6") {
			t.Fatalf("the in-flight effect is described as %q, want the operation named and no claim that it is unregistered", b.Detail)
		}
	}

	close(effects.release)
	waitFor(t, 5*time.Second, "the finished effect to release its reservation", func() bool {
		return len(x.blockers()) == 0
	})
}
