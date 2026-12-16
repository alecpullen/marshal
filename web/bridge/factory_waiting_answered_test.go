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
// derives goes nowhere. The item waits at checking with nothing running and no
// gate named — the Floor showed it under Waiting on checks.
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

// TestCheckingItemWhoseChecksAnsweredIsTheWorkers proves an item in checking
// whose checks have finished on the head it pushed, whose derivation makes no
// step and which has waited longer than its ready poll interval is reported as
// waiting on the worker — with a reason naming what the scheduler is about to
// do — rather than on checks that have already answered. Factory health counts
// it as an item that should be moving.
func TestCheckingItemWhoseChecksAnsweredIsTheWorkers(t *testing.T) {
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
	if st.WaitingOn != contract.FactoryWaitingWorker {
		t.Fatalf("waitingOn = %q, want %q: its checks have answered and nothing is running", st.WaitingOn, contract.FactoryWaitingWorker)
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
