package bridge

import (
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
