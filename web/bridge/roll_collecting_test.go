// web/bridge/roll_collecting_test.go — a factory worker held in a turn its
// item is still collecting says so, and it rolls once the settlement completes
// the step.
package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestRollWaitingNamesEndedCollection: while the item's journal says the newest
// effect is collecting a turn that ended without a report, the stale agent's
// entry in rolling says so instead of waiting for its step.
func TestRollWaitingNamesEndedCollection(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-time.Hour))

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "collecting-turn", created.Version, json.RawMessage(`{"collecting":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{w}
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched", Round: 1,
			ApprovalRevision: 1, WorkerRole: "implementer", Worker: &dst.Workers[0],
			TurnID: "turn-1", PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
		}}
		dst.History = []FactoryEvent{{At: now, Kind: "turn_collecting", EffectID: "implement-1", Message: factoryTurnCollectingReason}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if factoryCollectingTurn(item) == "" {
		t.Fatal("the journal does not read as collecting a turn that ended")
	}
	f.SetFactoryController(NewFactoryController(s, &recoveryEffects{}, time.Now))

	a, ok := f.ws.Agent("a1")
	if !ok {
		t.Fatal("the fixture's agent is not in the workspace")
	}
	a.FactoryItemID = item.ID
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	rt, err := f.runtimeForAgent("a1")
	if err != nil {
		t.Fatal(err)
	}

	if got := f.rollWaiting(a, rt, now); got != rollWaitingCollecting {
		t.Fatalf("rollWaiting = %q, want %q (not %q)", got, rollWaitingCollecting, rollWaitingStep)
	}
	if rollWaitingCollecting != "collecting a turn that has ended" {
		t.Fatalf("rollWaitingCollecting = %q, want the operator's words for the collection", rollWaitingCollecting)
	}
	// The stale agent's entry in rolling says it is collecting the turn.
	status := f.rollingStatus(now)
	if len(status) != 1 || status[0].AgentID != "a1" {
		t.Fatalf("rolling status = %+v, want a1", status)
	}
	if status[0].Waiting != rollWaitingCollecting {
		t.Errorf("the stale agent's waiting = %q, want %q", status[0].Waiting, rollWaitingCollecting)
	}
}

// TestStaleWorkerRollsAfterEndedTurnSettles: an item whose worker runs an
// older build, with an ended no-report collected turn. While the step is
// dispatched parkStaleWorker leaves the worker alone; after Task 1's settlement
// returns the step to a retry and the re-dispatched step completes, the item is
// at a step boundary and parkStaleWorker parks the stale worker.
func TestStaleWorkerRollsAfterEndedTurnSettles(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	effect := FactoryEffect{
		ID: "implement-1", Kind: "implement", Status: "dispatched", Round: 1,
		ApprovalRevision: 1, WorkerRole: "implementer", Worker: &w,
		TurnID: "turn-1", PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
	}
	item := staleWorkerItem(t, f, s, w, effect)
	latest := storeItem(t, s, item.ID)
	item, err := s.Update(latest.ID, "shape-round", latest.Version, json.RawMessage(`{"round":true}`), func(dst *FactoryItem) error {
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", StartedAt: time.Now()}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
	settledEffect := item.Effects[len(item.Effects)-1]

	// The step is still in flight: the item has not reached a boundary.
	if parked, err := c.parkStaleWorker(context.Background(), item, obs); err != nil || parked {
		t.Fatalf("parkStaleWorker with the step in flight = %v, %v, want it left alone", parked, err)
	}

	// Task 1 settles the ended turn through the stall re-dispatch: the step
	// returns to prepared with one retry, no decision raised.
	c.applyCollected(item, settledEffect, FactoryOutcome{},
		fmt.Errorf("%w: no new final report in turn", ErrFactoryTurnEndedNoReport))
	retried, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := retried.Effects[len(retried.Effects)-1]
	if last.Status != "prepared" || last.StallRetries != 1 {
		t.Fatalf("the ended turn left the step %q with %d retries, want prepared for one retry", last.Status, last.StallRetries)
	}
	if retried.Decision != nil {
		t.Fatalf("the ended turn raised a decision: %+v", retried.Decision)
	}

	// The re-dispatched step runs and completes: the item reaches its step
	// boundary.
	completed, err := CompleteFactoryEffect(retried, effect.ID, FactoryOutcome{
		EffectID: effect.ID, Confirmed: true,
		Report:  &FactoryReport{OperationID: effect.ID, Outcome: "complete", Summary: "the re-dispatched step completed"},
		HeadSHA: "head", TreeSHA: "tree",
	}, time.Now())
	if err != nil {
		t.Fatalf("CompleteFactoryEffect: %v", err)
	}
	item, err = s.Update(retried.ID, "redispatch-completed", retried.Version, json.RawMessage(`{"completed":true}`), func(dst *FactoryItem) error {
		*dst = completed
		dst.Version = retried.Version
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if last := item.Effects[len(item.Effects)-1]; last.Status != "completed" {
		t.Fatalf("the re-dispatched step left the effect %q, want completed", last.Status)
	}

	parked, err := c.parkStaleWorker(context.Background(), item, obs)
	if err != nil {
		t.Fatalf("parkStaleWorker: %v", err)
	}
	if !parked {
		t.Fatal("parkStaleWorker did not park the stale worker after the re-dispatched step completed")
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	park := got.Effects[len(got.Effects)-1]
	if park.Kind != "park" {
		t.Fatalf("the last effect = %q, want the park the boundary journals", park.Kind)
	}
	if park.Worker == nil || park.Worker.AgentID != w.AgentID {
		t.Fatalf("the park names worker %+v, want %s", park.Worker, w.AgentID)
	}
	if park.ResumeTo == "" {
		t.Fatal("the park names no step to resume into")
	}
	if park.ResumeTo == "park" || park.ResumeTo == "resume" {
		t.Fatalf("the park names %q to resume into, want the step that follows the re-dispatch", park.ResumeTo)
	}
	if strings.TrimSpace(park.ResumeTo) == "" {
		t.Fatal("the park's ResumeTo is blank")
	}
}
