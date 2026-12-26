package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// answeredCheckingItem is an item in checking whose checks have finished on
// the head it pushed and whose derivation makes no step: its round is reviewed
// and green, and a need it is stacked on is not ready, so the ready step it
// derives goes nowhere. The item waits at checking with nothing running for
// that need — its own work is done and the need is what keeps it from ready.
func answeredCheckingItem(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	needReq := factoryReq()
	needReq.RequestID, needReq.Title = "answered-need", "the need"
	needReq.Config.TargetBranch = "main"
	need, err := s.Create(needReq, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(need.ID, "shape-need", need.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now.Add(-2 * time.Hour)
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}

	req := factoryReq()
	req.RequestID, req.Title = "answered-item", "the item"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "shape-item", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now.Add(-2 * time.Hour)
		dst.Needs = []string{need.ID}
		conf := req.Config
		conf.ExpectedChecks = []FactoryCheckKey{conflictCheck}
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: conf, ApprovedAt: now.Add(-2 * time.Hour)}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
			StartedAt:  now.Add(-2 * time.Hour),
			FinishedAt: now.Add(-time.Hour),
			CI:         &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"}}},
			Review:     &FactoryReport{OperationID: "review", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}},
		}}
		dst.Effects = []FactoryEffect{
			{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
			{ID: "publish", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now.Add(-90 * time.Minute)},
			{ID: "park", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, CreatedAt: now.Add(-time.Hour)},
		}
		dst.History = append(dst.History, FactoryEvent{At: now.Add(-time.Hour), Kind: "effect_completed", EffectID: "park", Message: "park"})
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestFinishedItemWaitsOnTheNeedItBuildsOn proves an item in checking whose
// checks have finished on the head it pushed and whose derivation makes no
// step because a need is not ready is reported as waiting on that need — named
// in the status and worded as a wait on the need — rather than as the worker
// about to derive a step, and that health no longer counts it as idle.
func TestFinishedItemWaitsOnTheNeedItBuildsOn(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := answeredCheckingItem(t, s, now)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	if next := factoryResumeTo(item, now); next != "" {
		t.Fatalf("fixture: the item derives %q, want no step", next)
	}
	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingNeed {
		t.Fatalf("waitingOn = %q, want %q: its own work is done and its need is not ready", st.WaitingOn, contract.FactoryWaitingNeed)
	}
	if len(st.WaitingItems) != 1 || st.WaitingItems[0] != item.Needs[0] {
		t.Fatalf("waitingItems = %v, want [%s]", st.WaitingItems, item.Needs[0])
	}
	if !strings.Contains(st.WaitingReason, "the need") || !strings.Contains(st.WaitingReason, "once") {
		t.Fatalf("waitingReason = %q, want a reason naming the need and when it can be marked ready", st.WaitingReason)
	}
	if on, _ := c.factoryWaitingOn(item, now); on != contract.FactoryWaitingNeed {
		t.Fatalf("the controller's own waitingOn = %q, want %q", on, contract.FactoryWaitingNeed)
	}
	if got := c.Health().IdleItems; got != 0 {
		t.Fatalf("health counts %d items that should be moving, want 0: it waits on its need", got)
	}
}

// TestAnsweredItemWithNoNeedsIsTheWorkers keeps the old behaviour for a
// finished item that needs nothing: the scheduler is about to derive its next
// step, and health counts it as an item that should be moving.
func TestAnsweredItemWithNoNeedsIsTheWorkers(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := answeredCheckingItem(t, s, now)
	item, err = s.Update(item.ID, "clear-needs", item.Version, json.RawMessage(`{"clear":true}`), func(dst *FactoryItem) error {
		dst.Needs = nil
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q: it needs nothing and its checks have answered", st.WaitingOn, contract.FactoryWaitingWorker)
	}
	if !strings.Contains(st.WaitingReason, "about to derive") {
		t.Fatalf("waitingReason = %q, want the step the scheduler is about to derive", st.WaitingReason)
	}
	if on, _ := c.factoryWaitingOn(item, now); on != contract.FactoryWaitingWorker {
		t.Fatalf("the controller's own waitingOn = %q, want %q", on, contract.FactoryWaitingWorker)
	}
	if got := c.Health().IdleItems; got != 1 {
		t.Fatalf("health counts %d items that should be moving, want 1", got)
	}
}

// TestFinishedItemKeepsAHeldNeedsReason proves a finished item waiting on a
// held need keeps the held-need reason, which says more than the plain one.
func TestFinishedItemKeepsAHeldNeedsReason(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := answeredCheckingItem(t, s, now)
	need, err := s.Get(item.Needs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(need.ID, "hold-need", need.Version, json.RawMessage(`{"hold":true}`), func(dst *FactoryItem) error {
		dst.Hold = &FactoryItemHold{ID: "hold-1", State: contract.FactoryHoldInForce, Owner: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}, Reason: "a person is looking at it", Since: now}
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingNeed {
		t.Fatalf("waitingOn = %q, want %q", st.WaitingOn, contract.FactoryWaitingNeed)
	}
	q := c.queueContextFor([]FactoryItem{item})
	if want := factoryNeedHeldReason(q.needView(), item.Needs[0]); st.WaitingReason != want {
		t.Fatalf("waitingReason = %q, want %q", st.WaitingReason, want)
	}
}

// TestFinishedItemCountsItsOtherNeeds proves a finished item waiting on more
// than one need names them all and counts the rest in the reason.
func TestFinishedItemCountsItsOtherNeeds(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := answeredCheckingItem(t, s, now)
	otherReq := factoryReq()
	otherReq.RequestID, otherReq.Title = "other-need", "other need"
	otherReq.Config.TargetBranch = "main"
	other, err := s.Create(otherReq, now)
	if err != nil {
		t.Fatal(err)
	}
	other, err = s.Update(other.ID, "shape-other", other.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now.Add(-2 * time.Hour)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err = s.Update(item.ID, "add-need", item.Version, json.RawMessage(`{"add":true}`), func(dst *FactoryItem) error {
		dst.Needs = append(dst.Needs, other.ID)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingNeed {
		t.Fatalf("waitingOn = %q, want %q", st.WaitingOn, contract.FactoryWaitingNeed)
	}
	if len(st.WaitingItems) != 2 {
		t.Fatalf("waitingItems = %v, want both needs", st.WaitingItems)
	}
	if !strings.HasSuffix(st.WaitingReason, "and 1 more are ready") {
		t.Fatalf("waitingReason = %q, want it to end %q", st.WaitingReason, "and 1 more are ready")
	}
}

// TestRunningReviewIsNotCountedIdle proves the count and the reason hold only
// for an item with nothing in flight: a checking item whose checks finished on
// its head while its review turn is still dispatched is the worker's move, not
// the scheduler deriving a step, and health must not count it as idle.
func TestRunningReviewIsNotCountedIdle(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	item := answeredCheckingItem(t, s, now)
	// The park-join starts the review beside the checks: its effect is still
	// dispatched while CI on the round head reports complete.
	item, err = s.Update(item.ID, "dispatch-review", item.Version, json.RawMessage(`{"dispatch":true}`), func(dst *FactoryItem) error {
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "review", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, CreatedAt: now.Add(-30 * time.Minute)})
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	st := api.Statuses(context.Background()).Statuses[item.ID]
	if st.WaitingOn != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q: its review turn is still running", st.WaitingOn, contract.FactoryWaitingWorker)
	}
	if st.WaitingReason != "" {
		t.Fatalf("waitingReason = %q, want none: a review turn is running, not the scheduler about to derive a step", st.WaitingReason)
	}
	if got := c.Health().IdleItems; got != 0 {
		t.Fatalf("health counts %d items that should be moving, want 0: the review is running", got)
	}
}
