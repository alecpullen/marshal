package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// collectShutdownHost is a host whose worker runtime is live and whose turn
// stays running: CollectTurn waits until its context closes, as the worker's
// session reports a running turn for as long as the turn lasts.
type collectShutdownHost struct {
	recordingFactoryHost
	started chan struct{}
}

func (h *collectShutdownHost) CollectTurn(ctx context.Context, _ FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	select {
	case h.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return FactoryOutcome{EffectID: effect.ID}, ctx.Err()
}

// collectShutdownEffects is the controller's effects for a collected turn: the
// only host it serves is collectShutdownHost, at the local host.
type collectShutdownEffects struct {
	host factoryHost
}

func (f *collectShutdownEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

func (f *collectShutdownEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}

func (f *collectShutdownEffects) factoryHosts() map[string]factoryHost {
	return map[string]factoryHost{factoryHostLocal: f.host}
}

// dispatchedCollectItem is a journal item holding a dispatched implement
// effect whose turn the worker's session reports running.
func dispatchedCollectItem(t *testing.T, store *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1", ApprovalRevision: 1}
	item, err := store.Update(created.ID, "dispatch-collect", created.Version, json.RawMessage(`{"dispatch":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{worker}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0],
			TurnID:  "turn-1",
			PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestFactoryCollectorCleanUpLeavesANewerCollectorsCancel proves a collector's
// clean-up removes only its own entry: a newer collector for the same effect
// keeps its cancel and its context is not cancelled by the older one's end.
func TestFactoryCollectorCleanUpLeavesANewerCollectorsCancel(t *testing.T) {
	c := &FactoryController{collectCancels: map[string]*factoryCollector{}}
	olderCtx, olderCancel := context.WithCancel(context.Background())
	newerCtx, newerCancel := context.WithCancel(context.Background())
	defer newerCancel()
	older := &factoryCollector{itemID: "item-1", cancel: olderCancel}
	newer := &factoryCollector{itemID: "item-1", cancel: newerCancel}
	c.collectCancels["op1"] = newer

	c.finishCollector("op1", older)

	if c.collectCancels["op1"] != newer {
		t.Fatal("the older collector's clean-up forgot the newer collector's cancel")
	}
	if newerCtx.Err() != nil {
		t.Fatal("the older collector's clean-up cancelled the newer collector's context")
	}
	if olderCtx.Err() == nil {
		t.Fatal("the older collector's clean-up did not cancel its own context")
	}
}

// TestFactoryQuiesceReturnsWhileACollectedTurnRuns proves a restart's shutdown
// finishes when a turn it is collecting outlives it: a recovery pass leaves a
// collection that is already running for the effect alone, and Quiesce's
// cancellation closes that collection's wait rather than waiting out the turn.
func TestFactoryQuiesceReturnsWhileACollectedTurnRuns(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 12, 17, 2, 22, 0, 0, time.UTC)
	host := &collectShutdownHost{started: make(chan struct{}, 2)}
	c := NewFactoryController(store, &collectShutdownEffects{host: host}, func() time.Time { return now })
	item := dispatchedCollectItem(t, store, now)

	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("first recovery pass: %v", err)
	}
	select {
	case <-host.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the dispatched turn's collection did not start")
	}
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("second recovery pass: %v", err)
	}

	quiesced := make(chan error, 1)
	go func() { quiesced <- c.Quiesce() }()
	select {
	case err := <-quiesced:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Quiesce waited forever on a turn collector")
	}
}
