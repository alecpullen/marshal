package bridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

// liveWorkerSpec is one row of a live-item fixture: a worker with a real
// runtime behind it, whose end_work answer the test controls.
type liveWorkerSpec struct {
	agentID   string
	sessionID string
	role      string
	spawnID   string
	// work is what the worker's session/end_work request answers. An empty
	// work answers the known-idle snapshot `{}`.
	work json.RawMessage
	// busy marks the session as running a turn before Observe reads it.
	busy bool
	// workErr makes session/end_work fail, so active work cannot be read.
	workErr bool
}

// liveWorkersFixture builds a fleet whose item has one live (matched,
// unparked) worker per spec, each with its own runtime and registry.
func liveWorkersFixture(t *testing.T, specs ...liveWorkerSpec) (*Fleet, []FactoryWorker, map[string]*captureTransport) {
	t.Helper()
	root := t.TempDir()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: len(specs) + 1}, "")
	t.Cleanup(f.Close)
	workers := make([]FactoryWorker, 0, len(specs))
	transports := map[string]*captureTransport{}
	for _, spec := range specs {
		w := FactoryWorker{AgentID: spec.agentID, SessionID: spec.sessionID, Role: spec.role, SpawnEffectID: spec.spawnID}
		if err := ws.PutAgent(Agent{
			ID: w.AgentID, Project: root, SessionID: w.SessionID, SourceKind: "git",
			FactoryItemID: "i1", FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID,
		}); err != nil {
			t.Fatal(err)
		}
		work := spec.work
		if work == nil {
			work = json.RawMessage(`{}`)
		}
		tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": work}}
		if spec.workErr {
			tr.errs = map[string]*rpcError{"session/end_work": {Code: -32000, Message: "unavailable"}}
		}
		c := &Child{Transport: tr}
		r := NewRegistry(c)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		r.track(w.SessionID, AgentPath(root))
		f.runtimes[w.AgentID] = &agentRuntime{id: w.AgentID, root: root, sessionID: w.SessionID, child: c, reg: r}
		f.sessionAgent[w.SessionID] = w.AgentID
		if err := f.slots.acquire(context.Background()); err != nil {
			t.Fatal(err)
		}
		if spec.busy {
			r.beginTurn(w.SessionID)
		}
		transports[w.AgentID] = tr
		workers = append(workers, w)
	}
	return f, workers, transports
}

// TestFactoryObserveIsTheConjunctionOfItsLiveWorkers pins that the four idle
// flags Observe reports are the conjunction over every live worker: the item is
// idle only when each live worker has a readable runtime, a known idle turn and
// known idle active work.
func TestFactoryObserveIsTheConjunctionOfItsLiveWorkers(t *testing.T) {
	t.Run("a running worker beside an idle one is not turn idle", func(t *testing.T) {
		// The running worker is visited first, so a last-worker-wins
		// assignment would end with the idle worker's true.
		f, workers, _ := liveWorkersFixture(t,
			liveWorkerSpec{agentID: "a-impl", sessionID: "s-impl", role: "implementer", spawnID: "e-impl", busy: true},
			liveWorkerSpec{agentID: "a-rev", sessionID: "s-rev", role: "reviewer", spawnID: "e-rev"},
		)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if !obs.RuntimeKnown || !obs.ActiveWorkKnown || !obs.WorkIdle {
			t.Fatalf("the other flags were lost: %+v", obs)
		}
		if obs.TurnIdle {
			t.Fatalf("one running worker was reported turn idle: %+v", obs)
		}
		if factoryObservationIdle(obs) {
			t.Fatalf("an item with a running worker was reported idle: %+v", obs)
		}
	})

	t.Run("active work that cannot be read on one worker is not known", func(t *testing.T) {
		f, workers, _ := liveWorkersFixture(t,
			liveWorkerSpec{agentID: "a-impl", sessionID: "s-impl", role: "implementer", spawnID: "e-impl"},
			liveWorkerSpec{agentID: "a-rev", sessionID: "s-rev", role: "reviewer", spawnID: "e-rev", workErr: true},
		)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if obs.ActiveWorkKnown || obs.WorkIdle {
			t.Fatalf("an unreadable worker was reported known idle work: %+v", obs)
		}
		if factoryObservationIdle(obs) {
			t.Fatalf("an item with unreadable work was reported idle: %+v", obs)
		}
	})

	t.Run("one live worker keeps its own values", func(t *testing.T) {
		f, workers, _ := liveWorkersFixture(t,
			liveWorkerSpec{agentID: "a-impl", sessionID: "s-impl", role: "implementer", spawnID: "e-impl"},
		)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if !factoryObservationIdle(obs) {
			t.Fatalf("a single live idle worker was not known idle: %+v", obs)
		}
		// The work half still holds: an active job makes it not idle.
		f, workers, _ = liveWorkersFixture(t,
			liveWorkerSpec{agentID: "a-impl", sessionID: "s-impl", role: "implementer", spawnID: "e-impl",
				work: json.RawMessage(`{"items":[{"id":"job"}]}`)},
		)
		obs, err = newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: workers})
		if err != nil {
			t.Fatal(err)
		}
		if !obs.RuntimeKnown || !obs.TurnIdle || !obs.ActiveWorkKnown || obs.WorkIdle {
			t.Fatalf("the live worker's evidence is not what was stated: %+v", obs)
		}
	})

	t.Run("an all-parked item is still all true", func(t *testing.T) {
		f, ws := observerFixture(t)
		implementer := FactoryWorker{AgentID: "a-impl", SessionID: "s-impl", Role: "implementer", SpawnEffectID: "spawn-1"}
		reviewer := FactoryWorker{AgentID: "a-rev", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-2"}
		observerWorker(t, ws, implementer, "i1", true)
		observerWorker(t, ws, reviewer, "i1", true)
		obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{implementer, reviewer}})
		if err != nil {
			t.Fatal(err)
		}
		if !factoryObservationIdle(obs) {
			t.Fatalf("a fully parked item is not known idle: %+v", obs)
		}
	})
}
