package bridge

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// The drain's kind (fast restart, R3): a pair that can drive the agents already
// running hands over, and anything else takes the full drain with a reason. The
// fixtures here are the coordinator's own — the facts are injected, so these are
// about the decision and not about how a fleet finds its agents.

// agentFacts is a mutable set of live agents one coordinator reads. The
// coordinator reads it under its own lock, so the set is replaced under a mutex
// the fixture owns; tests that change it mid-operation use set.
type agentFacts struct {
	mu    sync.Mutex
	facts []drainAgentFact
}

func (a *agentFacts) set(facts ...drainAgentFact) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.facts = append([]drainAgentFact(nil), facts...)
}

func (a *agentFacts) get() []drainAgentFact {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]drainAgentFact(nil), a.facts...)
}

// socketAgent is one agent whose control channel outlives the daemon and whose
// build speaks level.
func socketAgent(name string, level int) drainAgentFact {
	return drainAgentFact{Name: name, SocketServed: true, ControlLevel: level}
}

// pipeAgent is one agent on the stdio fallback: the re-exec closes its pipe, so
// a hand-over would end the very work it exists to preserve.
func pipeAgent(name string) drainAgentFact {
	return drainAgentFact{Name: name}
}

// controlPair is a target pair that names the levels a hand-over decision reads:
// the level its bridge speaks and the oldest agent level it drives.
func controlPair(id string, level, accepts int) drainstate.Pair {
	pair := drainTestPair(id)
	pair.ControlLevel = level
	pair.AcceptsControlLevel = accepts
	return pair
}

// newHandoverCoordinator builds a coordinator whose agents are the fixture's.
func newHandoverCoordinator(t *testing.T, journal drainJournal, agents *agentFacts) *drainCoordinator {
	t.Helper()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    journal,
		InstanceID: drainTestInstance,
		BootID:     "boot-1",
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
		Agents:     agents.get,
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// startHandoverDrain records one request for target and fails the test if the
// record was refused.
func startHandoverDrain(t *testing.T, c *drainCoordinator, target drainstate.Pair) contract.DrainStatus {
	t.Helper()
	st, err := c.Start(drainTestInstance, target, drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	if st.OperationID == "" {
		t.Fatalf("the drain was not recorded: %+v", st)
	}
	return st
}

// TestCompatiblePairWithSocketAgentsIsHandover is the hand-over's own case: every
// live agent is socket-served and the staged bridge drives the level each one
// speaks, so the drain can end without waiting for their work.
func TestCompatiblePairWithSocketAgentsIsHandover(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1), socketAgent("worker-b", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	st := startHandoverDrain(t, c, controlPair("pair-handover", 1, 1))
	if got, want := st.Kind, contract.DrainKindHandover; got != want {
		t.Fatalf("kind = %q, want %q (full reason %q)", got, want, st.FullReason)
	}
	if st.FullReason != "" {
		t.Fatalf("a hand-over reported a full reason: %q", st.FullReason)
	}

	// A bridge that drives agents back to an older level hands over to them too:
	// accepting a range is what lets an agent stay on an older build (R4).
	older := &agentFacts{}
	older.set(socketAgent("worker-a", 1))
	c2 := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), older)
	st2 := startHandoverDrain(t, c2, controlPair("pair-range", 2, 1))
	if got, want := st2.Kind, contract.DrainKindHandover; got != want {
		t.Fatalf("kind = %q, want %q for a pair that drives agent level 1 (full reason %q)", got, want, st2.FullReason)
	}
}

// TestIncompatiblePairIsFullWithReason covers both halves of "cannot drive it":
// an agent older than the pair drives, and an agent newer than it speaks. Each is
// a full drain, and the reason names the agent, because "the pair is not
// compatible" leaves an operator with nothing to check.
func TestIncompatiblePairIsFullWithReason(t *testing.T) {
	t.Run("an agent older than the pair drives", func(t *testing.T) {
		agents := &agentFacts{}
		agents.set(socketAgent("legacy-worker", 1), socketAgent("current-worker", 3))
		c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

		st := startHandoverDrain(t, c, controlPair("pair-strict", 3, 2))
		if got, want := st.Kind, contract.DrainKindFull; got != want {
			t.Fatalf("kind = %q, want %q", got, want)
		}
		if !strings.Contains(st.FullReason, "legacy-worker") {
			t.Fatalf("full reason = %q, want it to name the agent that is too old", st.FullReason)
		}
	})

	t.Run("an agent newer than the pair speaks", func(t *testing.T) {
		agents := &agentFacts{}
		agents.set(socketAgent("ahead-worker", 4))
		c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

		st := startHandoverDrain(t, c, controlPair("pair-old-daemon", 2, 1))
		if got, want := st.Kind, contract.DrainKindFull; got != want {
			t.Fatalf("kind = %q, want %q", got, want)
		}
		if !strings.Contains(st.FullReason, "ahead-worker") {
			t.Fatalf("full reason = %q, want it to name the agent the pair is too old for", st.FullReason)
		}
	})

	t.Run("an agent that reports no level", func(t *testing.T) {
		agents := &agentFacts{}
		agents.set(socketAgent("unknown-worker", 0))
		c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

		st := startHandoverDrain(t, c, controlPair("pair-known", 1, 1))
		if got, want := st.Kind, contract.DrainKindFull; got != want {
			t.Fatalf("kind = %q, want %q", got, want)
		}
		if !strings.Contains(st.FullReason, "unknown-worker") {
			t.Fatalf("full reason = %q, want it to name the agent with no level", st.FullReason)
		}
	})
}

// TestPairWithoutLevelsIsNotHandover is the record written before this plan took
// effect: a target whose bridge names no control level. It cannot be shown to
// drive anything, so it is a full drain — silence is never read as compatibility.
func TestPairWithoutLevelsIsNotHandover(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	// drainTestPair names no levels, which is exactly what a pre-plan record
	// carries.
	st := startHandoverDrain(t, c, drainTestPair("pair-staged-before"))
	if got, want := st.Kind, contract.DrainKindFull; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}
	if !strings.Contains(st.FullReason, "names no daemon–agent control level") {
		t.Fatalf("full reason = %q, want it to say the pair names no level", st.FullReason)
	}
}

// TestPipeAgentMakesTheDrainFull is the other half of Decision 2: a live agent on
// the stdio fallback cannot be reattached to, so the drain waits for it. The
// reason names it rather than saying "incompatible", because that is the thing an
// operator has to look at.
func TestPipeAgentMakesTheDrainFull(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("socket-worker", 1), pipeAgent("pipe-worker"))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	st := startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	if got, want := st.Kind, contract.DrainKindFull; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}
	if !strings.Contains(st.FullReason, "pipe-worker") {
		t.Fatalf("full reason = %q, want it to name the agent that is not socket-served", st.FullReason)
	}
	if strings.Contains(st.FullReason, "socket-worker") {
		t.Fatalf("full reason = %q, want it not to blame the socket-served agent", st.FullReason)
	}
}

// TestPipeAgentStartedDuringTheDrainTurnsItFull is the recomputation Decision 2
// requires: the kind follows the work, not the request. A drain asked for over
// socket-served agents is a hand-over until an agent starts on the pipe fallback,
// and from that moment it is full — the record says so, and the status an
// operator reads says so before the next transition.
func TestPipeAgentStartedDuringTheDrainTurnsItFull(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	st := startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	if got, want := st.Kind, contract.DrainKindHandover; got != want {
		t.Fatalf("kind at the request = %q, want %q", got, want)
	}
	if got := c.rec.Kind; got != drainstate.KindHandover {
		t.Fatalf("recorded kind = %q, want %q", got, drainstate.KindHandover)
	}

	// A fallback agent appears while the drain waits.
	agents.set(socketAgent("worker-a", 1), pipeAgent("late-worker"))

	live := c.Status()
	if got, want := live.Kind, contract.DrainKindFull; got != want {
		t.Fatalf("kind after the fallback agent started = %q, want %q", got, want)
	}
	if !strings.Contains(live.FullReason, "late-worker") {
		t.Fatalf("full reason = %q, want it to name the agent that turned the drain full", live.FullReason)
	}

	// And the record follows at the next transition, so a daemon that restarts
	// reads the same answer this process reported. Sealing the (empty) owner set
	// is such a transition: it commits `draining` and recomputes the kind.
	if _, err := c.SealOwners(drainTestInstance); err != nil {
		t.Fatalf("seal the owner set: %v", err)
	}
	if got := c.rec.Kind; got != drainstate.KindFull {
		t.Fatalf("recorded kind after a transition = %q, want %q", got, drainstate.KindFull)
	}
}

// ---------------------------------------------------------------------------
// What a hand-over waits for (Decision 3).

// ackWaitingOwner registers owner and has it report a closed gate with work still
// running in it — a turn, a watch or a command — carried or not.
func ackWaitingOwner(t *testing.T, c *drainCoordinator, owner string, carried bool) {
	t.Helper()
	process := "proc-" + owner
	gen, _, err := c.RegisterOwner(drainTestInstance, owner, owner, process)
	if err != nil {
		t.Fatalf("register %s: %v", owner, err)
	}
	drainID := c.Status().OperationID
	if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
		DrainID:     drainID,
		Owner:       owner,
		Generation:  gen,
		Process:     process,
		Gate:        drainGateWaiting,
		Running:     1,
		Waiting:     1,
		CarriedOver: carried,
		Detail:      "a turn is running in this agent",
	}); err != nil {
		t.Fatalf("acknowledge %s: %v", owner, err)
	}
}

// sealHandoverOwners declares the owner set complete, which is what the final
// decision needs to know it is deciding over a known set rather than silence.
func sealHandoverOwners(t *testing.T, c *drainCoordinator) {
	t.Helper()
	if _, err := c.SealOwners(drainTestInstance); err != nil {
		t.Fatalf("seal the owner set: %v", err)
	}
}

// activateOne records the one activation attempt and returns its outcome.
func activateOne(c *drainCoordinator) (contract.DrainStatus, error) {
	st := c.Status()
	return c.TryActivate(drainTestInstance, st.OperationID, st.Target.ID)
}

// TestHandoverActivatesWithAWorkerTurnRunning is the whole point of the third
// plan: a worker's turn running inside a socket-served agent does not hold a
// hand-over. The agent acknowledged its gate, so it admits nothing new, and the
// turn keeps running in the process the next daemon reattaches to.
func TestHandoverActivatesWithAWorkerTurnRunning(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	ackWaitingOwner(t, c, "owner-worker-a", true)
	// And the Factory's reservation for that turn: admitted, not yet recorded.
	turn, _, err := c.ReserveCarriedRoot(drainTestInstance, "intake/factory:item-1/effect-1")
	if err != nil {
		t.Fatalf("reserve the worker turn: %v", err)
	}
	if !turn.Carried {
		t.Fatal("the worker turn's reservation is not marked carried")
	}
	sealHandoverOwners(t, c)

	// Both blockers are shown, and both are marked carried over: an operator sees
	// the turn that keeps going.
	st := c.Status()
	if len(st.Blockers) != 2 {
		t.Fatalf("blockers = %+v, want the owner and the turn", st.Blockers)
	}
	for _, b := range st.Blockers {
		if !b.CarriedOver {
			t.Fatalf("blocker %+v is not marked carried over", b)
		}
	}

	after, err := activateOne(c)
	if err != nil {
		t.Fatalf("a hand-over waited for a carried turn: %v (blockers %+v)", err, after.Blockers)
	}
	if got, want := after.Phase, contract.DrainPhaseActivating; got != want {
		t.Fatalf("phase = %q, want %q", got, want)
	}
}

// TestHandoverWaitsForABridgeRunMerge is the other side of Decision 3: a merge
// the bridge is running itself does not move with the agents, so it holds. The
// drain waits for it and then activates.
func TestHandoverWaitsForABridgeRunMerge(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	ackWaitingOwner(t, c, "owner-worker-a", true)
	merge, _, err := c.ReserveBridge(drainTestInstance, bridgeEffectOwnerPrefix+"merge/item-1")
	if err != nil {
		t.Fatalf("reserve the bridge-run merge: %v", err)
	}
	sealHandoverOwners(t, c)

	if _, err := activateOne(c); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("activation = %v, want it refused while a bridge-run merge is outstanding", err)
	}
	st := c.Status()
	if st.Phase == contract.DrainPhaseActivating {
		t.Fatal("a hand-over activated while the bridge was running the merge itself")
	}
	// The merge is shown, and not as carried over: it is exactly what the drain
	// is waiting for.
	found := false
	for _, b := range st.Blockers {
		if b.Owner == merge.ID {
			found = true
			if b.CarriedOver {
				t.Fatalf("the bridge-run merge is marked carried over: %+v", b)
			}
		}
	}
	if !found {
		t.Fatalf("blockers = %+v, want the bridge-run merge", st.Blockers)
	}

	if _, err := c.CompleteReservation(drainTestInstance, merge.ID); err != nil {
		t.Fatalf("complete the merge: %v", err)
	}
	after, err := activateOne(c)
	if err != nil {
		t.Fatalf("the hand-over did not activate once the merge was recorded: %v", err)
	}
	if got, want := after.Phase, contract.DrainPhaseActivating; got != want {
		t.Fatalf("phase = %q, want %q", got, want)
	}
}

// TestHandoverWaitsForABridgeTerminal: an open terminal is the bridge's own
// work, so the owner holding it reports the gate as waiting *without* the carried
// marker. A hand-over waits for it, because a re-exec ends it.
func TestHandoverWaitsForABridgeTerminal(t *testing.T) {
	agents := &agentFacts{}
	agents.set(socketAgent("worker-a", 1))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	ackWaitingOwner(t, c, "owner-worker-a", false)
	sealHandoverOwners(t, c)

	if _, err := activateOne(c); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("activation = %v, want it refused while a terminal is open", err)
	}
	st := c.Status()
	if len(st.Blockers) != 1 || st.Blockers[0].CarriedOver {
		t.Fatalf("blockers = %+v, want the owner holding the terminal, not carried over", st.Blockers)
	}
}

// TestFullDrainStillWaitsForTheTurn is the rule the first version's drain keeps:
// when the pair cannot hand over, the same turn is work the restart ends, so the
// full drain waits for it exactly as it always did — carried markings and all.
func TestFullDrainStillWaitsForTheTurn(t *testing.T) {
	agents := &agentFacts{}
	agents.set(pipeAgent("worker-a"))
	c := newHandoverCoordinator(t, newDrainTestJournal(drainTestInstance), agents)

	st := startHandoverDrain(t, c, controlPair("pair-compatible", 1, 1))
	if got, want := st.Kind, contract.DrainKindFull; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}
	ackWaitingOwner(t, c, "owner-worker-a", true)
	if _, _, err := c.ReserveCarriedRoot(drainTestInstance, "intake/factory:item-1/effect-1"); err != nil {
		t.Fatalf("reserve the worker turn: %v", err)
	}
	sealHandoverOwners(t, c)

	if _, err := activateOne(c); !errors.Is(err, ErrDrainNotReady) {
		t.Fatalf("a full drain activated over a running turn: %v", err)
	}
	// And nothing is shown as carried over, because a full drain carries nothing.
	for _, b := range c.Status().Blockers {
		if b.CarriedOver {
			t.Fatalf("a full drain marked %+v carried over", b)
		}
	}
}
