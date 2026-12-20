package bridge

// Tests for the scheduler's tick throughput: a delegated continuation that
// dispatches must not end the pass, forge observations are prefetched a few at a
// time, and the ready monitor reads the journal's need view.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

// throughputDelegatedContinuationItem is one item whose newest effect is a dispatched
// delegated turn whose children have settled: advanceDelegated prepares and
// dispatches its continuation on the next tick.
func throughputDelegatedContinuationItem(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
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
	delegating := throughputDelegatedContinuationItem(t, s, now)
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

// observingItem is an owned item with a pull request and an effect in flight:
// the closure pass observes it and scheduleItem then returns before deriving
// anything, so its only interaction in a tick is the observation.
func observingItem(t *testing.T, s *FactoryStore, name string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.Config.TargetBranch = "main"
	req.RequestID = "create-" + name
	req.Title = name
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "shape-"+name, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.PRs = []FactoryPR{{Number: 1, HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
		dst.Effects = []FactoryEffect{{ID: "implement-" + dst.ID, Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestTickPrefetchesObservationsConcurrently: the observations of a tick run
// concurrently (never one serial round-trip after another), at most
// factoryObserveConcurrency at a time, and each item is observed once.
func TestTickPrefetchesObservationsConcurrently(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	const count = 6
	var (
		mu          sync.Mutex
		calls       = map[string]int{}
		inFlight    int
		maxInFlight int
		failures    []string
		overlap     = make(chan struct{})
		overlapOnce sync.Once
	)
	f := &throughputEffects{}
	f.observe = func(i FactoryItem) (FactoryObservation, error) {
		mu.Lock()
		calls[i.ID]++
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		if inFlight >= 2 {
			overlapOnce.Do(func() { close(overlap) })
		}
		mu.Unlock()
		// Hold every observation until a second one is in flight: a serial
		// scheduler never gets there, so the deadline fails the test instead
		// of hanging it. The observation stays in flight while it waits, so a
		// worker that passed the barrier cannot make the next one miss it, and
		// every one of them returns only once it is closed.
		select {
		case <-overlap:
		case <-time.After(5 * time.Second):
			mu.Lock()
			inFlight--
			failures = append(failures, fmt.Sprintf("%s: no observation ran concurrently", i.Title))
			mu.Unlock()
			return FactoryObservation{}, fmt.Errorf("observations never ran concurrently")
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		return FactoryObservation{BaseSHA: "base"}, nil
	}
	c := NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	items := make([]FactoryItem, 0, count)
	for n := 0; n < count; n++ {
		items = append(items, observingItem(t, s, fmt.Sprintf("item-%d", n), now))
	}
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failures) != 0 {
		t.Fatalf("observations did not overlap: %v", failures)
	}
	if maxInFlight < 2 {
		t.Fatalf("at most %d observations ran at once, want concurrent prefetch", maxInFlight)
	}
	if maxInFlight > factoryObserveConcurrency {
		t.Fatalf("%d observations ran at once, want at most %d", maxInFlight, factoryObserveConcurrency)
	}
	for _, item := range items {
		if got := calls[item.ID]; got != 1 {
			t.Fatalf("item %s was observed %d times, want once", item.Title, got)
		}
	}
}

// TestTickPrefetchStopsOnForgeRateLimit: once one observation records a forge
// rate limit, the remaining observations are not sent at the forge.
func TestTickPrefetchStopsOnForgeRateLimit(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	const count = 8
	for n := 0; n < count; n++ {
		observingItem(t, s, fmt.Sprintf("item-%d", n), now)
	}
	var (
		mu       sync.Mutex
		calls    = map[string]int{}
		total    int
		limitedD string
	)
	var c *FactoryController
	f := &throughputEffects{}
	f.observe = func(i FactoryItem) (FactoryObservation, error) {
		mu.Lock()
		calls[i.ID]++
		first := total == 0
		if first {
			limitedD = i.ID
		}
		total++
		mu.Unlock()
		if first {
			// The first observation of the pass is the forge rate limit,
			// whatever item the store's order handed it: the item it lands on
			// is not the point of the test, the pause it records is.
			return FactoryObservation{}, &forgeAPIError{statusCode: http.StatusTooManyRequests, message: "rate limit exceeded"}
		}
		// Wait for the rate limit to be recorded so the assertion is about
		// the workers that had not started their read yet, and never races
		// the limited observation's own return.
		deadline := time.Now().Add(5 * time.Second)
		for !c.observationPaused() {
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		return FactoryObservation{BaseSHA: "base"}, nil
	}
	c = NewFactoryController(s, f, func() time.Time { return now })
	defer c.Quiesce()
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	c.obsMu.Lock()
	until := c.obs.pauseUntil
	c.obsMu.Unlock()
	if !until.After(now) {
		t.Fatal("the forge rate limit recorded no pause")
	}
	mu.Lock()
	defer mu.Unlock()
	if limitedD == "" || calls[limitedD] != 1 {
		t.Fatalf("the limited item %q was observed %d times, want once", limitedD, calls[limitedD])
	}
	for id, n := range calls {
		if n > 1 {
			t.Fatalf("item %q was observed %d times in one tick", id, n)
		}
	}
	if total > factoryObserveConcurrency {
		t.Fatalf("%d of %d items were observed after the forge rate limit, want the in-flight workers only (at most %d)", total, count, factoryObserveConcurrency)
	}
}

// TestMonitorReadyUsesNeedView: the ready monitor advances a stacked ready
// item on the journal's need view, so a need that moved demotes the item the
// way the scheduler's tick does.
func TestMonitorReadyUsesNeedView(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	needReq := factoryReq()
	needReq.Config.TargetBranch = "main"
	needReq.RequestID = "create-need"
	needReq.Title = "need"
	needCreated, err := s.Create(needReq, now)
	if err != nil {
		t.Fatal(err)
	}
	need, err := s.Update(needCreated.ID, "shape-need", needCreated.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "main"
		dst.PRs = []FactoryPR{{Number: 2, HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "new-need-head", BaseSHA: "main"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	readyItem, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	ready, err := s.Update(readyItem.ID, "shape-ready", readyItem.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "need-head"
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "need-head"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "need-head", HeadSHA: "head"}}
		dst.Stack = &FactoryStack{Kind: factoryStackTarget, BaseBranch: "main", State: factoryStackStacked,
			Needs: []FactoryStackNeed{{ItemID: need.ID, HeadSHA: "need-head"}}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	p := ready.PRs[0]
	f := &throughputEffects{observation: FactoryObservation{PR: &p}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	c.admitAfterRecovery()
	c.monitorReadyOnce(context.Background())

	got, err := s.Get(ready.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a moved need raised a decision: %+v", got.Decision)
	}
	if got.State != "checking" {
		t.Fatalf("the ready item is %q, want checking after its need moved", got.State)
	}
	if len(got.Effects) == 0 {
		t.Fatal("a moved need did not demote the ready pull request")
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "set_draft" {
		t.Fatalf("the ready item's last effect is %q, want set_draft", last.Kind)
	}
}
