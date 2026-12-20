package bridge

// Tests for the scheduler's tick throughput: a delegated continuation that
// dispatches must not end the pass.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// throughputEffects is the effects seam the scheduler's tick tests use: every
// observation answers what the test states, and every effect is confirmed. It
// also answers the child projection a delegated continuation asks for and runs
// the continuation itself, so a dispatched continuation settles cleanly.
type throughputEffects struct {
	mu          sync.Mutex
	observation FactoryObservation
	observe     func(item FactoryItem) (FactoryObservation, error)
	executed    []string
}

func (f *throughputEffects) Observe(_ context.Context, i FactoryItem) (FactoryObservation, error) {
	if f.observe != nil {
		return f.observe(i)
	}
	return f.observation, nil
}

func (f *throughputEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	f.executed = append(f.executed, e.Kind)
	f.mu.Unlock()
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}

func (f *throughputEffects) ObserveChildren(_ context.Context, _ FactoryItem, d FactoryDelegatedTurn) (FactoryChildSession, error) {
	children := make([]FactoryChild, 0, len(d.ChildIDs))
	for _, id := range d.ChildIDs {
		children = append(children, FactoryChild{SessionID: d.SessionID, ID: id, Status: "done", Terminal: true})
	}
	return FactoryChildSession{SessionID: d.SessionID, Known: true, Children: children}, nil
}

func (f *throughputEffects) Continue(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{
		EffectID:     e.ID,
		Confirmed:    true,
		Continuation: e.Delegated.ContinuationID,
		Worker:       e.Worker,
		Report:       &FactoryReport{OperationID: e.ID, Outcome: "complete", Summary: "continued"},
	}, nil
}

// ContinuationEvidence is the seam's other half, which c.continuationSeams
// requires before finishContinuation calls Continue. The tick under test never
// reconciles a continuation from evidence; this answers nothing known.
func (f *throughputEffects) ContinuationEvidence(context.Context, FactoryItem, FactoryEffect) (factoryContinuationEvidence, error) {
	return factoryContinuationEvidence{}, nil
}

// delegatedContinuationItem is one item whose newest effect is a dispatched
// delegated turn whose children have settled: advanceDelegated prepares and
// dispatches its continuation on the next tick.
func delegatedContinuationItem(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.Config.TargetBranch = "main"
	req.RequestID = "create-delegated"
	req.Title = "delegated"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "agent-a", SessionID: "s-a", Role: "implementer", SpawnEffectID: "spawn-a"}
	item, err := s.Update(created.ID, "shape-delegated", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-a", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-a", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn-a", Confirmed: true, Worker: &w}},
			{ID: "implement-a", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base",
				Delegated: &FactoryDelegatedTurn{EffectID: "implement-a", WorkerID: w.AgentID, SessionID: w.SessionID, ParentTurnID: "turn:1", ChildIDs: []int64{7}, State: factoryDelegatedWaiting}},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestTickSchedulesOtherItemsAfterDelegatedContinuation proves the pass runs
// to the end of the factory when a delegated continuation dispatches: the
// continuation is dispatched and a queued item beside it starts in the same
// tick.
func TestTickSchedulesOtherItemsAfterDelegatedContinuation(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 2}, ""); err != nil {
		t.Fatalf("two lanes: %v", err)
	}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	f := &throughputEffects{observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	delegating := delegatedContinuationItem(t, s, now)
	other := queueItem(t, c, s, "other", now)
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(delegating.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Delegated == nil || last.Delegated.State != factoryDelegatedDispatched || last.Delegated.ContinuationID == "" {
		t.Fatalf("the delegated continuation was not dispatched: status %s delegated %+v decision %+v history %+v", last.Status, last.Delegated, got.Decision, got.History)
	}
	started, err := s.Get(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(started.Effects) == 0 {
		t.Fatal("the queued item beside a dispatched continuation did not start in the same tick")
	}
	lastOther := started.Effects[len(started.Effects)-1]
	if lastOther.Kind != "spawn" || lastOther.Status == "prepared" {
		t.Fatalf("the queued item's last effect is %s/%s, want its spawn dispatched or completed", lastOther.Kind, lastOther.Status)
	}
}
