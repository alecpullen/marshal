package bridge

// A durable restart drain that waited on an owner whose turn had already ended.
//
// On a real host two Factory implementers ran, each in a worktree agent. One
// finished at 13:01; its agent went idle. The drain's status went on saying
// "1 running, a turn in sess_..." for that agent until the other implementer
// finished fifteen minutes later, because an owner's report was refreshed only
// by the final barrier, and the restart sweep returned before the barrier for as
// long as any agent was running.

import (
	"path/filepath"
	"testing"

	"marshal/web/bridge/contract"
)

// staleOwnerFixture is a stuckDrain whose project children are fakes that answer
// the drain gate, so each root is one owner whose turn count a test drives.
type staleOwnerFixture struct {
	*stuckDrain
	gates map[string]*drainGateFake
}

func newStaleOwnerFixture(t *testing.T) *staleOwnerFixture {
	t.Helper()
	s := &staleOwnerFixture{stuckDrain: newStuckDrain(t), gates: map[string]*drainGateFake{}}
	s.f.streamer = (&fakeStreamer{}).start
	s.f.newControl = func() (*Child, error) { return &Child{Transport: newFakeAgent()}, nil }
	s.f.newProjectChild = func(root, socket string) (*Child, error) {
		fa := newFakeAgent()
		gate := &drainGateFake{gate: "drained", serves: true}
		fa.handler = gate.answer
		fa.mu.Lock()
		fa.results["session/files"] = map[string]any{"root": filepath.Clean(root), "entries": []any{}}
		fa.mu.Unlock()
		s.gates[filepath.Clean(root)] = gate
		return &Child{Transport: fa}, nil
	}
	return s
}

// agentOn spawns one agent on its own project root and puts a turn in flight on
// it, in the child's gate and in the fleet's own status.
func (s *staleOwnerFixture) agentOn(t *testing.T, name string) (root, agentID string) {
	t.Helper()
	root = t.TempDir()
	id, err := s.f.Spawn(ctlContext(t), root, SpawnOptions{Name: name, Mode: "edit"})
	if err != nil {
		t.Fatalf("spawn %s: %v", name, err)
	}
	rt, err := s.f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtime for %s: %v", name, err)
	}
	rt.reg.beginTurn(rt.sessionID)
	s.gates[filepath.Clean(root)].set("draining", 1)
	return root, id
}

// endTurn ends the agent's turn in both places a turn is counted.
func (s *staleOwnerFixture) endTurn(t *testing.T, root, agentID string) {
	t.Helper()
	rt, err := s.f.runtimeForAgent(agentID)
	if err != nil {
		t.Fatalf("runtime for %s: %v", agentID, err)
	}
	rt.reg.endTurn(rt.sessionID)
	s.gates[filepath.Clean(root)].set("drained", 0)
}

// TestDrainStopsBlockingOnAnOwnerWhoseTurnEnded is the stale blocker: a turn that
// finished stops counting at the next sweep, not when some other agent's turn
// ends, and the drain activates once the last real work is done.
func TestDrainStopsBlockingOnAnOwnerWhoseTurnEnded(t *testing.T) {
	s := newStaleOwnerFixture(t)
	rootA, agentA := s.agentOn(t, "Factory implementer A")
	rootB, agentB := s.agentOn(t, "Factory implementer B")
	ownerA, ownerB := drainOwnerProject(rootA), drainOwnerProject(rootB)

	s.start()
	blockers := drainBlockers(s.status())
	if blockers[ownerA].Running != 1 || blockers[ownerB].Running != 1 {
		t.Fatalf("blockers = %+v, want one running turn on each owner", blockers)
	}

	// A's turn ends; B's is still running, so the daemon still has a real hold.
	s.endTurn(t, rootA, agentA)
	s.sweep()
	if _, ok := s.restarted(); ok {
		t.Fatal("the drain activated while an agent was still running")
	}
	blockers = drainBlockers(s.status())
	if b, ok := blockers[ownerA]; ok {
		t.Fatalf("the owner whose turn ended still blocks: %+v", b)
	}
	if b := blockers[ownerB]; b.Running != 1 {
		t.Fatalf("the owner still running = %+v, want it to keep blocking", b)
	}

	// B finishes: the drain activates by itself.
	s.endTurn(t, rootB, agentB)
	s.sweep()
	if _, ok := s.restarted(); !ok {
		t.Fatalf("the drain did not activate after the last turn ended; status = %+v", s.status())
	}
	if got := s.status().Phase; got != contract.DrainPhaseActivating {
		t.Fatalf("phase = %q, want %q", got, contract.DrainPhaseActivating)
	}
}
