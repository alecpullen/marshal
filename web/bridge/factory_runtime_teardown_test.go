package bridge

import (
	"context"
	"encoding/json"
	"testing"
)

// seedEgressEntry gives the fleet an egress host holding a policy entry for
// agentID, the state a running factory worker holds in the proxy.
func seedEgressEntry(t *testing.T, f *Fleet, agentID string) *egressHost {
	t.Helper()
	h := newEgressHost(f)
	h.mu.Lock()
	h.agents[agentID] = &egressAgent{token: "tok", policy: EgressAgentPolicy{Token: "tok"}}
	h.mu.Unlock()
	f.egress = h
	return h
}

// A teardown that runs after another path has already dropped the runtime
// and returned its slot must not return a second slot: the pool would report
// a free slot for a worker that is still running.
func TestEndFactoryRuntimeDoesNotDoubleReleaseSlot(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	// Two slots: this worker's and one another running worker holds.
	f.slots = newSlots(2)
	for i := 0; i < 2; i++ {
		if err := f.slots.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	rt := f.runtimes[w.AgentID]
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || rt == nil {
		t.Fatalf("fixture lost the worker: %+v", a)
	}
	// A concurrent teardown — a stop, or a failed resume — dropped the
	// runtime and returned its slot before this one ran.
	delete(f.runtimes, w.AgentID)
	delete(f.sessionAgent, w.SessionID)
	f.slots.release()
	if n, _ := f.slots.stats(); n != 1 {
		t.Fatalf("slots running after the first teardown = %d, want 1 (the other worker)", n)
	}
	if err := f.endFactoryRuntime(rt, a, w); err != nil {
		t.Fatalf("teardown of a runtime already dropped: %v", err)
	}
	// The other worker still runs, so one slot is still taken and one is
	// free: a second release inflates the pool by the other worker's slot.
	if n, _ := f.slots.stats(); n != 1 {
		t.Fatalf("slots running after the second teardown = %d, want 1", n)
	}
	if got := f.slots.available(); got != 1 {
		t.Fatalf("available slots = %d, want 1", got)
	}
}

// Parking or stopping a worker must remove its egress policy, as a failed
// resume already does: the entry otherwise outlives every park/resume cycle.
func TestEndFactoryRuntimeCleansUpEgress(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	h := seedEgressEntry(t, f, w.AgentID)
	rt := f.runtimes[w.AgentID]
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || rt == nil {
		t.Fatalf("fixture lost the worker: %+v", a)
	}
	if err := f.endFactoryRuntime(rt, a, w); err != nil {
		t.Fatal(err)
	}
	if _, still := h.snapshot().Agents[w.AgentID]; still {
		t.Fatalf("worker still in the egress policy: %+v", h.snapshot().Agents)
	}
	if n, _ := f.slots.stats(); n != 0 {
		t.Fatalf("slots running after one teardown = %d, want 0", n)
	}
	if _, held := f.runtimes[w.AgentID]; held {
		t.Fatal("the dropped runtime is still held by the fleet")
	}
	if a, _ := f.ws.Agent(w.AgentID); !a.FactoryParked {
		t.Fatalf("worker not recorded parked: %+v", a)
	}
}
