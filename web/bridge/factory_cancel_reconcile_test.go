package bridge

// A cancellation or a bridge shutdown that interrupts an effect leaves it
// journalled uncertain with a recovery decision a person cannot clear: a retry
// refuses an uncertain effect, a check finds no outcome to read, and an
// attestation is refused while the worker's runtime is live. The recovery pass
// now classifies a cancelled effect from the observation it already reads, so a
// worker proven idle or absent is settled without asking anyone, and only a
// genuine ambiguity reaches a person (factory cancel reconciliation).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// cancelReason is the sentence a dispatch the caller's context cancelled
// journalled: the bridge's rendering of the context's error inside the
// uncertain outcome (the shape strix's journal holds 31 times).
const cancelReason = "factory effect outcome uncertain: context canceled"

// cancelReconcileEffects observes one fixed reading: what the recovery pass
// reads about an item's workers and its repository.
type cancelReconcileEffects struct {
	observation FactoryObservation
	observes    int
}

func (f *cancelReconcileEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	f.observes++
	return f.observation, nil
}

func (f *cancelReconcileEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, ErrFactoryRefused
}

// cancelIdleObservation is a worker that is proven to be running nothing: the
// runtime is known, its turn is idle, and its active work is known and idle.
func cancelIdleObservation() FactoryObservation {
	return FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
}

// cancelReconcileItem journals one item whose newest effect is journalled
// uncertain by a cancellation: the recovery event no older than the effect
// records the reason the effect was left uncertain, exactly as a cancelled
// dispatch or a bridge shutdown writes it.
func cancelReconcileItem(t *testing.T, s *FactoryStore, effect FactoryEffect, reason string, shape func(*FactoryItem)) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "cancel-"+effect.ID, "cancel "+effect.Kind
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 17, 7, 24, 19, 0, time.UTC)
	w := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}
	if effect.Worker == nil {
		effect.Worker = &w
	}
	if effect.Status == "" {
		effect.Status = "uncertain"
	}
	if effect.CreatedAt.IsZero() {
		effect.CreatedAt = at
	}
	saved, err := s.Update(created.ID, "cancel-reconcile", created.Version, json.RawMessage(`{"cancelReconcile":true}`), func(dst *FactoryItem) error {
		dst.State = "recovering"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: at}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: effect.ID, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			effect,
		}
		factoryDecision(dst, "recovery", reason, effect.CreatedAt.Add(time.Second))
		if shape != nil {
			shape(dst)
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// cancelReconcileIn runs one recovery pass over an item journalled in s, so a
// test can read the item the same store now holds.
func cancelReconcileIn(t *testing.T, s *FactoryStore, item FactoryItem, obs FactoryObservation) (FactoryItem, *cancelReconcileEffects) {
	t.Helper()
	fx := &cancelReconcileEffects{observation: obs}
	c := NewFactoryController(s, fx, func() time.Time { return item.Effects[len(item.Effects)-1].CreatedAt.Add(time.Hour) })
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got, fx
}

// cancelHistoryEvent reports the newest history entry of kind for the effect.
func cancelHistoryEvent(item FactoryItem, kind, effectID string) (FactoryEvent, bool) {
	for n := len(item.History) - 1; n >= 0; n-- {
		if h := item.History[n]; h.Kind == kind && h.EffectID == effectID {
			return h, true
		}
	}
	return FactoryEvent{}, false
}

// TestCancelReconcileResumesIdleOrAbsent covers the lifecycle effects a
// cancellation interrupted (D1): a park completes on a worker that is gone or
// proven parked and is sent again otherwise, and a resume completes on a live
// runtime of the session it reloads and is sent again when the worker was taken
// by a restart. Neither raises a decision and neither sends anything twice.
func TestCancelReconcileResumesIdleOrAbsent(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kind        string
		observation FactoryObservation
		wantStatus  string
		wantParked  bool
		wantState   string
		wantEvent   string
	}{
		{
			name:        "a park whose worker a restart took completes",
			kind:        "park",
			observation: FactoryObservation{BaseSHA: "base", AbsentWorkers: []string{"impl"}},
			wantStatus:  "completed",
			wantParked:  true,
			wantState:   "queued",
			wantEvent:   factoryCancelReconciledEvent,
		},
		{
			name:        "a park of an idle worker is sent again",
			kind:        "park",
			observation: cancelIdleObservation(),
			wantStatus:  "prepared",
			wantState:   "queued",
			wantEvent:   "park_settled",
		},
		{
			name: "a resume whose worker is live on its session completes",
			kind: "resume",
			observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
				LiveRuntimes: []string{"impl"},
				Workers:      []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn", Parked: true}}},
			wantStatus: "completed",
			wantState:  "implementing",
			wantEvent:  factoryCancelReconciledEvent,
		},
		{
			name:        "a resume whose worker a restart took is sent again",
			kind:        "resume",
			observation: FactoryObservation{BaseSHA: "base", AbsentWorkers: []string{"impl"}},
			wantStatus:  "prepared",
			wantState:   "implementing",
			wantEvent:   factoryCancelReconciledEvent,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := cancelReconcileItem(t, s, FactoryEffect{ID: tc.kind + "-1", Kind: tc.kind, WorkerRole: "implementer"}, cancelReason, nil)
			got, _ := cancelReconcileIn(t, s, item, tc.observation)

			last := got.Effects[len(got.Effects)-1]
			if last.Status != tc.wantStatus {
				t.Fatalf("the %s is %q, want %q: %+v", tc.kind, last.Status, tc.wantStatus, last)
			}
			if got.Decision != nil {
				t.Fatalf("a cancelled %s raised a decision for a person: %+v", tc.kind, got.Decision)
			}
			if got.State != tc.wantState {
				t.Fatalf("state = %q, want %q", got.State, tc.wantState)
			}
			if tc.wantStatus == "completed" {
				if last.Outcome == nil || !last.Outcome.Confirmed {
					t.Fatalf("the settled %s carries outcome %+v, want a confirmed one", tc.kind, last.Outcome)
				}
				if tc.kind == "resume" && (last.Outcome.Worker == nil || last.Outcome.Worker.AgentID != "impl") {
					t.Fatalf("the settled resume carries worker %+v, want the live runtime's", last.Outcome.Worker)
				}
			}
			if tc.wantParked && !got.Workers[0].Parked {
				t.Fatalf("the worker the park settled was not parked: %+v", got.Workers[0])
			}
			event, ok := cancelHistoryEvent(got, tc.wantEvent, last.ID)
			if !ok {
				t.Fatalf("no %s entry was journalled: %+v", tc.wantEvent, got.History)
			}
			if tc.wantEvent == "park_settled" && !strings.Contains(event.Message, "tried again") {
				t.Fatalf("the park_settled entry = %q, want it to say the park is tried again", event.Message)
			}
			if tc.wantEvent == factoryCancelReconciledEvent && tc.wantStatus == "prepared" && !strings.Contains(event.Message, "sent again") {
				t.Fatalf("the cancel_reconciled entry = %q, want it to say the step is sent again", event.Message)
			}
			if tc.wantEvent == factoryCancelReconciledEvent && tc.wantStatus == "completed" && !strings.Contains(event.Message, "settled") {
				t.Fatalf("the cancel_reconciled entry = %q, want it to say the step settled", event.Message)
			}
		})
	}
}

// TestCancelReconcileLeavesExecutingEffectAlone covers the guard a cancelled
// effect shares with a drain refusal: an execution still in flight in this
// process is never settled and never sent again, so recovery leaves it as it
// stands for the pass that is running it.
func TestCancelReconcileLeavesExecutingEffectAlone(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer"}, cancelReason, nil)
	obs := FactoryObservation{BaseSHA: "base", AbsentWorkers: []string{"impl"}}
	c := NewFactoryController(s, &cancelReconcileEffects{observation: obs}, time.Now)
	c.execCancels["park-1"] = func() {}
	if _, err := c.reconcile(context.Background(), item, false, ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" || last.Outcome != nil {
		t.Fatalf("an effect still executing in this process was settled: %+v", last)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "park-1"); ok {
		t.Fatalf("an executing effect was reconciled: %+v", got.History)
	}
	if got.Workers[0].Parked {
		t.Fatal("an executing effect's worker was marked parked")
	}
}

// TestCancelReconcileDefersToCollectWhenTurnNamed covers the worker turn whose
// turn the journal named: collecting the turn is the proof of what the step did,
// so the cancellation classifies nothing and never sends a turn that may have
// run a second time.
func TestCancelReconcileDefersToCollectWhenTurnNamed(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "implement-1", Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		TurnID: "turn-1", PreTurn: &FactoryPreTurn{OldFinalID: "final:turn-0", StackIndex: 1},
	}, cancelReason, nil)
	got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || last.Outcome != nil {
		t.Fatalf("a turn the journal named was settled by the cancellation: %+v", last)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "implement-1"); ok {
		t.Fatalf("a turn the journal named was reconciled as a cancellation: %+v", got.History)
	}
	if len(got.Effects) != 2 {
		t.Fatalf("a turn the journal named was dispatched a second time: %d effects", len(got.Effects))
	}
}

// TestCancelReconcileEscalatesUnknownRemoteMutation covers a mutating effect
// whose observation proves nothing: a cancelled publish that neither landed nor
// stayed unchanged stays the person's question, and the decision now names the
// fact the observation lacks rather than a generic sentence (D2).
func TestCancelReconcileEscalatesUnknownRemoteMutation(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "publish-1", Kind: "publish", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		ExpectedHead: "expected",
	}, cancelReason, func(i *FactoryItem) {
		i.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "expected", BaseSHA: "base"}}
	})
	// A dirty checkout is neither clean nor a remote at the recorded head, so
	// nothing proves whether the push landed.
	obs := cancelIdleObservation()
	obs.Dirty = true
	obs.HeadSHA = "other"
	obs.RemoteHead = "elsewhere"
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("an unproved publish was settled: %q %+v", last.Status, last)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question to stand", got.Decision)
	}
	reason := got.Decision.Reason
	if !strings.Contains(reason, "publish") || !strings.Contains(reason, "push landed is unproved") {
		t.Fatalf("the decision = %q, want it to name the fact the observation lacks", reason)
	}
	if reason == "factory effect outcome uncertain: context canceled" {
		t.Fatalf("the decision still carries the generic sentence: %q", reason)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "publish-1"); !ok {
		t.Fatalf("the escalation was not journalled: %+v", got.History)
	}
}

// TestCancelReconcileRetriesUnadmittedImplementWithoutChargingRound covers an
// implement turn a cancellation interrupted before any turn was admitted (D1):
// the worker is proven idle, so the step is completed as one that did not run,
// and the derivation sends the same round's implement again with no new round
// and no decision for a person.
func TestCancelReconcileRetriesUnadmittedImplementWithoutChargingRound(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "implement-1", Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
	}, cancelReason, nil)
	obs := cancelIdleObservation()
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the un-admitted implement was not settled as not started: %+v", last)
	}
	if last.Outcome.Error == "" || !strings.Contains(last.Outcome.Error, "did not run") {
		t.Fatalf("the settled implement's outcome = %+v, want the step that did not run", last.Outcome)
	}
	if got.Decision != nil {
		t.Fatalf("a step that never started raised a decision: %+v", got.Decision)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the one round the step belongs to", len(got.Rounds))
	}

	next, e, err := AdvanceFactory(got, obs, time.Now())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if e == nil || e.Kind != "implement" || e.Round != 1 {
		t.Fatalf("derived %+v, want the same round's implement again", e)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("a re-dispatched un-admitted turn charged a round: %d rounds", len(next.Rounds))
	}
	if next.Decision != nil {
		t.Fatalf("the re-dispatched implement raised a decision: %+v", next.Decision)
	}
}

// TestCancelReconcileRetriesUnadmittedReviewWithoutChargingRound covers a
// review turn a cancellation interrupted before any turn was admitted (D1): the
// worker is proven absent, so the review is settled as one that never ran and
// the derivation asks for the review again with no round touched.
func TestCancelReconcileRetriesUnadmittedReviewWithoutChargingRound(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "review-1", Kind: "review", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
		ExpectedHead: "head",
	}, cancelReason, func(i *FactoryItem) {
		i.State = "reviewing"
		i.Workers = []FactoryWorker{{AgentID: "rev", SessionID: "r1", Role: "reviewer", SpawnEffectID: "spawn-rev"}}
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-0", HeadSHA: "head", BaseSHA: "base"}}
		i.Effects = append(i.Effects[:1], FactoryEffect{
			ID: "review-1", Kind: "review", Status: "uncertain", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
			ExpectedHead: "head", CreatedAt: i.Effects[len(i.Effects)-1].CreatedAt,
			Worker: &FactoryWorker{AgentID: "rev", SessionID: "r1", Role: "reviewer", SpawnEffectID: "spawn-rev"},
		})
	})
	obs := FactoryObservation{BaseSHA: "base", AbsentWorkers: []string{"rev"}}
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the un-admitted review was not settled as not started: %+v", last)
	}
	if got.Decision != nil {
		t.Fatalf("a review that never started raised a decision: %+v", got.Decision)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the one round the review belongs to", len(got.Rounds))
	}

	next, e, err := AdvanceFactory(got, obs, time.Now())
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if e == nil || e.Kind != "review" {
		t.Fatalf("derived %+v, want the review again", e)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("a re-dispatched review charged a round: %d rounds", len(next.Rounds))
	}
}

// TestCancelReconcileExhaustsBudgetAndNamesCause covers the bounded retry
// budget (D2): the count is the journal's own cancel_reconciled entries, so a
// step a cancellation keeps interrupting stops being sent again and the person
// is told what stayed interrupted.
func TestCancelReconcileExhaustsBudgetAndNamesCause(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "implement-4", Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
	}, cancelReason, func(i *FactoryItem) {
		// Three earlier implements were already sent again by the cancel
		// reconciliation: the journal holds each one's cancel_reconciled entry
		// and the effect it named.
		for n, id := range []string{"implement-1", "implement-2", "implement-3"} {
			i.Effects = append(i.Effects, FactoryEffect{ID: id, Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: id, Error: "the implement step a cancellation interrupted did not run", Confirmed: true}})
			// The entry redispatchCancelReconciled writes for an implement
			// step: the retry the budget counts.
			i.History = append(i.History, FactoryEvent{At: i.Effects[len(i.Effects)-1].CreatedAt.Add(time.Duration(n+1) * time.Second),
				Kind: factoryCancelReconciledEvent, EffectID: id,
				Message: "the implement step a cancellation interrupted is sent again: the worker was proven quiet"})
		}
		// The newest effect is the one the budget is about.
		i.Effects = append(i.Effects, i.Effects[1])
		i.Effects = append(i.Effects[:1], i.Effects[2:]...)
	})
	got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

	last := got.Effects[len(got.Effects)-1]
	if last.ID != "implement-4" || last.Status != "uncertain" {
		t.Fatalf("the exhausted implement was settled: %+v", last)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question for a person", got.Decision)
	}
	reason := got.Decision.Reason
	if !strings.Contains(reason, "implement") || !strings.Contains(reason, "interrupted") {
		t.Fatalf("the decision = %q, want it to name the interrupted implement", reason)
	}
	if strings.Contains(reason, "outcome or worker ownership unconfirmed") {
		t.Fatalf("the decision still carries the generic sentence: %q", reason)
	}
	event, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "implement-4")
	if !ok {
		t.Fatalf("the escalation was not journalled: %+v", got.History)
	}
	if !strings.Contains(event.Message, "left to a person") {
		t.Fatalf("the cancel_reconciled entry = %q, want it to say it is left to a person", event.Message)
	}
}

// TestCancelReconcileSettlesSeedThatDidNotRun covers the proof a mutating
// effect keeps: a cancelled seed whose observation still shows a clean checkout
// at the approved base is settled by the seed's own proof, never as a
// cancellation (D1 point 4).
func TestCancelReconcileSettlesSeedThatDidNotRun(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "seed-1", Kind: "seed", WorkerRole: "implementer"}, cancelReason, nil)
	obs := cancelIdleObservation()
	obs.HeadSHA = "base"
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the seed that never ran was not settled: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, "seed did not run") {
		t.Fatalf("the seed's outcome = %+v, want the proof that it never ran", last.Outcome)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "seed-1"); ok {
		t.Fatalf("a seed the observation proved never ran was read as a cancellation: %+v", got.History)
	}
}

// TestCancelReconcileSettlesPublishThatDidNotLand covers the proof a cancelled
// publish keeps: a clean checkout with a head of its own and a remote still at
// the head the item published is settled as a push that did not land, never as
// a cancellation (D1 point 4).
func TestCancelReconcileSettlesPublishThatDidNotLand(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "publish-1", Kind: "publish", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		ExpectedHead: "expected",
	}, cancelReason, func(i *FactoryItem) {
		i.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "expected", BaseSHA: "base"}}
	})
	obs := cancelIdleObservation()
	obs.HeadSHA = "newhead"
	obs.RemoteHead = "expected"
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the publish that did not land was not settled: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, "publish did not land") {
		t.Fatalf("the publish's outcome = %+v, want the proof that it did not land", last.Outcome)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "publish-1"); ok {
		t.Fatalf("a publish the observation proved did not land was read as a cancellation: %+v", got.History)
	}
}

// TestCancelReconcileSettlesRestackThatDidNotRun covers the proof a cancelled
// restack keeps: a checkout still standing at the head the journal recorded on
// the item's own branch is settled as a restack that rewrote nothing, never as
// a cancellation (D1 point 4).
func TestCancelReconcileSettlesRestackThatDidNotRun(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "restack-1", Kind: "restack", WorkerRole: "implementer"}, cancelReason, func(i *FactoryItem) {
		i.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "recorded", BaseSHA: "base"}}
	})
	obs := cancelIdleObservation()
	obs.HeadSHA = "recorded"
	obs.Branch = item.Branch
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the restack that rewrote nothing was not settled: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, "restack did not run") {
		t.Fatalf("the restack's outcome = %+v, want the proof that it rewrote nothing", last.Outcome)
	}
	if _, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "restack-1"); ok {
		t.Fatalf("a restack the observation proved rewrote nothing was read as a cancellation: %+v", got.History)
	}
}

// TestCancelReconcileHoldsParkWhileWorkerNotProvenIdle covers the park a
// cancellation interrupted whose worker is neither proven idle nor proven absent:
// an unknown reading is never proof, so the park is never sent again and the
// item asks the recovery question instead of risking a park mid-turn (D1).
func TestCancelReconcileHoldsParkWhileWorkerNotProvenIdle(t *testing.T) {
	for _, tc := range []struct {
		name        string
		observation FactoryObservation
	}{
		{
			name:        "an unknown runtime reading",
			observation: FactoryObservation{BaseSHA: "base"},
		},
		{
			name: "a turn that is still running",
			observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: false,
				ActiveWorkKnown: true, WorkIdle: true},
		},
		{
			name:        "a turn idle with unknown active work",
			observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := cancelReconcileItem(t, s, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer"}, cancelReason, nil)
			got, _ := cancelReconcileIn(t, s, item, tc.observation)

			last := got.Effects[len(got.Effects)-1]
			if last.Status != "uncertain" {
				t.Fatalf("a park whose worker was not proven idle was settled: %q %+v", last.Status, last)
			}
			if event, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "park-1"); ok {
				t.Fatalf("a park whose worker was not proven idle was reconciled: %q", event.Message)
			}
			if got.Decision == nil || got.Decision.Kind != "recovery" {
				t.Fatalf("decision = %+v, want the recovery question to stand", got.Decision)
			}
		})
	}
}

// TestCancelReconcileCountsOnlyRetriesTowardBudget covers the retry budget:
// only the cancel_reconciled entries that sent a step again spend an attempt,
// so a long-lived item whose earlier cancellations were all settled from the
// observation still settles or sends its next step again instead of escalating
// it to a person (D2).
func TestCancelReconcileCountsOnlyRetriesTowardBudget(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "implement-4", Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
	}, cancelReason, func(i *FactoryItem) {
		for n, id := range []string{"seed-1", "publish-1", "restack-1"} {
			kind := strings.Split(id, "-")[0]
			i.Effects = append(i.Effects, FactoryEffect{ID: id, Kind: kind, Status: "completed", WorkerRole: "implementer"})
			i.History = append(i.History, FactoryEvent{At: i.Effects[len(i.Effects)-1].CreatedAt.Add(time.Duration(n+1) * time.Second),
				Kind: factoryCancelReconciledEvent, EffectID: id,
				Message: "the " + kind + " step a cancellation interrupted is settled from the observation: the worker is absent or confirmed parked"})
			i.History = append(i.History, FactoryEvent{At: i.Effects[len(i.Effects)-1].CreatedAt.Add(time.Duration(n+1)*time.Second + 50*time.Millisecond),
				Kind: factoryCancelReconciledEvent, EffectID: id,
				Message: "the " + kind + " step a cancellation interrupted did not run: the observation proved it never started; the derivation runs the step again with no round charged"})
			i.History = append(i.History, FactoryEvent{At: i.Effects[len(i.Effects)-1].CreatedAt.Add(time.Duration(n+1)*time.Second + 100*time.Millisecond),
				Kind: factoryCancelReconciledEvent, EffectID: id,
				Message: "the " + kind + " step a cancellation interrupted is still unconfirmed: " + factoryCancelUnproved(FactoryEffect{Kind: kind}, FactoryObservation{}) + "; " + factoryCancelEscalatedMark})
		}
		// The newest effect is the one the budget is about.
		i.Effects = append(i.Effects, i.Effects[1])
		i.Effects = append(i.Effects[:1], i.Effects[2:]...)
	})
	got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

	last := got.Effects[len(got.Effects)-1]
	if last.ID != "implement-4" || last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("settled cancellations exhausted a later step's budget: %+v", last)
	}
	if got.Decision != nil {
		t.Fatalf("settled cancellations raised a decision for a person: %+v", got.Decision)
	}
}

// TestCancelReconcileKeepsStoppingOnEscalation covers the escalation a person's
// stop must survive: a stop under way when the cancellation ended the effect
// keeps the item in its stop rather than parking it on the recovery question,
// exactly as the generic recovery path kept it.
func TestCancelReconcileKeepsStoppingOnEscalation(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "seed-1", Kind: "seed", WorkerRole: "implementer"}, cancelReason, func(i *FactoryItem) {
		i.State = "stopping"
	})
	obs := cancelIdleObservation()
	obs.HeadSHA = "other"
	got, _ := cancelReconcileIn(t, s, item, obs)

	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question for the person", got.Decision)
	}
	if got.State != "stopping" {
		t.Fatalf("state = %q, want the item to stay in its stop", got.State)
	}
}

// TestCancelReconcileEscalatesOncePerEffect covers the escalation entry: an
// effect the pass left to a person is journalled once, so a later recovery
// pass raises no duplicate entry and no further question for it (D2).
func TestCancelReconcileEscalatesOncePerEffect(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "seed-1", Kind: "seed", WorkerRole: "implementer"}, cancelReason, nil)
	obs := cancelIdleObservation()
	obs.HeadSHA = "other"
	first, _ := cancelReconcileIn(t, s, item, obs)
	if first.Decision == nil || first.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question for the person", first.Decision)
	}
	second, _ := cancelReconcileIn(t, s, first, obs)

	count := 0
	for _, h := range second.History {
		if h.Kind == factoryCancelReconciledEvent && h.EffectID == "seed-1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("cancel_reconciled entries for the seed = %d, want the one the escalation wrote: %+v", count, second.History)
	}
	if second.Decision == nil || second.Decision.Kind != "recovery" || second.Decision.Reason != first.Decision.Reason {
		t.Fatalf("the second pass replaced the question: %+v, want %+v", second.Decision, first.Decision)
	}
}

// TestCancelReconcileSettlesReadyThatDidNotTake covers a cancelled set_ready
// whose observation shows the pull request still open and still draft at the
// head and base the step was derived for: the draft flag is proof the step
// never reached the pull request, so it is settled as one that did not run
// rather than sent to a person (D1 point 4).
func TestCancelReconcileSettlesReadyThatDidNotTake(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "set_ready-1", Kind: "set_ready", WorkerRole: "implementer",
		ExpectedHead: "head", ExpectedBase: "base",
	}, cancelReason, func(i *FactoryItem) {
		i.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
	})
	obs := cancelIdleObservation()
	obs.PR = &FactoryPR{Number: 1, HeadRef: item.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the ready step that never took was not settled: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, "set_ready") || !strings.Contains(last.Outcome.Error, "did not run") {
		t.Fatalf("the ready step's outcome = %+v, want the proof that it did not run", last.Outcome)
	}
	if got.Decision != nil {
		t.Fatalf("a ready step the observation proved did not take raised a decision: %+v", got.Decision)
	}
	event, ok := cancelHistoryEvent(got, factoryCancelReconciledEvent, "set_ready-1")
	if !ok || !strings.Contains(event.Message, "runs the step again") {
		t.Fatalf("the cancel_reconciled entry = %q, want it to say the derivation runs the step again", event.Message)
	}
}

// TestCancelReconcileSettlesDraftThatDidNotTake covers the mirror of the
// ready proof: a cancelled set_draft whose pull request still stands open and
// not draft at the recorded head and base never reached the pull request.
func TestCancelReconcileSettlesDraftThatDidNotTake(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "set_draft-1", Kind: "set_draft", WorkerRole: "implementer",
		ExpectedHead: "head", ExpectedBase: "base",
	}, cancelReason, func(i *FactoryItem) {
		i.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: false, HeadSHA: "head", BaseSHA: "base"}}
	})
	obs := cancelIdleObservation()
	obs.PR = &FactoryPR{Number: 1, HeadRef: item.Branch, BaseRef: "main", State: "open", Draft: false, HeadSHA: "head", BaseSHA: "base"}
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
		t.Fatalf("the draft step that never took was not settled: %+v", last)
	}
	if !strings.Contains(last.Outcome.Error, "set_draft") || !strings.Contains(last.Outcome.Error, "did not run") {
		t.Fatalf("the draft step's outcome = %+v, want the proof that it did not run", last.Outcome)
	}
	if got.Decision != nil {
		t.Fatalf("a draft step the observation proved did not take raised a decision: %+v", got.Decision)
	}
}

// cancelReconcileAgain journals one more effect on the item a previous pass
// settled, left uncertain by a cancellation: the shape a cancelled dispatch
// leaves, the recovery event recording the reason and the recovery decision.
func cancelReconcileAgain(t *testing.T, s *FactoryStore, item FactoryItem, effect FactoryEffect) FactoryItem {
	t.Helper()
	at := time.Date(2026, 12, 17, 8, 24, 19, 0, time.UTC)
	w := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}
	if effect.Worker == nil {
		effect.Worker = &w
	}
	effect.Status = "uncertain"
	effect.CreatedAt = at
	saved, err := s.Update(item.ID, "cancel-reconcile-again-"+effect.ID, item.Version, json.RawMessage(`{"cancelReconcile":true}`), func(dst *FactoryItem) error {
		dst.State = "recovering"
		dst.Effects = append(dst.Effects, effect)
		dst.History = append(dst.History, FactoryEvent{At: at.Add(time.Second), Kind: "recovery", EffectID: effect.ID, Message: cancelReason})
		factoryDecision(dst, "recovery", cancelReason, at.Add(time.Second))
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestCancelReconcileSettledCancelSpendsNoAttempt covers the budget a settled
// cancellation must not spend (D2): the journal's settled entries are the ones
// the reconciliation itself writes, not a hand-written message, and an item
// whose implements keep being cancelled and settled still settles the next one
// rather than escalating it to a person for a budget it never used.
func TestCancelReconcileSettledCancelSpendsNoAttempt(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{
		ID: "implement-1", Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
	}, cancelReason, nil)
	for n := 1; n <= factoryCancelRetryLimit+1; n++ {
		got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

		last := got.Effects[len(got.Effects)-1]
		if last.ID != fmt.Sprintf("implement-%d", n) || last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
			t.Fatalf("cancellation %d was not settled as one that did not run: %+v", n, last)
		}
		if got.Decision != nil {
			t.Fatalf("cancellation %d raised a decision for a person: %+v", n, got.Decision)
		}
		if retries := factoryCancelRetries(got, "implement"); retries != 0 {
			t.Fatalf("settled cancellation %d spent %d attempts towards the budget", n, retries)
		}
		if n == factoryCancelRetryLimit+1 {
			break
		}
		item = cancelReconcileAgain(t, s, got, FactoryEffect{
			ID: fmt.Sprintf("implement-%d", n+1), Kind: "implement", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		})
	}
}
