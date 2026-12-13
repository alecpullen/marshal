package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// runEffects is the controller's effects double for the completion's run
// choice: a pinned forge and observation, plus a Cancel that records every call
// it received, so a test can prove how many stops were asked for and for whom.
type runEffects struct {
	*loopEffects
	repo      Repo
	base      Forge
	factory   FactoryForge
	cancels   []string
	cancelErr error
	// target is the target branch's head a delivery choice reads through
	// mergeTargetHead; nil reads "base", the commit every fixture's round
	// stands on.
	target *string
}

func (e *runEffects) forge(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
	return e.repo, e.base, e.factory, Credential{}, nil
}

// mergeTargetHead answers the base every delivery pull request here records,
// so the merge check reads the evidence as current, or the head a test pinned.
func (e *runEffects) mergeTargetHead(context.Context, FactoryItem) (string, error) {
	if e.target != nil {
		return *e.target, nil
	}
	return "base", nil
}

func (e *runEffects) Cancel(_ context.Context, item FactoryItem) error {
	e.cancels = append(e.cancels, item.ID)
	return e.cancelErr
}

// runController is a controller over s whose forge, observation and
// cancellations the test owns.
func runController(s *FactoryStore, forge *batchForge, observation FactoryObservation, clock func() time.Time) (*FactoryController, *runEffects) {
	effects := &runEffects{
		loopEffects: &loopEffects{store: s, observation: observation},
		repo:        linkRepo(),
		base:        forge,
		factory:     forge,
	}
	c := NewFactoryController(s, effects, clock)
	c.admitAfterRecovery()
	return c, effects
}

// runJournal opens a journal holding one item whose delivery pull request is
// linked and whose run is still active: an implementer that is not parked and
// an implemented effect in flight.
func runJournal(t *testing.T, now time.Time, number int) (*FactoryStore, FactoryItem) {
	t.Helper()
	s, item := batchJournal(t, now, number)
	delivery := reviewedPR(number)
	delivery.State = "open"
	saved, err := s.Update(item.ID, "run-active", item.Version, json.RawMessage(`{"run":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = delivery.HeadRef
		dst.PRs = []FactoryPR{delivery}
		dst.Workers = []FactoryWorker{{AgentID: dst.ID + "-implementer", SessionID: "session", Role: "implementer"}}
		dst.Effects = []FactoryEffect{{ID: dst.ID + "-effect-1", Kind: "implement", Status: "dispatched"}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("run journal: %v", err)
	}
	return s, saved
}

// runOtherItem creates a second, unrelated item whose run is active, so a stop
// asked of one item can be proved not to reach another.
func runOtherItem(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "other-create"
	req.Title = "unrelated"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "other-active", created.Version, json.RawMessage(`{"other":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "implementing"
		dst.Branch = "marshal/factory/other"
		dst.Workers = []FactoryWorker{{AgentID: "other-implementer", SessionID: "session", Role: "implementer"}}
		dst.Effects = []FactoryEffect{{ID: "other-effect-1", Kind: "implement", Status: "dispatched"}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("other item: %v", err)
	}
	return saved
}

// settleRunEffect journals the in-flight effect completing, which is the
// boundary a continued run waits for before it is asked what comes next.
func settleRunEffect(t *testing.T, s *FactoryStore, id string, now time.Time) {
	t.Helper()
	current := currentItem(t, s, id)
	_, err := s.Update(id, "run-effect-completed", current.Version, json.RawMessage(`{"effect":"completed"}`), func(dst *FactoryItem) error {
		for n := range dst.Effects {
			if dst.Effects[n].Status == "dispatched" || dst.Effects[n].Status == "uncertain" {
				dst.Effects[n].Status = "completed"
			}
		}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("settle effect: %v", err)
	}
}

// preparedRun turns the fixture's in-flight effect into one that was prepared
// but never dispatched, with its worker already parked.
func preparedRun(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "run-prepared", item.Version, json.RawMessage(`{"prepared":true}`), func(dst *FactoryItem) error {
		dst.Workers[0].Parked = true
		dst.Effects[0].Status = "prepared"
		return nil
	}, now)
	if err != nil {
		t.Fatalf("prepared run: %v", err)
	}
	return saved
}

// completedRun journals an item the user already called done, which is what a
// stop that cannot be delivered must leave exactly as it found it.
func completedRun(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "run-completed", item.Version, json.RawMessage(`{"completed":true}`), func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		completion.Status = "complete"
		completion.Records = append(completion.Records, FactoryCompletionRecord{ID: "completion-" + dst.ID, At: now, Actor: factoryStudioRevisionActor, Goal: dst.Title})
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatalf("completed run: %v", err)
	}
	return saved
}

// runHistory reports whether the item journalled an event of this kind.
func runHistory(i FactoryItem, kind string) bool {
	for _, e := range i.History {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// runTick is one pass of the controller's tick.
func runTick(t *testing.T, c *FactoryController) {
	t.Helper()
	if err := c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
}

// TestCompletionContinueRun covers the run the user explicitly continued: a
// delivery pull request the completion merged does not close it. The effect in
// flight settles first, the checkout and its outputs stay, nothing is
// cancelled, and only then is the run asked what it does next — which is what
// blocks any new dispatch or publish against the merged pull request.
func TestCompletionContinueRun(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-run", RequestID: "merge-run", State: "complete", CompleteAfter: true, RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(12, "confirmed", "merged")},
	})
	merged := reviewedPR(12)
	merged.State = "merged"
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return now })

	runTick(t, c)
	inFlight := currentItem(t, s, item.ID)
	if inFlight.State != "implementing" || inFlight.Decision != nil {
		t.Fatalf("continued closure moved the run: %s %+v", inFlight.State, inFlight.Decision)
	}
	if len(inFlight.Workers) != 1 || inFlight.Workers[0].Parked || len(inFlight.Effects) != 1 || inFlight.Effects[0].Status != "dispatched" {
		t.Fatalf("continued closure touched the checkout: %+v %+v", inFlight.Workers, inFlight.Effects)
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("continued run cancelled: %v", effects.cancels)
	}
	if !runHistory(inFlight, "delivery_merge_continued") || runHistory(inFlight, "pr_closed") {
		t.Fatalf("continued closure history: %+v", inFlight.History)
	}

	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	decided := currentItem(t, s, item.ID)
	if decided.State != "needs_input" || decided.Decision == nil || decided.Decision.Kind != "delivery_decision" {
		t.Fatalf("continued run decision: %s %+v", decided.State, decided.Decision)
	}
	// The run waits for the person now, and a wait parks the idle worker so the
	// lane and slot go back to the factory (spec §3.3). The park is journalled
	// after the completed effect: the worker, its session and its checkout are
	// all kept, which is what the continued run was promised.
	if len(decided.Workers) != 1 || !decided.Workers[0].Parked {
		t.Fatalf("continued run lost its worker: %+v", decided.Workers)
	}
	if len(decided.Effects) != 2 || decided.Effects[0].Status != "completed" || decided.Effects[1].Kind != "park" || decided.Effects[1].Status != "completed" {
		t.Fatalf("continued run did not park while it waits: %+v", decided.Effects)
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("continued run cancelled after settling: %v", effects.cancels)
	}
	if len(decided.PRs) != 1 || decided.PRs[0].State != "merged" || decided.Completion == nil || decided.Completion.Batch == nil || decided.Completion.Batch.RunChoice != "continue" {
		t.Fatalf("continued run altered delivery: %+v", decided)
	}
}

// TestCompletionContinueAfterDeliveryMerge drives the same choice through the
// real batch: the completion merges the delivery pull request, and the run the
// user kept is asked what comes next only once the in-flight effect settled.
func TestCompletionContinueAfterDeliveryMerge(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{ObservedAt: now}, func() time.Time { return now })

	authorized := authorizeBatch(t, c, item, "merge-continue", "merge_and_complete", "squash", "continue", 12)
	if authorized.Completion.Batch == nil || authorized.Completion.Batch.RunChoice != "continue" {
		t.Fatalf("continue choice: %+v", authorized.Completion)
	}
	advanceBatches(t, c)
	merged := forge.prs[12]
	if len(forge.merges) != 1 || merged.State != "merged" {
		t.Fatalf("completion did not merge the delivery pull request: %+v %+v", forge.merges, merged)
	}
	done := currentItem(t, s, item.ID)
	if factoryCompletionStatus(done) != "complete" || len(done.Completion.Records) != 1 || done.State != "implementing" {
		t.Fatalf("completion after merge: %s %+v", done.State, done.Completion)
	}

	effects.observation = FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged}
	runTick(t, c)
	inFlight := currentItem(t, s, item.ID)
	if inFlight.Decision != nil || inFlight.State != "implementing" || inFlight.Effects[0].Status != "dispatched" {
		t.Fatalf("continued closure did not wait for the effect: %s %+v", inFlight.State, inFlight.Decision)
	}
	if len(effects.cancels) != 0 || len(forge.merges) != 1 {
		t.Fatalf("continued run reached the forge or the cancellation path: %v %+v", effects.cancels, forge.merges)
	}

	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	decided := currentItem(t, s, item.ID)
	if decided.Decision == nil || decided.Decision.Kind != "delivery_decision" || decided.State != "needs_input" {
		t.Fatalf("continued run decision: %s %+v", decided.State, decided.Decision)
	}
	if len(decided.Workers) != 1 || !decided.Workers[0].Parked || len(decided.PRs) != 1 || len(forge.merges) != 1 {
		t.Fatalf("continued run lost its worker or opened a replacement: %+v %+v", decided, forge.merges)
	}
	if factoryCompletionStatus(decided) != "complete" || len(decided.Completion.Records) != 1 || len(effects.cancels) != 0 {
		t.Fatalf("continued run altered completion: %+v %v", decided.Completion, effects.cancels)
	}
}

// TestCompletionStopObserved covers a run the user asked to stop: the intent is
// journalled and delivered once, a restart while stopping settles it from the
// journal without a second cancellation, and another item's run is untouched.
func TestCompletionStopObserved(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	other := runOtherItem(t, s, now)
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{ObservedAt: now}, func() time.Time { return now })

	authorizeBatch(t, c, item, "merge-stop", "merge_and_complete", "squash", "request_stop", 12)
	if len(effects.cancels) != 1 || effects.cancels[0] != item.ID {
		t.Fatalf("stop cancels: %v", effects.cancels)
	}
	requested := currentItem(t, s, item.ID)
	if requested.Completion == nil || requested.Completion.StopState != "requested" {
		t.Fatalf("stop intent: %+v", requested.Completion)
	}

	// A restart while stopping: the fresh controller settles the intent it finds
	// and never asks a second time.
	restarted, restartedEffects := runController(s, forge, FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
	}, func() time.Time { return now })
	runTick(t, restarted)
	stopped := currentItem(t, s, item.ID)
	if stopped.Completion.StopState != "stopped" {
		t.Fatalf("observed stop: %+v", stopped.Completion)
	}
	if len(restartedEffects.cancels) != 0 {
		t.Fatalf("restart cancelled again: %v", restartedEffects.cancels)
	}
	if !runHistory(stopped, "completion_stop_requested") || !runHistory(stopped, "completion_stop_stopped") {
		t.Fatalf("stop history: %+v", stopped.History)
	}
	if len(stopped.Workers) != 1 || stopped.Workers[0].Parked || len(stopped.Effects) != 1 {
		t.Fatalf("stop rewrote the run's ownership: %+v %+v", stopped.Workers, stopped.Effects)
	}

	// A settled stop neither replays nor is rewritten by a later tick.
	runTick(t, restarted)
	if again := currentItem(t, s, item.ID); again.Completion.StopState != "stopped" || len(restartedEffects.cancels) != 0 {
		t.Fatalf("stop replayed: %+v %v", again.Completion, restartedEffects.cancels)
	}
	untouched := currentItem(t, s, other.ID)
	if untouched.State != other.State || len(untouched.Workers) != 1 || len(untouched.Effects) != 1 || untouched.Effects[0].Status != "dispatched" || untouched.Completion != nil {
		t.Fatalf("unrelated item touched by another item's stop: %+v", untouched)
	}
	for _, id := range restartedEffects.cancels {
		if id == other.ID {
			t.Fatalf("stop reached the unrelated item: %v", restartedEffects.cancels)
		}
	}
}

// TestCompletionStopFailure covers a cancellation that cannot be delivered: the
// failure is journaled, never rewritten by a later observation, and the
// completion the user asked for is retained.
func TestCompletionStopFailure(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = completedRun(t, s, item, now)
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{ObservedAt: now}, func() time.Time { return now })
	effects.cancelErr = errors.New("the run's runtime would not stop")

	authorizeBatch(t, c, item, "merge-stop-failed", "merge_and_complete", "squash", "request_stop", 12)
	failed := currentItem(t, s, item.ID)
	if failed.Completion.StopState != "failed" {
		t.Fatalf("failed stop: %+v", failed.Completion)
	}
	if factoryCompletionStatus(failed) != "complete" || len(failed.Completion.Records) != 1 {
		t.Fatalf("failed stop lost the completion: %+v", failed.Completion)
	}
	if !runHistory(failed, "completion_stop_requested") || !runHistory(failed, "completion_stop_failed") {
		t.Fatalf("failed stop history: %+v", failed.History)
	}
	if len(effects.cancels) != 1 || effects.cancels[0] != item.ID {
		t.Fatalf("failed stop cancels: %v", effects.cancels)
	}

	// A journaled failure stays failed, and nothing asks the run again.
	effects.observation = FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now}
	runTick(t, c)
	if again := currentItem(t, s, item.ID); again.Completion.StopState != "failed" || len(effects.cancels) != 1 {
		t.Fatalf("failure rewritten: %+v %v", again.Completion, effects.cancels)
	}
}

// TestCompletionExternalClosureUnchanged proves the ordinary closure path is
// untouched: a delivery pull request closed or merged outside the completion —
// or a batch that merged a different pull request — still closes the item,
// completes its prepared work, and cancels its run exactly once.
func TestCompletionExternalClosureUnchanged(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name  string
		batch *FactoryMergeBatch
	}{
		{name: "no completion batch"},
		{name: "batch merged another pull request", batch: &FactoryMergeBatch{
			ID: "batch-external", RequestID: "merge-external", State: "complete", CompleteAfter: true, RunChoice: "continue",
			Steps: []FactoryMergeStep{seedStep(99, "confirmed", "merged")},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, item := runJournal(t, now, 12)
			if tc.batch != nil {
				item = seedBatch(t, s, item, *tc.batch)
			}
			merged := reviewedPR(12)
			merged.State = "merged"
			forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
			c, effects := runController(s, forge, FactoryObservation{
				RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
			}, func() time.Time { return now })

			runTick(t, c)
			closed := currentItem(t, s, item.ID)
			if closed.State != "stopping" || closed.Decision != nil {
				t.Fatalf("external closure: %s %+v", closed.State, closed.Decision)
			}
			if !runHistory(closed, "pr_closed") || runHistory(closed, "delivery_merge_continued") {
				t.Fatalf("external closure history: %+v", closed.History)
			}
			if len(closed.Effects) != 1 || closed.Effects[0].Status != "dispatched" {
				t.Fatalf("external closure completed an in-flight effect: %+v", closed.Effects)
			}
			if len(effects.cancels) != 1 || effects.cancels[0] != item.ID {
				t.Fatalf("external closure cancels: %v", effects.cancels)
			}
		})
	}

	t.Run("prepared effect", func(t *testing.T) {
		s, item := runJournal(t, now, 12)
		item = preparedRun(t, s, item, now)
		merged := reviewedPR(12)
		merged.State = "merged"
		forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
		c, effects := runController(s, forge, FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
		}, func() time.Time { return now })

		runTick(t, c)
		closed := currentItem(t, s, item.ID)
		if closed.State != "closed" || closed.Decision != nil {
			t.Fatalf("external closure: %s %+v", closed.State, closed.Decision)
		}
		if len(closed.Effects) != 1 || closed.Effects[0].Status != "completed" || closed.Effects[0].Outcome == nil || closed.Effects[0].Outcome.Error != "PR closed before dispatch" {
			t.Fatalf("prepared effect not completed by closure: %+v", closed.Effects)
		}
		if len(effects.cancels) != 0 {
			t.Fatalf("closed item cancelled: %v", effects.cancels)
		}
	})
}

// queuedBehind journals a second item the factory has not started, so a pass that
// stops at the first item is visible as one that never reached this one.
func queuedBehind(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "behind-create", "behind"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "behind-queued", created.Version, json.RawMessage(`{"behind":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "queued"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestTickContinuedDeliveryMergeDoesNotStarveOtherItemsOrBloatJournal covers the
// factory's starvation loop.
//
// A run the completion kept alive keeps a merged delivery pull request in the
// journal. Re-entering that closure on every pass appended a no-op entry and
// ended the tick at that item, so nothing behind it was ever scheduled and the
// continued run was rewritten forever without anything happening.
func TestTickContinuedDeliveryMergeDoesNotStarveOtherItemsOrBloatJournal(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-run", RequestID: "merge-run", State: "complete", CompleteAfter: true, RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(12, "confirmed", "merged")},
	})
	// Lanes for the item behind the run as well as for the run's own worker.
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatal(err)
	}
	merged := reviewedPR(12)
	merged.State = "merged"
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, _ := runController(s, forge, FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return now })
	behind := queuedBehind(t, s, now)

	runTick(t, c)
	if current, err := s.Get(behind.ID); err != nil {
		t.Fatal(err)
	} else if len(current.Effects) == 0 {
		t.Fatalf("the pass journalled the closure and ended before the item behind it: %+v", current)
	}

	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	decided := currentItem(t, s, item.ID)
	if decided.Decision == nil || decided.Decision.Kind != "delivery_decision" {
		t.Fatalf("continued run decision: %s %+v", decided.State, decided.Decision)
	}
	// The run asks its own question and, waiting for the person, parks its
	// worker. From there a pass has nothing left to write to it.
	settled := currentItem(t, s, item.ID)
	version, history := settled.Version, len(settled.History)
	for pass := 0; pass < 3; pass++ {
		runTick(t, c)
	}
	after := currentItem(t, s, item.ID)
	if after.Version != version || len(after.History) != history {
		t.Fatalf("the continued run was rewritten on a later pass: version %d→%d, history %d→%d",
			version, after.Version, history, len(after.History))
	}
}

// historyKinds reports the kinds of the events before did not have, so a test
// that expects the journal to stay put can say what was written instead.
func historyKinds(before, after []FactoryEvent) []string {
	start := len(before)
	if start > len(after) {
		start = len(after)
	}
	kinds := make([]string, 0, len(after)-start)
	for _, e := range after[start:] {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}

// TestTickContinuedMergeUnderAnotherDecisionJournalsNothing covers the other half
// of the closure skip: the merge is recorded once, and the item is not rewritten
// while it waits for the person for some other reason.
//
// A continued run whose effect settled into a worker's question — a failed
// worker, an exhausted allowance or a recovery hold the item the same way — keeps
// the merged pull request in its journal with nothing in flight. Only the
// delivery question counted as recorded, so every pass re-entered the closure,
// changed nothing, and bumped the version: the journal grew for as long as the
// person took to answer.
func TestTickContinuedMergeUnderAnotherDecisionJournalsNothing(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-run", RequestID: "merge-run", State: "complete", CompleteAfter: true, RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(12, "confirmed", "merged")},
	})
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatal(err)
	}
	// The run's effect settled, the completion merged the delivery pull request,
	// and the item waits on a worker's question: the merge is journal history now
	// and nothing is in flight.
	waiting, err := s.Update(item.ID, "continued-question", item.Version, json.RawMessage(`{"question":true}`), func(dst *FactoryItem) error {
		for n := range dst.Effects {
			if dst.Effects[n].Status == "dispatched" || dst.Effects[n].Status == "uncertain" {
				dst.Effects[n].Status = "completed"
			}
		}
		dst.PRs[len(dst.PRs)-1].State = "merged"
		factoryQuestionDecision(dst, "which base does the continued run target?", "the reviewer asks what the run does next", now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	merged := reviewedPR(12)
	merged.State = "merged"
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	// The clock moves, because an item waiting on a person is re-read only every
	// factoryWaitingObserveEvery: a frozen clock would leave this item unobserved
	// and prove nothing about the closure pass.
	current := now
	c, _ := runController(s, forge, FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return current })

	// One pass lets the scheduler settle the waiting item — its worker parks and
	// the question stands. The item is re-read only every
	// factoryWaitingObserveEvery, and the first read after that hold is the one
	// that brings the delivery association up to date, so it is spent before the
	// baseline: what follows must write nothing at all.
	runTick(t, c)
	settled := currentItem(t, s, waiting.ID)
	if settled.Decision == nil || settled.Decision.Kind != "question" {
		t.Fatalf("the continued run lost its question: %s %+v", settled.State, settled.Decision)
	}
	current = current.Add(factoryWaitingObserveEvery + time.Minute)
	runTick(t, c)
	settled = currentItem(t, s, waiting.ID)
	version := settled.Version
	for pass := 0; pass < 3; pass++ {
		current = current.Add(factoryWaitingObserveEvery + time.Minute)
		runTick(t, c)
	}
	after := currentItem(t, s, waiting.ID)
	if after.Version != version {
		t.Fatalf("a continued merge under another decision was journalled again: version %d→%d, state %s, new history %v",
			version, after.Version, after.State, historyKinds(settled.History, after.History))
	}
	if after.Decision == nil || after.Decision.Kind != "question" {
		t.Fatalf("the question was replaced while the merge was re-read: %s %+v", after.State, after.Decision)
	}
}

// stoppingDelegatedEffects is a stopping turn's effects double: a child projection
// the test settles when it likes, and cancellations that can fail, so a test can
// prove one item's trouble does not end the pass.
type stoppingDelegatedEffects struct {
	*loopEffects
	mu          sync.Mutex
	projection  FactoryChildSession
	cancelErrs  []error
	cancelCalls int
}

func (f *stoppingDelegatedEffects) ObserveChildren(context.Context, FactoryItem, FactoryDelegatedTurn) (FactoryChildSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.projection, nil
}

func (f *stoppingDelegatedEffects) CancelChildren(context.Context, FactoryItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelCalls++
	if f.cancelCalls <= len(f.cancelErrs) {
		return f.cancelErrs[f.cancelCalls-1]
	}
	return nil
}

func (f *stoppingDelegatedEffects) settleChildren() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.projection = FactoryChildSession{SessionID: "s1", Known: true,
		Children: []FactoryChild{{SessionID: "s1", ID: 7, Status: "done", Terminal: true}}}
}

func (f *stoppingDelegatedEffects) cancels() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cancelCalls
}

// stoppingDelegatedItem journals a stop over a turn that handed back delegated
// work whose child is still running.
func stoppingDelegatedItem(t *testing.T, s *FactoryStore, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "stopping-create", "stopping"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "stopping-turn", created.Version, json.RawMessage(`{"stopping":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "stopping"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{{AgentID: "agent-s1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Worker: &dst.Workers[0], ExpectedBase: "base",
			Delegated: &FactoryDelegatedTurn{
				EffectID: "op1", WorkerID: "agent-s1", SessionID: "s1", ParentTurnID: "turn:1",
				ChildIDs: []int64{7}, State: factoryDelegatedDispatched,
			},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestStoppingDelegatedItemSettlesAndDoesNotStarveFactory covers a stop over a
// turn that handed back delegated work.
//
// A cancellation the destination does not acknowledge is that item's own trouble:
// it is journalled against the item and the pass still schedules what is beside
// it. Once every child is proven terminal the effect settles, and the item's own
// stop path parks the worker and stops it — without waiting for a restart.
func TestStoppingDelegatedItemSettlesAndDoesNotStarveFactory(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatal(err)
	}
	item := stoppingDelegatedItem(t, s, now)
	behind := queuedBehind(t, s, now)
	effects := &stoppingDelegatedEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
			Workers: []FactoryWorker{{AgentID: "agent-s1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}},
		}},
		projection: FactoryChildSession{SessionID: "s1", Known: true,
			Children: []FactoryChild{{SessionID: "s1", ID: 7, Status: "running"}}},
		cancelErrs: []error{errors.New("the destination did not take the cancellation")},
	}
	c := NewFactoryController(s, effects, func() time.Time { return now })
	c.admitAfterRecovery()

	// The pass whose cancellation failed still visits the items beside this one.
	runTick(t, c)
	if got := effects.cancels(); got != 1 {
		t.Fatalf("the stopping turn was cancelled %d times, want the one attempt", got)
	}
	if current, err := s.Get(behind.ID); err != nil {
		t.Fatal(err)
	} else if len(current.Effects) == 0 {
		t.Fatalf("a cancellation error ended the pass before the items behind it: %+v", current)
	}
	stopping := currentItem(t, s, item.ID)
	if stopping.State != "stopping" || len(stopping.Effects) != 1 || stopping.Effects[0].Status != "dispatched" {
		t.Fatalf("the stopping turn settled before its children: %s %+v", stopping.State, stopping.Effects)
	}

	// The child finishes: the turn's effect settles, the worker parks and the
	// item stops.
	effects.settleChildren()
	done := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool { return i.State == "stopped" })
	for _, e := range done.Effects {
		if e.Status == "dispatched" || e.Status == "uncertain" {
			t.Fatalf("the stopped item kept an effect in flight: %+v", done.Effects)
		}
	}
	if len(done.Workers) != 1 || !done.Workers[0].Parked {
		t.Fatalf("the stopped item kept a live worker: %+v", done.Workers)
	}
}
