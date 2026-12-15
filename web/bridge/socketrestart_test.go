package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// socketProjectFleet is a fleet whose project children are real socket-served
// agents: the test binary re-executed as the fake agent, serving ACP on the
// socket the socket transport gives it.
func socketProjectFleet(t *testing.T, stateDir string) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, os.Args[0], nil, stateDir, Limits{}, "test")
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{
			MarshalBin: os.Args[0],
			Args:       []string{"--viewers", "unix://" + socket},
			Env:        socketAgentEnv(t),
			Socket:     &SocketServeOptions{StateDir: stateDir, Key: root, Version: "test"},
		}, nil
	}
	return f
}

// projectChildRecord is what the fleet recorded for root's child.
func projectChildRecord(t *testing.T, stateDir, root string) agentRecord {
	t.Helper()
	rec, err := readAgentRecord(agentRecordPath(stateDir, root))
	if err != nil {
		t.Fatalf("read the record for %s: %v", root, err)
	}
	return rec
}

// TestReexecKeepsIdleAgentsAndTheNewFleetReattaches pins R1 decision 6: a close
// that is a re-exec detaches a socket-served project child instead of stopping
// it, and the next daemon image on the same state directory reattaches to that
// process. Nothing new is started, so the session the agent holds is still there.
func TestReexecKeepsIdleAgentsAndTheNewFleetReattaches(t *testing.T) {
	stateDir := shortStateDir(t)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	first := socketProjectFleet(t, stateDir)
	pc, err := first.projectChildFor(ctx, root)
	if err != nil {
		t.Fatalf("start the project child: %v", err)
	}
	if pc == nil || pc.child == nil {
		t.Fatal("the project child did not come up")
	}
	before := projectChildRecord(t, stateDir, root)

	// The re-exec's close: detach, not stop.
	first.SetCloseDetaches(true)
	first.Close()

	if !processAlive(before.PID) {
		t.Fatalf("the re-exec's close ended process %d, want it left running", before.PID)
	}
	if _, err := os.Stat(agentRecordPath(stateDir, root)); err != nil {
		t.Fatalf("the re-exec's close removed the record: %v", err)
	}

	// The next image, on the same state directory, reattaches to that process.
	second := socketProjectFleet(t, stateDir)
	t.Cleanup(second.Close)
	pc2, err := second.projectChildFor(ctx, root)
	if err != nil {
		t.Fatalf("reattach to the project child: %v", err)
	}
	if !pc2.ready {
		t.Fatal("the reattached project child is not ready")
	}
	after := projectChildRecord(t, stateDir, root)
	if after.PID != before.PID {
		t.Fatalf("the second fleet started process %d, want the recorded %d", after.PID, before.PID)
	}
	if !processAlive(before.PID) {
		t.Fatalf("the recorded process %d is gone after the reattach", before.PID)
	}
}

// TestPlainStopEndsSocketAgents pins the other half of decision 6: any other
// exit stops a socket-served agent, so a daemon that is stopping leaves no
// orphan behind and nothing to reattach to.
func TestPlainStopEndsSocketAgents(t *testing.T) {
	stateDir := shortStateDir(t)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	f := socketProjectFleet(t, stateDir)
	if _, err := f.projectChildFor(ctx, root); err != nil {
		t.Fatalf("start the project child: %v", err)
	}
	rec := projectChildRecord(t, stateDir, root)

	// A plain stop: no detach requested.
	f.Close()

	waitNotAlive(t, rec.PID)
	if _, err := os.Stat(agentRecordPath(stateDir, root)); !os.IsNotExist(err) {
		t.Fatalf("the record outlived the stop (stat: %v)", err)
	}
	if _, err := os.Stat(agentSocketPath(stateDir, root)); !os.IsNotExist(err) {
		t.Fatalf("the socket outlived the stop (stat: %v)", err)
	}
}

// TestIdleFactoryWorkerIsReattachedNotRestored pins the factory half of R1: a
// host worker whose socket-served agent is still running is reattached to that
// process rather than having its saved session restored on a new one. The
// decision must hold even where a restore would be refused — an item with an
// effect in flight — because the live process still owns the turn.
func TestIdleFactoryWorkerIsReattachedNotRestored(t *testing.T) {
	stateDir := shortStateDir(t)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	f := socketProjectFleet(t, stateDir)
	if _, err := f.projectChildFor(ctx, root); err != nil {
		t.Fatalf("start the project child: %v", err)
	}
	rec := projectChildRecord(t, stateDir, root)
	t.Cleanup(f.Close)

	child := &Child{Socket: &SocketServeOptions{StateDir: stateDir, Key: root}}
	if !f.hostWorkerReattachable(child) {
		t.Fatal("a live recorded agent is not reattachable")
	}

	// An item with an effect in flight cannot be restored, which is exactly the
	// case a live process must still take: the worker kept its turn.
	inFlight := FactoryItem{Effects: []FactoryEffect{{Kind: "turn", Status: "dispatched"}}}
	if factoryHostWorkerRestorable(inFlight) {
		t.Fatal("an item with an effect in flight was reported restorable; the test's premise is wrong")
	}

	// A process that is gone is not reattachable, so the restore path is taken
	// and the item keeps the recovery decision.
	t.Setenv("KEEP", "")
	if err := killProcessGroup(rec.PID); err != nil {
		t.Fatalf("end the agent: %v", err)
	}
	waitNotAlive(t, rec.PID)
	if f.hostWorkerReattachable(child) {
		t.Fatal("a dead recorded agent is still reported reattachable")
	}
}

// TestALiveHostWorkerTakesTheFactoryReattachPath drives reattachFactoryWorker
// itself for a live host worker. A host child carries its socket on the
// per-generation transport rather than on the Containerized/Transport seam, so
// the reattach must not be reached through a container transport: doing that
// refused a running worker as uncertain, which raised a recovery decision for an
// item that had kept its turn.
func TestALiveHostWorkerTakesTheFactoryReattachPath(t *testing.T) {
	stateDir := shortStateDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	f := socketProjectFleet(t, stateDir)
	t.Cleanup(f.Close)
	// A host agent of its own, run the way the production factory would: the
	// test binary as the fake agent, and the socket transport R1 gives it.
	f.newRuntime = func(a Agent) (*Child, error) {
		return &Child{
			MarshalBin: os.Args[0],
			Env:        socketAgentEnv(t),
			Socket:     f.socketOptions(a.ID),
		}, nil
	}

	a := Agent{
		ID: "worker-live", Project: t.TempDir(), SessionID: "sess-live",
		FactoryItemID: "item-live", FactoryRole: "implementer", FactorySpawnEffectID: "fx-live",
		OwnerID: "test", Origin: "test",
	}
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatalf("record the worker's agent: %v", err)
	}

	// The process the previous daemon image left running: started and recorded,
	// then detached by the re-exec, with no runtime of this fleet's own.
	child, err := f.newRuntime(a)
	if err != nil || child == nil {
		t.Fatalf("build the worker's runtime: %v", err)
	}
	if err := child.Start(); err != nil {
		t.Fatalf("start the worker's agent: %v", err)
	}
	rec := projectChildRecord(t, stateDir, a.ID)
	child.Detach()
	if !processAlive(rec.PID) {
		t.Fatalf("the detached process %d is gone", rec.PID)
	}
	// The fake agent is this test's own process, so nothing else ends it: the
	// fleet's runtime is detached if the reattach cannot restore the session,
	// and a survivor would hold the test binary's stderr open.
	t.Cleanup(func() { _ = killProcessGroup(rec.PID) })

	// An effect in flight is exactly the item a restore refuses and a live
	// process must still take.
	item := FactoryItem{ID: "item-live", Effects: []FactoryEffect{{Kind: "turn", Status: "dispatched"}}}
	w := FactoryWorker{AgentID: a.ID, SessionID: a.SessionID, Role: a.FactoryRole, SpawnEffectID: a.FactorySpawnEffectID}
	err = f.reattachFactoryWorker(ctx, item, w)
	if errors.Is(err, ErrFactoryUncertain) {
		t.Fatalf("a live host worker was refused as uncertain: %v", err)
	}
	after := projectChildRecord(t, stateDir, a.ID)
	if after.PID != rec.PID {
		t.Fatalf("the reattach started process %d, want the recorded %d", after.PID, rec.PID)
	}
}
