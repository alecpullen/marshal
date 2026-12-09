package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// restartedHostWorker is a factory item whose implementer is a host process the
// daemon restart took with it: the agent record is unparked and keeps its saved
// session and its checkout, the fleet holds no runtime and no slot for it, and
// the item's journal ends in last. It is the state a self-restart leaves an
// idle worker in, between effects or while its item waits for a person.
func restartedHostWorker(t *testing.T, last FactoryEffect) (*Fleet, *FactoryStore, FactoryItem, FactoryWorker, string) {
	t.Helper()
	f, w, _, root := parkedFixture(t, json.RawMessage(`{}`), nil)
	f.git = nil // the retained checkout is a fixture, not a repository
	if err := os.WriteFile(filepath.Join(root, "work.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.ws.Agent(w.AgentID)
	a.FactoryItemID = i.ID
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	last.WorkerRole = "implementer"
	last.Worker = &w
	i, err = s.Update(i.ID, "prepare-restart", i.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Approvals = loopItem().Approvals
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true}},
			last,
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The restart: the process and its runtime are gone, and with them the slot.
	f.mu.Lock()
	rt := f.runtimes[w.AgentID]
	delete(f.runtimes, w.AgentID)
	delete(f.sessionAgent, w.SessionID)
	f.mu.Unlock()
	rt.child.Stop()
	f.slots.release()
	return f, s, i, w, root
}

// reloadableRuntime answers a restored worker's session/load and its idle
// work snapshot, counting the saved sessions it is asked to load. A runtime
// built only to be inspected is never started, so the loads are what say a
// worker was brought back.
func reloadableRuntime(f *Fleet, loads *atomic.Int32, loadErr *rpcError) {
	f.newRuntime = func(Agent) (*Child, error) {
		tr := &captureTransport{results: map[string]json.RawMessage{
			"session/load":     json.RawMessage(`{}`),
			"session/end_work": json.RawMessage(`{}`),
		}, onRequest: func(method string) error {
			if method == "session/load" {
				loads.Add(1)
			}
			return nil
		}}
		if loadErr != nil {
			tr.errs = map[string]*rpcError{"session/load": loadErr}
		}
		return &Child{Transport: tr}, nil
	}
}

func completedImplement() FactoryEffect {
	return FactoryEffect{ID: "implement-1", Kind: "implement", Status: "completed", Round: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true}}
}

func requireCheckout(t *testing.T, root string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(root, "work.txt")); err != nil || string(b) != "kept" {
		t.Fatalf("the worker's checkout did not survive: %q %v", b, err)
	}
}

// TestFactoryRestartRestoresAnIdleHostWorker pins the plan 22 incident: the
// daemon re-executed itself while an implementer sat idle and unparked, its
// last effect completed. Recovery used to find no runtime for it, so the item
// stopped on "previous worker or detached work remains unconfirmed" until an
// operator attested. The worker's session is restored instead, the observation
// confirms it idle, and the item is not put into recovery.
func TestFactoryRestartRestoresAnIdleHostWorker(t *testing.T) {
	ctx := context.Background()
	f, s, i, w, root := restartedHostWorker(t, completedImplement())
	var loads atomic.Int32
	reloadableRuntime(f, &loads, nil)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	if err := c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(i.ID)
	if got.State == "recovering" || got.Decision != nil {
		t.Fatalf("an idle host worker put its item into recovery: state=%s decision=%+v", got.State, got.Decision)
	}
	for _, h := range got.History {
		if h.Kind == "recovery" {
			t.Fatalf("recovery was journaled: %+v", h)
		}
	}
	if got.Effects[len(got.Effects)-1].Status != "completed" {
		t.Fatalf("restoring the worker rewrote its last effect: %+v", got.Effects)
	}
	if loads.Load() == 0 {
		t.Fatal("the saved session was never loaded")
	}
	rt, err := f.runtimeForAgent(w.AgentID)
	if err != nil {
		t.Fatalf("the worker has no runtime after recovery: %v", err)
	}
	if rt.sessionID != w.SessionID {
		t.Fatalf("the worker is on session %q, want the saved %q", rt.sessionID, w.SessionID)
	}
	if n, _ := f.slots.stats(); n != 1 {
		t.Fatalf("slots held = %d, want the one the restored worker holds", n)
	}
	if a, _ := f.ws.Agent(w.AgentID); a.FactoryParked || a.SessionID != w.SessionID {
		t.Fatalf("the agent record changed: %+v", a)
	}
	requireCheckout(t, root)

	// The next step proceeds on the confirmed observation: the item derives its
	// publish rather than stopping.
	obs, err := c.effects.Observe(ctx, got)
	if err != nil || !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || !obs.WorkIdle {
		t.Fatalf("the restored worker is not confirmed idle: %+v %v", obs, err)
	}
	_, e, err := AdvanceFactory(got, obs, time.Now())
	if err != nil || e == nil || e.Kind != "publish" {
		t.Fatalf("next step: %+v %v", e, err)
	}
}

// TestFactoryRestartLeavesAnInFlightEffectToRecovery is the safety half: a
// worker whose last effect was dispatched or uncertain may have had a turn
// running, whose outcome nobody knows. It is never restored, so no runtime
// claims it, and the existing recovery decision stands.
func TestFactoryRestartLeavesAnInFlightEffectToRecovery(t *testing.T) {
	for _, status := range []string{"dispatched", "uncertain"} {
		t.Run(status, func(t *testing.T) {
			ctx := context.Background()
			f, s, i, w, root := restartedHostWorker(t, FactoryEffect{ID: "implement-1", Kind: "implement", Status: status, Round: 1})
			var loads atomic.Int32
			reloadableRuntime(f, &loads, nil)
			c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

			if err := c.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			got, _ := s.Get(i.ID)
			if got.State != "recovering" || got.Decision == nil || got.Decision.Kind != "recovery" {
				t.Fatalf("an in-flight effect was not left to recovery: state=%s decision=%+v", got.State, got.Decision)
			}
			if loads.Load() != 0 {
				t.Fatalf("the saved session was loaded %d times for a worker whose turn outcome is unknown", loads.Load())
			}
			if _, err := f.runtimeForAgent(w.AgentID); err == nil {
				t.Fatal("a runtime was left for a worker whose turn outcome is unknown")
			}
			requireCheckout(t, root)
		})
	}
}

// TestFactoryRestartFailedRestoreKeepsTheCheckoutAndRecovers covers a saved
// session that will not load: only the compute the restore started is stopped,
// the checkout stays, no slot leaks, and the item takes the existing recovery
// decision instead of crashing or retrying.
func TestFactoryRestartFailedRestoreKeepsTheCheckoutAndRecovers(t *testing.T) {
	ctx := context.Background()
	f, s, i, w, root := restartedHostWorker(t, completedImplement())
	var loads atomic.Int32
	reloadableRuntime(f, &loads, &rpcError{Code: -32603, Message: "internal error"})
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	if err := c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(i.ID)
	if got.State != "recovering" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("a failed restore did not fall back to recovery: state=%s decision=%+v", got.State, got.Decision)
	}
	if loads.Load() == 0 {
		t.Fatal("the restore was never attempted")
	}
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		t.Fatal("the failed restore left a runtime behind")
	}
	if n, _ := f.slots.stats(); n != 0 {
		t.Fatalf("the failed restore leaked %d slots", n)
	}
	a, ok := f.ws.Agent(w.AgentID)
	if !ok || a.FactoryParked || a.SessionID != w.SessionID {
		t.Fatalf("the failed restore changed the agent record: %+v %v", a, ok)
	}
	requireCheckout(t, root)
}

// TestFactoryRestartDoesNotRestoreWithoutASlot keeps the daemon's start-up from
// blocking: with no free slot the worker is left to the recovery decision.
func TestFactoryRestartDoesNotRestoreWithoutASlot(t *testing.T) {
	ctx := context.Background()
	f, s, i, w, root := restartedHostWorker(t, completedImplement())
	var loads atomic.Int32
	reloadableRuntime(f, &loads, nil)
	if err := f.slots.acquire(ctx); err != nil { // the limit is one, now taken
		t.Fatal(err)
	}
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
	done := make(chan error, 1)
	go func() { done <- c.Recover(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovery blocked waiting for a slot")
	}
	got, _ := s.Get(i.ID)
	if got.State != "recovering" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("state=%s decision=%+v", got.State, got.Decision)
	}
	if loads.Load() != 0 {
		t.Fatal("a session was loaded without a slot")
	}
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		t.Fatal("a runtime exists without a slot")
	}
	requireCheckout(t, root)
}

// TestFactoryRestartLeavesAnAttestedEffectToItsFreshResume keeps the worker an
// operator attested as stopped unrestored: the fresh resume that follows opens
// a new session and refuses a live runtime, so restoring the old session here
// would break that retry.
func TestFactoryRestartLeavesAnAttestedEffectToItsFreshResume(t *testing.T) {
	ctx := context.Background()
	attested := FactoryEffect{ID: "implement-1", Kind: "implement", Status: "completed", Round: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Error: "operator attested previous worker stopped: a1; gone"}}
	f, s, i, w, root := restartedHostWorker(t, attested)
	if _, err := s.Update(i.ID, "attested", i.Version, json.RawMessage(`{"kind":"attest"}`), func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "operator_attestation", EffectID: "implement-1"})
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var loads atomic.Int32
	reloadableRuntime(f, &loads, nil)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
	if err := c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if loads.Load() != 0 {
		t.Fatal("an attested worker's saved session was loaded")
	}
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		t.Fatal("an attested worker has a runtime")
	}
	requireCheckout(t, root)
}
