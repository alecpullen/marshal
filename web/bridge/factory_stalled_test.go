package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// stallCheckingItem is an item in checking whose checks have finished on the
// head it pushed, its round is reviewed and green, and its derivation makes no
// step. No need keeps it from ready, so the queue names the worker as its next
// move, which is exactly the shape a stalled item has.
func stallCheckingItem(t *testing.T, s *FactoryStore, request string, now time.Time, mutate func(*FactoryItem)) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = request, request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "shape-"+request, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now.Add(-2 * time.Hour)
		conf := req.Config
		conf.ExpectedChecks = []FactoryCheckKey{conflictCheck}
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec),
			Config: conf, ApprovedAt: now.Add(-2 * time.Hour),
		}}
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
		if mutate != nil {
			mutate(dst)
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// openStallStore opens an empty factory journal for a stall test.
func openStallStore(t *testing.T) *FactoryStore {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// stallController builds a controller over s whose clock the test moves.
func stallController(t *testing.T, s *FactoryStore, clock *time.Time) *FactoryController {
	t.Helper()
	return NewFactoryController(s, nil, func() time.Time { return *clock })
}

// stallPass runs one clean pass for the item at at, the way the scheduler's
// pass does when it derived no step.
func stallPass(t *testing.T, c *FactoryController, s *FactoryStore, id string, at time.Time, clock *time.Time) FactoryItem {
	t.Helper()
	*clock = at
	item := getItem(t, s, id)
	if err := c.noteStall(item, FactoryObservation{}); err != nil {
		t.Fatal(err)
	}
	return getItem(t, s, id)
}

// stallPasses drives passes from base to base+total, every apart, and reports
// whether any decision was raised along the way.
func stallPasses(t *testing.T, c *FactoryController, s *FactoryStore, id string, base time.Time, clock *time.Time, every, total time.Duration) *FactoryDecision {
	t.Helper()
	var raised *FactoryDecision
	for d := time.Duration(0); d <= total; d += every {
		got := stallPass(t, c, s, id, base.Add(d), clock)
		if got.Decision != nil && raised == nil {
			raised = got.Decision
		}
	}
	return raised
}

// TestStalledItemAsksAfterThePatience: an item in checking whose checks have
// answered and whose derivation makes no step stops with `stalled` once the
// patience has passed, and not one minute before.
func TestStalledItemAsksAfterThePatience(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item := stallCheckingItem(t, s, "stalled", now, nil)
	clock := now
	c := stallController(t, s, &clock)

	patience := factoryStallPatience(item)
	if want := factoryStalledAfter + time.Duration(item.Approvals[0].Config.CIWaitSeconds)*time.Second; patience != want {
		t.Fatalf("patience = %s, want %s", patience, want)
	}

	// A regular run of passes through the wait raises nothing.
	if got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, patience-5*time.Minute); got != nil {
		t.Fatalf("the item asked before the patience: %+v", got)
	}
	if got := stallPass(t, c, s, item.ID, now.Add(patience-time.Minute), &clock); got.Decision != nil {
		t.Fatalf("the item asked one minute before the patience: %+v", got.Decision)
	}
	got := stallPass(t, c, s, item.ID, now.Add(patience), &clock)
	if got.Decision == nil || got.Decision.Kind != factoryStalledKind {
		t.Fatalf("decision = %+v, want %s once the patience passed", got.Decision, factoryStalledKind)
	}
	if got.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", got.State)
	}
	for _, want := range []string{"Nothing is working on this item", "It has been like this for 30 minutes."} {
		if !strings.Contains(got.Decision.Reason, want) {
			t.Fatalf("reason = %q, want it to say %q", got.Decision.Reason, want)
		}
	}
}

// TestStalledRoundWithoutAHeadAsks: an item in checking whose newest round has
// no pushed commit raises `stalled`, and the reason names the round.
func TestStalledRoundWithoutAHeadAsks(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item := stallCheckingItem(t, s, "no-head", now, func(dst *FactoryItem) {
		dst.Rounds[0].HeadSHA = ""
		dst.Rounds[0].CI = nil
		dst.Rounds[0].Review = nil
	})
	clock := now
	c := stallController(t, s, &clock)

	got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, factoryStallPatience(item))
	item = getItem(t, s, item.ID)
	if item.Decision == nil || item.Decision.Kind != factoryStalledKind {
		t.Fatalf("decision = %+v (raised %+v), want %s", item.Decision, got, factoryStalledKind)
	}
	if !strings.Contains(item.Decision.Reason, "Round 1 has no pushed commit") {
		t.Fatalf("reason = %q, want it to name the round", item.Decision.Reason)
	}
}

// TestStallStartsAgainOnAChange: a new item version halfway through the wait
// starts the patience again.
func TestStallStartsAgainOnAChange(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item := stallCheckingItem(t, s, "changed", now, nil)
	clock := now
	c := stallController(t, s, &clock)

	if got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, 15*time.Minute); got != nil {
		t.Fatalf("the item asked early: %+v", got)
	}
	// The item changes at 20m: a new version starts the patience again.
	changedAt := now.Add(20 * time.Minute)
	changed, err := s.Update(item.ID, "change", item.Version, json.RawMessage(`{"change":true}`), func(dst *FactoryItem) error {
		dst.Title = "changed"
		return nil
	}, changedAt)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Version == item.Version {
		t.Fatal("the update did not change the item's version")
	}
	clock = changedAt
	if err := c.noteStall(changed, FactoryObservation{}); err != nil {
		t.Fatal(err)
	}
	// Passes continue, but the wait restarted at 20m.
	if got := stallPasses(t, c, s, item.ID, changedAt, &clock, 5*time.Minute, factoryStallPatience(changed)-5*time.Minute); got != nil {
		t.Fatalf("the item asked before 30 minutes from the change: %+v", got)
	}
	if got := stallPass(t, c, s, item.ID, changedAt.Add(factoryStallPatience(changed)-time.Minute), &clock); got.Decision != nil {
		t.Fatalf("the item asked a minute early: %+v", got.Decision)
	}
	got := stallPass(t, c, s, item.ID, changedAt.Add(factoryStallPatience(changed)), &clock)
	if got.Decision == nil || got.Decision.Kind != factoryStalledKind {
		t.Fatalf("decision = %+v, want %s once the patience passed from the change", got.Decision, factoryStalledKind)
	}
}

// TestStallStartsAgainAfterAGap: a gap longer than factoryStalledGap between
// passes starts the patience again.
func TestStallStartsAgainAfterAGap(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item := stallCheckingItem(t, s, "gapped", now, nil)
	clock := now
	c := stallController(t, s, &clock)

	if got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, 25*time.Minute); got != nil {
		t.Fatalf("the item asked early: %+v", got)
	}
	// The factory paused: the next pass is 15 minutes after the last one.
	resumedAt := now.Add(40 * time.Minute)
	if got := stallPass(t, c, s, item.ID, resumedAt, &clock); got.Decision != nil {
		t.Fatalf("the item asked on the first pass after the gap: %+v", got.Decision)
	}
	// 55 minutes from the start is past the patience, but only 15 from the
	// gap, so the wait started again.
	for at := now.Add(45 * time.Minute); at.Before(resumedAt.Add(factoryStallPatience(item))); at = at.Add(5 * time.Minute) {
		got := stallPass(t, c, s, item.ID, at, &clock)
		if got.Decision != nil {
			t.Fatalf("the item asked at %s, %s after the gap: %+v", at.Sub(now), at.Sub(resumedAt), got.Decision)
		}
	}
	got := stallPass(t, c, s, item.ID, resumedAt.Add(factoryStallPatience(item)), &clock)
	if got.Decision == nil || got.Decision.Kind != factoryStalledKind {
		t.Fatalf("decision = %+v, want %s once the patience passed from the gap", got.Decision, factoryStalledKind)
	}
}

// TestExplainedWaitIsNeverStalled: waits the queue explains never raise the
// decision, however long they last.
func TestExplainedWaitIsNeverStalled(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		setup func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController))
	}{
		{
			name: "pending required check",
			setup: func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController)) {
				item := stallCheckingItem(t, s, "pending-check", now, func(dst *FactoryItem) {
					conf := dst.Approvals[0].Config
					conf.ExpectedChecks = []FactoryCheckKey{conflictCheck}
					conf.NoRequiredCIAcknowledged = false
					dst.Approvals[0].Config = conf
					dst.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: false, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "in_progress"}}}
					dst.Rounds[0].Review = nil
				})
				return item, nil
			},
		},
		{
			name: "unmet need",
			setup: func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController)) {
				needReq := factoryReq()
				needReq.RequestID, needReq.Title = "unmet-need", "the need"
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
				item := stallCheckingItem(t, s, "unmet-need-item", now, func(dst *FactoryItem) {
					dst.Needs = []string{need.ID}
				})
				return item, nil
			},
		},
		{
			name: "target wait",
			setup: func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController)) {
				item := stallCheckingItem(t, s, "target-wait", now, func(dst *FactoryItem) {
					dst.Rounds[0].TargetWait = &FactoryTargetWait{Checks: []FactoryCheckKey{conflictCheck}, TargetHead: "target-tip", Since: now.Add(-time.Hour)}
				})
				return item, nil
			},
		},
		{
			name: "provider pause",
			setup: func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController)) {
				item := stallCheckingItem(t, s, "provider-pause", now, nil)
				return item, func(c *FactoryController) {
					c.pauseProvider(item.ID, &FactoryProviderLimitedError{Provider: "ollama-cloud", RetryAfter: time.Hour, Cause: errors.New("limited")})
				}
			},
		},
		{
			name: "check awaiting a person",
			setup: func(t *testing.T, s *FactoryStore) (FactoryItem, func(*FactoryController)) {
				started := now.Add(-time.Hour)
				item := stallCheckingItem(t, s, "awaited-check", now, func(dst *FactoryItem) {
					dst.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{awaitedPersonCheck(started)}}
				})
				return item, nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openStallStore(t)
			item, prepare := tc.setup(t, s)
			clock := now
			c := stallController(t, s, &clock)
			if prepare != nil {
				prepare(c)
			}
			for d := time.Duration(0); d <= 10*time.Hour; d += 5 * time.Minute {
				if prepare != nil {
					clock = now.Add(d)
					prepare(c)
				}
				got := stallPass(t, c, s, item.ID, now.Add(d), &clock)
				if got.Decision != nil {
					t.Fatalf("decision at %s, want none: %+v", d, got.Decision)
				}
			}
		})
	}
}

// TestReadyAndHeldItemsAreNeverStalled: an item at ready, which waits on a
// person to finish it, and a held item, whose owner holds it, never ask.
func TestReadyAndHeldItemsAreNeverStalled(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		mut  func(*FactoryItem)
	}{
		{name: "ready", mut: func(dst *FactoryItem) { dst.State = "ready" }},
		{name: "held", mut: func(dst *FactoryItem) {
			dst.Hold = &FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce,
				Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
				Reason: "fixing the UI by hand", Since: now,
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openStallStore(t)
			item := stallCheckingItem(t, s, tc.name, now, tc.mut)
			clock := now
			c := stallController(t, s, &clock)
			if got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, 2*time.Hour); got != nil {
				t.Fatalf("the %s item asked: %+v", tc.name, got)
			}
			if got := getItem(t, s, item.ID); got.Decision != nil {
				t.Fatalf("the %s item holds a decision: %+v", tc.name, got.Decision)
			}
		})
	}
}

// raisedStalledItem builds the stall fixture and drives passes until the
// stalled decision is raised, returning the item holding it and the clock.
func raisedStalledItem(t *testing.T, s *FactoryStore, request string, now time.Time) (FactoryItem, time.Time) {
	t.Helper()
	item := stallCheckingItem(t, s, request, now, nil)
	clock := now
	c := stallController(t, s, &clock)
	if got := stallPasses(t, c, s, item.ID, now, &clock, 5*time.Minute, factoryStallPatience(item)); got == nil {
		t.Fatal("the fixture never raised a stalled decision")
	}
	item = getItem(t, s, item.ID)
	if item.Decision == nil || item.Decision.Kind != factoryStalledKind {
		t.Fatalf("decision = %+v, want %s", item.Decision, factoryStalledKind)
	}
	return item, clock
}

// TestCheckAgainClearsAStalledDecision: reconcile clears a stalled decision,
// journals stalled_rechecked and leaves the item running.
func TestCheckAgainClearsAStalledDecision(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item, clock := raisedStalledItem(t, s, "recheck", now)

	c := NewFactoryController(s, repairlessReconcileEffects{}, func() time.Time { return clock })
	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("check again left the decision in place: %+v", got.Decision)
	}
	if !factoryOwnsState(got.State) || got.State == "needs_input" {
		t.Fatalf("state = %q, want the item running again", got.State)
	}
	if want := factoryStateAfterRecovery(got.Effects[len(got.Effects)-1]); got.State != want {
		t.Fatalf("state = %q, want the state its last effect runs in, %q", got.State, want)
	}
	found := false
	for _, ev := range got.History {
		if ev.Kind != "stalled_rechecked" {
			continue
		}
		found = true
		if ev.Message != "check again cleared the stalled decision; the factory looks for the item's next step again" {
			t.Fatalf("event message = %q", ev.Message)
		}
	}
	if !found {
		t.Fatalf("the reconcile journalled no stalled_rechecked event: %+v", got.History)
	}
}

// TestStalledItemOffersItsWaysOut: a stalled item admits check again, retry and
// pause.
func TestStalledItemOffersItsWaysOut(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item, clock := raisedStalledItem(t, s, "ways-out", now)
	actions := factoryAdmittedActions(item, nil, nil, clock)
	for _, kind := range []string{"reconcile", "retry", "stop"} {
		if !factoryActionOffered(actions, kind) {
			t.Fatalf("actions = %v, want %s among them", actions, kind)
		}
	}
}

// TestStalledItemIsExplained: the explanation says what happened and recommends
// check again.
func TestStalledItemIsExplained(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openStallStore(t)
	item, clock := raisedStalledItem(t, s, "explained", now)
	actions := factoryAdmittedActions(item, nil, nil, clock)
	got := factoryExplain(item, actions, nil)
	if got == nil {
		t.Fatal("the stalled item has no explanation")
	}
	if got.What != "Nothing is moving this item." {
		t.Fatalf("what = %q, want %q", got.What, "Nothing is moving this item.")
	}
	if got.Recommend == nil || got.Recommend.Kind != "reconcile" {
		t.Fatalf("recommend = %+v, want reconcile", got.Recommend)
	}
	if got.Cause != "environment" {
		t.Fatalf("cause = %q, want environment", got.Cause)
	}
}
