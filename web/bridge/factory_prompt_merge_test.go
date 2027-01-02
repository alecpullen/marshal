package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// readyMergeJournal is an item whose set_ready effect completed at the delivery
// pull request's head, whose state has not yet been moved to ready by a later
// pass, and whose implementer is parked.
func readyMergeJournal(t *testing.T, now time.Time, mutate func(*FactoryItem)) (*FactoryStore, FactoryItem) {
	t.Helper()
	s, item := batchJournal(t, now, 12)
	pr := reviewedPR(12)
	pr.Draft = false
	pr.HeadRef = "marshal/factory/item"
	saved, err := s.Update(item.ID, "ready-merge", item.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Branch = pr.HeadRef
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.PRs = []FactoryPR{pr}
		dst.Workers = []FactoryWorker{{AgentID: dst.ID + "-implementer", SessionID: "session", Role: "implementer", Parked: true}}
		dst.Effects = []FactoryEffect{
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1},
			{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &dst.Workers[0]},
			{ID: "set-ready-1", Kind: "set_ready", Status: "completed", ExpectedHead: pr.HeadSHA, ExpectedBase: "base", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "set-ready-1", Confirmed: true}},
		}
		if mutate != nil {
			mutate(dst)
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("ready merge journal: %v", err)
	}
	return s, saved
}

// mergedReadyObservation is the forge's answer when the delivery pull request
// merged at pr's head.
func mergedReadyObservation(pr FactoryPR, now time.Time) FactoryObservation {
	merged := pr
	merged.State = "merged"
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}
}

// readyMergeTick runs one controller pass over the item with the observation
// and returns the item as the journal holds it afterwards.
func readyMergeTick(t *testing.T, s *FactoryStore, item FactoryItem, obs FactoryObservation, now time.Time) (*FactoryController, FactoryItem) {
	t.Helper()
	c := NewFactoryController(s, &loopEffects{store: s, observation: obs}, func() time.Time { return now })
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	return c, currentItem(t, s, item.ID)
}

// TestMergeStraightAfterReadyClosesTheItem covers the item the factory had just
// taken out of draft: set_ready completed at the merged head within seconds and
// the item's state had not yet been rewritten to ready. The merge closes the
// item with no question and releases its worker as a ready item's merge does.
func TestMergeStraightAfterReadyClosesTheItem(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, nil)
	c, closed := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if closed.State != "closed" || closed.Decision != nil {
		t.Fatalf("a merge straight after set_ready = %s %+v, want closed with no decision", closed.State, closed.Decision)
	}
	if len(closed.PRs) == 0 || closed.PRs[len(closed.PRs)-1].State != "merged" {
		t.Fatalf("the merge was not journalled: %+v", closed.PRs)
	}
	if !runHistory(closed, "pr_closed") || runHistory(closed, "delivery_merge_continued") || runHistory(closed, "delivery_decision") {
		t.Fatalf("the closure history = %+v, want an ordinary closure", closed.History)
	}
	if len(closed.Workers) != 1 || !closed.Workers[0].Parked {
		t.Fatalf("the closure dropped or resumed the worker: %+v", closed.Workers)
	}
	if _, active := c.OwnsAgent(item.Workers[0].AgentID); active {
		t.Fatalf("the closed item still controls its worker %s", item.Workers[0].AgentID)
	}
}

// TestMergeAtAnotherHeadStillAsks covers a pull request merged at a head other
// than the one the completed set_ready was for: the factory did not say that
// head was ready, so the delivery question is asked as before.
func TestMergeAtAnotherHeadStillAsks(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, nil)
	obs := mergedReadyObservation(item.PRs[0], now)
	obs.PR.HeadSHA = "another-head"
	_, got := readyMergeTick(t, s, item, obs, now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge at another head = %s %+v, want the delivery question", got.State, got.Decision)
	}
}

// TestMergeAfterALaterStepStillAsks covers a completed step after the set_ready:
// the factory said the earlier head was ready, but work continued on it, so the
// merge is not the ready step's and the delivery question stands.
func TestMergeAfterALaterStepStillAsks(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1})
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge after a later step = %s %+v, want the delivery question", got.State, got.Decision)
	}
}

// TestMergeOfADraftStillAsks covers a pull request merged while it was still a
// draft with no completed set_ready: the factory had not said the work was
// finished, so the delivery question is asked.
func TestMergeOfADraftStillAsks(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		dst.PRs[0].Draft = true
		dst.Effects = dst.Effects[:len(dst.Effects)-1]
		dst.Effects = append(dst.Effects, FactoryEffect{ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, ExpectedHead: dst.PRs[0].HeadSHA})
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a draft merge = %s %+v, want the delivery question", got.State, got.Decision)
	}
}

// TestMergeWithAnOpenQuestionStillAsks covers a merge at the ready head while a
// question is open: the question is superseded by the delivery question, as it
// is today, rather than closing over an answer the person had not given.
func TestMergeWithAnOpenQuestionStillAsks(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		factoryDecision(dst, "question", "which fix should the ready work take?", now)
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge over an open question = %s %+v, want the delivery question", got.State, got.Decision)
	}
	if !runHistory(got, "question_superseded") {
		t.Fatalf("the open question was not superseded: %+v", got.History)
	}
}

// TestMergeAfterANewApprovalRevisionStillAsks covers a set_ready completed under
// revision 1, after which revision 2 approved more work before the state became
// ready: the ready step no longer stands for the approved work in force, so the
// person must decide what happens to the new work rather than the item closing.
func TestMergeAfterANewApprovalRevisionStillAsks(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		next := dst.Approvals[0]
		next.Revision = 2
		next.Plan = next.Plan + "\nmore work"
		next.PlanHash = FactoryPlanHash(next.Plan, next.Spec)
		next.ApprovedAt = now
		dst.Approvals = append(dst.Approvals, next)
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge after a new approval revision = %s %+v, want the delivery question", got.State, got.Decision)
	}
}

// TestMergeAfterARouteOnlyRevisionStillCloses covers a revision that only moved
// a route: it approves the same work, so the completed set_ready still stands
// and the merge closes the item as before.
func TestMergeAfterARouteOnlyRevisionStillCloses(t *testing.T) {
	now := time.Date(2026, 12, 23, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		next := dst.Approvals[0]
		next.Revision = 2
		next.RouteOnly = true
		dst.Approvals = append(dst.Approvals, next)
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "closed" || got.Decision != nil {
		t.Fatalf("a merge after a route-only revision = %s %+v, want closed with no decision", got.State, got.Decision)
	}
}

// TestAMergeAfterAFailedReturnToDraftClosesTheItem covers E2: the factory
// called the merged head ready and has done nothing since but try to return it
// to draft, and that attempt never confirmed. The merge closes the item within
// two ticks without asking the delivery question.
func TestAMergeAfterAFailedReturnToDraftClosesTheItem(t *testing.T) {
	now := time.Date(2027, 1, 2, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		dst.State = "needs_input"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "set-draft-1", Kind: "set_draft", Status: "uncertain",
			ExpectedHead: dst.PRs[0].HeadSHA, ExpectedBase: "base", ApprovalRevision: 1,
		})
		factoryDecision(dst, "recovery", "set_draft outcome or worker ownership unconfirmed", now.Add(-time.Minute))
	})
	obs := mergedReadyObservation(item.PRs[0], now)
	c, closed := readyMergeTick(t, s, item, obs, now)
	if closed.State != "closed" {
		c, closed = readyMergeTick(t, s, closed, obs, now)
		_ = c
	}
	if closed.State != "closed" || closed.Decision != nil {
		t.Fatalf("a merge after a failed return to draft = %s %+v, want closed with no decision", closed.State, closed.Decision)
	}
	if runHistory(closed, "delivery_decision") {
		t.Fatalf("a merge after a failed return to draft asked the delivery question: %+v", closed.History)
	}
}

// TestAMergeAfterASuccessfulReturnToDraftStillAsks covers the mirror of E2: the
// return to draft completed, so the factory did something after calling the
// head ready and the merge asks what the run does next.
func TestAMergeAfterASuccessfulReturnToDraftStillAsks(t *testing.T) {
	now := time.Date(2027, 1, 2, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, func(dst *FactoryItem) {
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "set-draft-1", Kind: "set_draft", Status: "completed",
			ExpectedHead: dst.PRs[0].HeadSHA, ExpectedBase: "base", ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "set-draft-1", Confirmed: true},
		})
	})
	_, got := readyMergeTick(t, s, item, mergedReadyObservation(item.PRs[0], now), now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge after a successful return to draft = %s %+v, want the delivery question", got.State, got.Decision)
	}
}

// TestAMergeOfAnotherHeadStillAsks covers E2's exact-head rule: a merge of a
// head the set_ready did not confirm still asks the delivery question.
func TestAMergeOfAnotherHeadStillAsks(t *testing.T) {
	now := time.Date(2027, 1, 2, 5, 20, 30, 0, time.UTC)
	s, item := readyMergeJournal(t, now, nil)
	obs := mergedReadyObservation(item.PRs[0], now)
	obs.PR.HeadSHA = "another-head"
	_, got := readyMergeTick(t, s, item, obs, now)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merge of another head = %s %+v, want the delivery question", got.State, got.Decision)
	}
}
