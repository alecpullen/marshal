// web/bridge/factory_collect_no_report_test.go — a collected turn that has
// reported nothing new is not a definite failure.
package bridge

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// collectedTurnEffects serves the recording host at the local host, so a test can
// prove collectWorkerEffect reaches the host's CollectTurn again.
type collectedTurnEffects struct {
	recoveryEffects
	host *recordingFactoryHost
}

func (f *collectedTurnEffects) factoryHosts() map[string]factoryHost {
	return map[string]factoryHost{factoryHostLocal: f.host}
}

// noReportFixture journals an item whose newest effect is a dispatched implement
// turn the recovery pass collected: the turn_collecting event is journalled and
// the item is back in the state its step runs in.
func noReportFixture(t *testing.T) (*FactoryStore, *FactoryController, *recordingFactoryHost, FactoryItem, FactoryEffect) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 12, 17, 13, 38, 0, 0, time.UTC)
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}
	item, err := s.Update(created.ID, "collecting", created.Version, json.RawMessage(`{"collecting":true}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		factoryDecision(dst, "recovery", "factory effect outcome uncertain: context canceled", now)
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0],
			TurnID: "turn-1", PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	host := &recordingFactoryHost{}
	effects := &collectedTurnEffects{
		recoveryEffects: recoveryEffects{observation: FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}},
		host:            host,
	}
	c := NewFactoryController(s, effects, func() time.Time { return now })
	next, err := c.collectTurn(item, item.Effects[0])
	if err != nil {
		t.Fatal(err)
	}
	return s, c, host, next, next.Effects[len(next.Effects)-1]
}

// TestCollectedTurnWithNoNewReportStaysDispatched: a restart-collected turn
// that has reported nothing new proved nothing, so it stays dispatched, raises
// no decision, and the next pass collects the same turn again.
func TestCollectedTurnWithNoNewReportStaysDispatched(t *testing.T) {
	s, c, host, item, e := noReportFixture(t)
	c.applyCollected(item, e, FactoryOutcome{}, fmt.Errorf("%w: no new final report in turn", ErrFactoryInvalidResult))

	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "dispatched" {
		t.Fatalf("the effect = %+v, want it left dispatched", last)
	}
	if got.Decision != nil {
		t.Fatalf("the collection that proved nothing raised a decision: %+v", got.Decision)
	}
	if want := factoryStateAfterRecovery(last); got.State != want || got.State == "recovering" {
		t.Fatalf("state = %q, want the step's own %q", got.State, want)
	}
	if factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("the collection was journalled as a failure: %+v", got.History)
	}
	if factoryCollectFailed(got, last) {
		t.Fatal("factoryCollectFailed = true, want the turn collectable again")
	}

	// The recovery pass collects the same turn again: the journal still says
	// the turn is the one being collected, and no collection failed.
	if _, handled := c.collectWorkerEffect(got, last); !handled {
		t.Fatal("the recovery pass did not collect the turn again")
	}
	awaitCollector(t, c, last.ID)
	collected := false
	for _, call := range host.calls {
		if call == "CollectTurn" {
			collected = true
		}
	}
	if !collected {
		t.Fatalf("the host was never asked to collect the turn again: %v", host.calls)
	}
}

// TestCollectFailedStillBlocksADefiniteFailure: any other invalid result is
// still a failed collection — the effect becomes uncertain, the failure is
// journalled and the person's recovery decision stands — and a later pass does
// not collect the same turn again.
func TestCollectFailedStillBlocksADefiniteFailure(t *testing.T) {
	s, c, host, item, e := noReportFixture(t)
	c.applyCollected(item, e, FactoryOutcome{}, fmt.Errorf("%w: report rejected", ErrFactoryInvalidResult))

	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("effect = %+v, want uncertain", last)
	}
	if !factoryHistoryHas(got, "turn_collecting_failed") {
		t.Fatalf("no turn_collecting_failed event: %+v", got.History)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want a recovery decision", got.Decision)
	}
	if !factoryCollectFailed(got, last) {
		t.Fatal("factoryCollectFailed = false, want the failed collection remembered")
	}
	if _, handled := c.collectWorkerEffect(got, last); !handled {
		t.Fatal("the recovery pass did not treat the failed collection as already handled")
	}
	for _, call := range host.calls {
		if call == "CollectTurn" {
			t.Fatalf("the turn was collected again after its collection failed: %v", host.calls)
		}
	}
}
