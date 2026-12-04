package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// parkedGitFactoryWorker is a factory implementer as the bridge holds it after
// a park: a git-sourced agent with a real checkout under <state>/work/<id>, a
// saved session, no live runtime, FactoryParked recorded, and an item in a
// live state that lists it as its worker. It returns the fleet, the agent id,
// the checkout, and the factory store, so a test can close the item.
func parkedGitFactoryWorker(t *testing.T) (*Fleet, string, string, *FactoryStore, FactoryItem) {
	t.Helper()
	f := testFleetWithStateAndGate(t, gateResult{OK: true})
	id := spawnGitAgent(t, f)
	tree := workspaceDirFor(f.stateDir, id)
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatalf("the worker's checkout was not created: %v", err)
	}
	// Park detaches the runtime and keeps the tree; Pause is the same release.
	if err := f.Pause(id); err != nil {
		t.Fatalf("park the worker's runtime: %v", err)
	}

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	item, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.ws.Agent(id)
	worker := FactoryWorker{AgentID: id, SessionID: a.SessionID, Role: "implementer", SpawnEffectID: "spawn", Parked: true}
	item, err = s.Update(item.ID, "park", item.Version, json.RawMessage(`{"kind":"park"}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{worker}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.SetFactoryController(NewFactoryController(s, &recoveryEffects{}, time.Now))

	a.FactoryItemID, a.FactoryRole, a.FactorySpawnEffectID = item.ID, worker.Role, worker.SpawnEffectID
	a.FactoryParked = true
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	return f, id, tree, s, item
}

// TestFactoryParkedWorkerCheckoutSurvivesASessionRead reproduces the loss of a
// parked implementer's checkout on alec-strix (item 3d5b6c6a, agent
// c09b59d8): the Studio opened the parked worker's transcript, its session
// routes resolved the agent id through RuntimeForSession, which started a
// runtime for the persisted record, and when that runtime's saved session
// would not load the failure path retired the agent — stopAgent — which
// removed <state>/work/<id>. The factory's later resume then found no checkout.
func TestFactoryParkedWorkerCheckoutSurvivesASessionRead(t *testing.T) {
	f, id, tree, _, _ := parkedGitFactoryWorker(t)
	var starts atomic.Int32
	f.newRuntime = func(Agent) (*Child, error) {
		starts.Add(1)
		// The runtime the read starts cannot load the saved session, as the
		// child that exited during its handshake could not.
		return &Child{Transport: &captureTransport{errs: map[string]*rpcError{
			"session/load": {Code: -32603, Message: "internal error"},
		}}}, nil
	}
	srv := NewServer(f)

	for _, path := range []string{
		"/api/sessions/" + id + "/stack",
		"/api/sessions/" + id + "/roster",
		"/api/agents/" + id + "/diff",
	} {
		resp := doReq(t, srv, http.MethodGet, path, nil, nil)
		if resp.Code < 400 {
			t.Fatalf("GET %s on a parked factory worker answered %d %s", path, resp.Code, resp.Body.String())
		}
	}

	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatalf("a session read removed the parked factory worker's checkout: %v", err)
	}
	if n := starts.Load(); n != 0 {
		t.Fatalf("a session read started %d runtimes for a parked factory worker; only its item may start it", n)
	}
	if n, _ := f.slots.stats(); n != 0 {
		t.Fatalf("a session read left %d slots held", n)
	}
}

// TestFactoryParkedWorkerIsNotUnparkedByASessionRead pins the other half of
// the incident: a read whose runtime does start leaves the parked worker with
// a live runtime the factory never asked for, still recorded as parked, so the
// factory's own resume then refuses it.
func TestFactoryParkedWorkerIsNotUnparkedByASessionRead(t *testing.T) {
	f, id, tree, _, _ := parkedGitFactoryWorker(t)
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{
			"session/load": json.RawMessage(`{}`),
		}}}, nil
	}
	srv := NewServer(f)
	resp := doReq(t, srv, http.MethodGet, "/api/sessions/"+id+"/stack", nil, nil)
	if resp.Code != http.StatusConflict {
		t.Fatalf("GET stack on a parked factory worker: %d %s, want 409", resp.Code, resp.Body.String())
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		t.Fatal("a session read started the parked factory worker's runtime")
	}
	if err := f.Resume(context.Background(), id); err != nil {
		t.Fatalf("the factory's resume after a session read: %v", err)
	}
	if a, _ := f.ws.Agent(id); a.FactoryParked {
		t.Fatal("resume did not clear the parked flag")
	}
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatalf("checkout lost: %v", err)
	}
}

// TestFactoryOwnedWorkerCheckoutIsRemovedOnlyWhenItsItemRetiresIt holds the
// rule at the one place a tree is removed: retiring an agent whose live item
// still owns it stops its compute and keeps its checkout, and once the item
// has closed, the operator's discard removes it as for any git agent.
func TestFactoryOwnedWorkerCheckoutIsRemovedOnlyWhenItsItemRetiresIt(t *testing.T) {
	f, id, tree, s, item := parkedGitFactoryWorker(t)
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{
			"session/load": json.RawMessage(`{}`),
		}}}, nil
	}
	if err := f.Resume(context.Background(), id); err != nil {
		t.Fatalf("resume: %v", err)
	}

	f.stopAgent(id)
	if _, err := os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatalf("stopAgent removed a checkout its live factory item still owns: %v", err)
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		t.Fatal("stopAgent left the runtime live")
	}

	if _, err := s.Update(item.ID, "close", item.Version, json.RawMessage(`{"kind":"close"}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	resp := doReq(t, NewServer(f), http.MethodPost, "/api/agents/"+id+"/discard", nil, nil)
	if resp.Code >= 400 {
		t.Fatalf("discard after the item closed: %d %s", resp.Code, resp.Body.String())
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("discard after the item closed kept the checkout: %v", err)
	}
	if _, ok := f.ws.Agent(id); ok {
		t.Fatal("discard kept the agent record")
	}
}
