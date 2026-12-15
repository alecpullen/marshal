package bridge

// What a restart drain does with the effects the bridge runs itself (R6).
//
// On 12 December every deploy waited for the slowest implementer turn, and while
// it waited nothing else moved: a publish that would have started a CI run —
// often the longest wait an item has — was held behind an unrelated turn, and a
// pull request that would have gone to review was not created at all.
//
// The rule the tests below pin down is one decision: while something longer than
// bridge work holds the drain, a bridge-run effect is admitted and holds
// activation for its own seconds; once bridge work is all that is left, it is
// refused, so a stream of short effects cannot postpone the restart.

import (
	"errors"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/drainstate"
)

// spawnHeldByATurn spawns one agent on a project child that reports a running
// turn, so the drain waits on work longer than a bridge effect. It returns the
// agent's identity, which is how the test ends the turn later.
func spawnHeldByATurn(t *testing.T, x *drainEffectsFixture) string {
	t.Helper()
	id, err := x.f.Spawn(ctlContext(t), t.TempDir(), SpawnOptions{Name: "worker"})
	if err != nil {
		t.Fatalf("spawn the agent whose turn holds the drain: %v", err)
	}
	x.gate(id).set("draining", 1)
	return id
}

// waitingDrain starts the drain and asks every owner it has for its gate.
func waitingDrain(t *testing.T, x *drainEffectsFixture) string {
	t.Helper()
	opID := x.start(t)
	x.f.InstallDrainGates(ctlContext(t))
	return opID
}

// dispatchParked dispatches one prepared effect whose adapter call parks, and
// reports whether the effect was admitted, the function that releases it, and the
// item. A refused effect is left prepared and never reaches the adapter.
func dispatchParked(t *testing.T, x *drainEffectsFixture, effect FactoryEffect) (admitted bool, release func(), item FactoryItem) {
	t.Helper()
	effects := newBlockedFactoryEffects(x.f)
	controller := NewFactoryController(x.store, effects, time.Now)
	item = x.item(t, "implementing", effect)
	done := make(chan error, 1)
	go func() { done <- controller.dispatch(ctlContext(t), item, item.Effects[0]) }()
	select {
	case <-effects.entered:
		return true, func() { close(effects.release) }, item
	case <-done:
		// Refused: the dispatch answered without the adapter ever running.
		return false, func() {}, item
	case <-time.After(5 * time.Second):
		t.Fatal("the dispatch neither ran the effect nor answered")
		return false, nil, item
	}
}

// TestPublishRunsWhileAWorkerTurnHoldsTheDrain: the push of an item that is ready
// to publish goes out during the drain, so its CI run starts while the restart
// waits for somebody else's turn. In flight it is a blocker itself — activation
// waits for its own seconds — and it is released once its outcome is recorded.
func TestPublishRunsWhileAWorkerTurnHoldsTheDrain(t *testing.T) {
	x := newDrainEffectsFixture(t)
	spawnHeldByATurn(t, x)
	waitingDrain(t, x)

	admitted, release, item := dispatchParked(t, x, preparedPublish())
	if !admitted {
		t.Fatalf("a publish did not run while a worker turn held the drain: %+v", x.c.Status())
	}
	if got := x.lastEffect(t, item.ID); got.Status != "dispatched" {
		t.Fatalf("the publish is %q, want dispatched", got.Status)
	}

	// Both holds are visible: the turn, and the effect the bridge is running.
	if ids := blockerIDs(x.blockers()); len(ids) != 2 {
		t.Fatalf("blockers = %v, want the turn and the bridge-run publish", ids)
	}
	release()
	waitFor(t, 5*time.Second, "the publish to release its reservation", func() bool {
		return len(x.blockers()) == 1
	})
}

// TestCreatePRRunsWhileAWorkerTurnHoldsTheDrain: the pull request of a reviewed
// item is created during the drain, so the item reaches review while the restart
// waits. It is the same admission as a publish, named separately because a
// missing PR is a different kind of stall for a person.
func TestCreatePRRunsWhileAWorkerTurnHoldsTheDrain(t *testing.T) {
	x := newDrainEffectsFixture(t)
	spawnHeldByATurn(t, x)
	waitingDrain(t, x)

	reached, release, item := dispatchParked(t, x, FactoryEffect{
		ID: "op8", Kind: "create_pr", Status: "prepared", Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
	})
	if !reached {
		t.Fatalf("a pull request was not created while a worker turn held the drain: %+v", x.c.Status())
	}
	if got := x.lastEffect(t, item.ID); got.Status != "dispatched" {
		t.Fatalf("the pull request effect is %q, want dispatched", got.Status)
	}
	release()
	waitFor(t, 5*time.Second, "the pull request to release its reservation", func() bool {
		return len(x.blockers()) == 1
	})
}

// TestBridgeEffectsAreRefusedOnceOnlyBridgeWorkRemains: a stream of short effects
// cannot postpone the restart. While an admitted bridge effect is the only thing
// left holding the drain, the next one is refused and stays prepared, and it is
// refused again once nothing is left at all.
func TestBridgeEffectsAreRefusedOnceOnlyBridgeWorkRemains(t *testing.T) {
	x := newDrainEffectsFixture(t)
	agentID := spawnHeldByATurn(t, x)
	waitingDrain(t, x)

	first, err := x.f.admitShortEffect(intakeKey{Surface: intakeSurfaceFactory, ID: "item/publish"}, "publish")
	if err != nil {
		t.Fatalf("a publish while a turn holds the drain: %v", err)
	}
	if first == nil || first.ID == "" {
		t.Fatal("the admitted publish holds no reservation")
	}

	// The turn ends and its owner seals, so the publish the bridge is running is
	// all that is left.
	x.gate(agentID).set("drained", 0)
	x.f.InstallDrainGates(ctlContext(t))
	if ids := blockerIDs(x.blockers()); len(ids) != 1 {
		t.Fatalf("blockers = %v, want only the bridge-run publish", ids)
	}

	if _, err := x.f.admitShortEffect(intakeKey{Surface: intakeSurfaceFactory, ID: "item/publish-2"}, "publish"); !errors.Is(err, ErrIntakeDraining) {
		t.Fatalf("a second publish while only bridge work is left = %v, want the typed refusal", err)
	}

	x.f.settleEffect(first)
	if got := len(x.blockers()); got != 0 {
		t.Fatalf("the drain lists %d blockers after the publish was recorded, want none", got)
	}
	if _, err := x.f.admitShortEffect(intakeKey{Surface: intakeSurfaceFactory, ID: "item/publish-3"}, "publish"); !errors.Is(err, ErrIntakeDraining) {
		t.Fatalf("a publish with nothing left to wait for = %v, want the typed refusal", err)
	}
}

// TestSpawnIsStillRefusedDuringADrain: a spawn starts an agent, which a full drain
// must not do. It takes the ordinary gate even while a worker turn holds the
// drain, and the effect the scheduler prepared is left exactly where it was.
func TestSpawnIsStillRefusedDuringADrain(t *testing.T) {
	x := newDrainEffectsFixture(t)
	spawnHeldByATurn(t, x)
	waitingDrain(t, x)

	reached, release, item := dispatchParked(t, x, FactoryEffect{
		ID: "op9", Kind: "spawn", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
	})
	release()
	if reached {
		t.Fatalf("a spawn started an agent during a drain: %+v", x.c.Status())
	}
	if got := x.lastEffect(t, item.ID); got.Status != "prepared" {
		t.Fatalf("the refused spawn is %q, want it left prepared", got.Status)
	}
}

// TestAdmissionAndActivationDoNotRace: the admission of a bridge-run effect and
// the activation commit are one serialized decision. The journal is the barrier:
// while the activating write is held, an admission attempt must wait rather than
// slip in behind it, and it is refused once the commit lands. And an effect
// admitted first is a reservation activation refuses to commit over.
func TestAdmissionAndActivationDoNotRace(t *testing.T) {
	j := newDrainTestJournal(drainTestInstance)
	c := newTestDrainCoordinator(t, j)

	st, err := c.Start(drainTestInstance, drainTestPair("target-1"), drainstate.Pair{}, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	opID := st.OperationID
	const owner, process = "project:/w", "boot-1/e1"
	gen, _, err := c.RegisterOwner(drainTestInstance, owner, "worker child", process)
	if err != nil {
		t.Fatalf("register the owner: %v", err)
	}
	ack := drainOwnerAck{DrainID: opID, Owner: owner, Generation: gen, Process: process, Gate: drainGateWaiting, Running: 1}
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("record the turn: %v", err)
	}
	if _, err := c.SealOwners(drainTestInstance); err != nil {
		t.Fatalf("seal the owner set: %v", err)
	}

	// An effect admitted while the turn runs is a reservation the activation
	// cannot commit over.
	res, _, err := c.ReserveBridge(drainTestInstance, bridgeEffectOwnerPrefix+"publish/item")
	if err != nil {
		t.Fatalf("a publish while the turn holds the drain: %v", err)
	}
	if _, err := c.TryActivate(drainTestInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("activation over an admitted bridge effect = %v, want ErrDrainNotReady", err)
	}
	if _, err := c.CompleteReservation(drainTestInstance, res.ID); err != nil {
		t.Fatalf("release the publish: %v", err)
	}

	// The turn ends. From here the activation may commit, and the barrier holds
	// its write while an admission attempt arrives.
	ack.Gate, ack.Running = drainGateSealed, 0
	if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
		t.Fatalf("record the sealed gate: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	j.holdSaves(func(next drainstate.Record) {
		if next.Phase != drainstate.PhaseActivating {
			return
		}
		once.Do(func() {
			close(entered)
			<-release
		})
	})

	activated := make(chan error, 1)
	go func() {
		_, err := c.TryActivate(drainTestInstance, opID, "target-1")
		activated <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the activation commit never reached the journal")
	}

	admitted := make(chan error, 1)
	go func() {
		_, _, err := c.ReserveBridge(drainTestInstance, bridgeEffectOwnerPrefix+"publish/later")
		admitted <- err
	}()
	select {
	case err := <-admitted:
		t.Fatalf("a bridge effect was admitted while the activation commit was in flight: %v", err)
	case <-time.After(100 * time.Millisecond):
		// Still waiting for the commit: the decision and the commit are one lock.
	}

	close(release)
	if err := <-activated; err != nil {
		t.Fatalf("activation: %v", err)
	}
	if err := <-admitted; !errors.Is(err, ErrDrainGateClosed) {
		t.Fatalf("a bridge effect behind a committed activation = %v, want ErrDrainGateClosed", err)
	}
	if phase := j.phase(); phase != drainstate.PhaseActivating {
		t.Fatalf("committed phase = %q, want %q", phase, drainstate.PhaseActivating)
	}
}
