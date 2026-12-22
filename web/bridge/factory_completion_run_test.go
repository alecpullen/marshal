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
	// targetBranchHead; nil reads "base", the commit every fixture's round
	// stands on.
	target *string
}

func (e *runEffects) forge(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
	return e.repo, e.base, e.factory, Credential{}, nil
}

// targetBranchHead answers "base", the commit every fixture's round stands on,
// or the head a test pinned, as the base a new_pr delivery choice reads.
func (e *runEffects) targetBranchHead(context.Context, FactoryItem) (string, error) {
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

// TestCompletionCompleteAndMergeFinishesTheRun covers the completion the person
// started with Complete and merge: the merge it made finishes the run, in the
// same journal update that records the merge, and nothing is asked (design D3).
// The closing steps are the finish choice's — the turn in flight is stopped, the
// item settles closed — and the history says whose decision ended the run.
func TestCompletionCompleteAndMergeFinishesTheRun(t *testing.T) {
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
	finished := currentItem(t, s, item.ID)
	if finished.Decision != nil {
		t.Fatalf("Complete and merge asked what the run does next: %s %+v", finished.State, finished.Decision)
	}
	if finished.State != "stopping" {
		t.Fatalf("Complete and merge left the run %s, want the finish's stopping", finished.State)
	}
	event, ok := historyOf(finished, "delivery_finished")
	if want := "the person's Complete and merge merged delivery pull request #12; the run ends here"; !ok || event.Message != want {
		t.Fatalf("the history does not say the person's Complete and merge finished the run: %+v", finished.History)
	}
	if runHistory(finished, "delivery_merge_continued") || runHistory(finished, "pr_closed") {
		t.Fatalf("the finished run journalled another closure: %+v", finished.History)
	}
	if len(finished.PRs) != 1 || finished.PRs[0].State != "merged" {
		t.Fatalf("the finished run lost the merge: %+v", finished.PRs)
	}
	// The run ends where the merge left it: the turn in flight is stopped, and
	// the completed merge is the only thing the item holds.
	if len(effects.cancels) != 1 || effects.cancels[0] != item.ID {
		t.Fatalf("the finished run's turn was not stopped: %v", effects.cancels)
	}
	runTick(t, c)
	settled := currentItem(t, s, item.ID)
	if settled.Decision != nil || (settled.State != "stopping" && settled.State != "closed") {
		t.Fatalf("the finished run did not settle: %s %+v", settled.State, settled.Decision)
	}
	for pass := 0; pass < 3; pass++ {
		runTick(t, c)
	}
	if after := currentItem(t, s, item.ID); after.Version != settled.Version {
		t.Fatalf("the finished run was rewritten on a later pass: %v", historyKinds(settled.History, after.History))
	}
}

// TestCompletionCompleteAndMergeAfterDeliveryMerge drives the finish through the
// real batch: the completion's own merge of the delivery pull request ends the
// run it kept, with no question raised and the completion recorded once.
func TestCompletionCompleteAndMergeAfterDeliveryMerge(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{ObservedAt: now}, func() time.Time { return now })

	authorized := authorizeBatch(t, c, item, "merge-complete", "merge_and_complete", "squash", "continue", 12)
	if authorized.Completion.Batch == nil || authorized.Completion.Batch.RunChoice != "continue" || !authorized.Completion.Batch.CompleteAfter {
		t.Fatalf("Complete and merge choice: %+v", authorized.Completion)
	}
	advanceBatches(t, c)
	merged := forge.prs[12]
	if len(forge.merges) != 1 || merged.State != "merged" {
		t.Fatalf("the completion did not merge the delivery pull request: %+v %+v", forge.merges, merged)
	}
	done := currentItem(t, s, item.ID)
	if factoryCompletionStatus(done) != "complete" || len(done.Completion.Records) != 1 || done.State != "implementing" {
		t.Fatalf("completion after merge: %s %+v", done.State, done.Completion)
	}

	effects.observation = FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged}
	runTick(t, c)
	finished := currentItem(t, s, item.ID)
	if finished.Decision != nil || finished.State != "stopping" {
		t.Fatalf("Complete and merge left the run %s with decision %+v, want the finish's stopping", finished.State, finished.Decision)
	}
	if _, ok := historyOf(finished, "delivery_finished"); !ok {
		t.Fatalf("the merge did not record the person's Complete and merge finishing the run: %+v", finished.History)
	}
	if len(effects.cancels) != 1 || len(forge.merges) != 1 {
		t.Fatalf("the finished run cancelled %v and merged %+v, want one of each", effects.cancels, forge.merges)
	}
	if factoryCompletionStatus(finished) != "complete" || len(finished.Completion.Records) != 1 {
		t.Fatalf("the finish altered the completion: %+v", finished.Completion)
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

// TestCompletionForgeMergeAsksWhatTheRunDoes covers a merge nobody in the
// factory made: the delivery pull request was merged on the forge while the run
// was going. The run is kept — its worker, its checkout and its outputs — and
// the item stops on the delivery question instead of being closed. Only the
// person's own Complete and merge finishes a run (design D3).
func TestCompletionForgeMergeAsksWhatTheRunDoes(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	merged := reviewedPR(12)
	merged.State = "merged"
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return now })

	runTick(t, c)
	inFlight := currentItem(t, s, item.ID)
	if inFlight.Decision != nil || inFlight.State != "implementing" || inFlight.Effects[0].Status != "dispatched" {
		t.Fatalf("the merge did not wait for the effect in flight: %s %+v", inFlight.State, inFlight.Decision)
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("a merge nobody decided about cancelled the run: %v", effects.cancels)
	}
	if !runHistory(inFlight, "delivery_merge_continued") || runHistory(inFlight, "pr_closed") {
		t.Fatalf("merge history: %+v", inFlight.History)
	}

	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	asked := currentItem(t, s, item.ID)
	if asked.State != "needs_input" || asked.Decision == nil || asked.Decision.Kind != "delivery_decision" {
		t.Fatalf("the merge nobody decided about did not ask: %s %+v", asked.State, asked.Decision)
	}
	if len(asked.Workers) != 1 || !asked.Workers[0].Parked {
		t.Fatalf("the asked run lost its worker: %+v", asked.Workers)
	}
	if len(asked.PRs) != 1 || asked.PRs[0].State != "merged" {
		t.Fatalf("the asked run lost the merge: %+v", asked.PRs)
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("the asked run was cancelled: %v", effects.cancels)
	}
}

// TestCompletionMergeOnlyAsksWhatTheRunDoes covers a completion the person
// authorized to merge only: the merge lands the work but does not complete the
// item, so the run it kept is asked what it does next rather than finished.
func TestCompletionMergeOnlyAsksWhatTheRunDoes(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-merge-only", RequestID: "merge-only", State: "complete", RunChoice: "continue",
		Steps: []FactoryMergeStep{seedStep(12, "confirmed", "merged")},
	})
	merged := reviewedPR(12)
	merged.State = "merged"
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c, effects := runController(s, forge, FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return now })

	runTick(t, c)
	settleRunEffect(t, s, item.ID, now)
	runTick(t, c)
	asked := currentItem(t, s, item.ID)
	if asked.State != "needs_input" || asked.Decision == nil || asked.Decision.Kind != "delivery_decision" {
		t.Fatalf("a Merge only completion did not ask what the run does next: %s %+v", asked.State, asked.Decision)
	}
	if factoryCompletionStatus(asked) == "complete" {
		t.Fatalf("a Merge only completion completed the item: %+v", asked.Completion)
	}
	if len(effects.cancels) != 0 {
		t.Fatalf("the asked run was cancelled: %v", effects.cancels)
	}
}

// TestCompletionClosureNobodyMustDecide proves the ordinary closure path still
// closes an item whose merge nobody has to decide about: a pull request closed
// without merging lands no work, a completed item has nothing left to answer,
// and a prepared step is completed by the closure exactly as before.
func TestCompletionClosureNobodyMustDecide(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	t.Run("closed without merging", func(t *testing.T) {
		s, item := runJournal(t, now, 12)
		closedPR := reviewedPR(12)
		closedPR.State = "closed"
		forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
		c, effects := runController(s, forge, FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &closedPR,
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

	t.Run("a completed item", func(t *testing.T) {
		s, item := runJournal(t, now, 12)
		item = completedRun(t, s, item, now)
		merged := reviewedPR(12)
		merged.State = "merged"
		forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
		c, effects := runController(s, forge, FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
		}, func() time.Time { return now })

		runTick(t, c)
		closed := currentItem(t, s, item.ID)
		if closed.State != "stopping" || closed.Decision != nil {
			t.Fatalf("a completed item's closure: %s %+v", closed.State, closed.Decision)
		}
		if !runHistory(closed, "pr_closed") || runHistory(closed, "delivery_finished") {
			t.Fatalf("a completed item's closure history: %+v", closed.History)
		}
		if len(effects.cancels) != 1 || effects.cancels[0] != item.ID {
			t.Fatalf("a completed item's closure cancels: %v", effects.cancels)
		}
	})

	t.Run("prepared effect", func(t *testing.T) {
		s, item := runJournal(t, now, 12)
		item = completedRun(t, s, item, now)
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

// TestTickFinishedDeliveryMergeDoesNotStarveOtherItemsOrBloatJournal covers the
// factory's starvation loop.
//
// A run whose delivery pull request merged keeps a merged pull request in its
// journal for the rest of its life. Re-entering that closure on every pass
// appended a no-op entry and ended the tick at that item, so nothing behind it
// was ever scheduled and the run was rewritten forever without anything
// happening.
func TestTickFinishedDeliveryMergeDoesNotStarveOtherItemsOrBloatJournal(t *testing.T) {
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
	c, effects := runController(s, forge, FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now, PR: &merged,
	}, func() time.Time { return now })
	behind := queuedBehind(t, s, now)

	runTick(t, c)
	if current, err := s.Get(behind.ID); err != nil {
		t.Fatal(err)
	} else if len(current.Effects) == 0 {
		t.Fatalf("the pass journalled the closure and ended before the item behind it: %+v", current)
	}

	// The pass that journalled the merge also finished the run, and the stop it
	// took settles on the pass after it. Once the item is closed, nothing about
	// it is written again: the merged pull request its journal holds is not the
	// closure's to read a second time.
	runTick(t, c)
	closed := currentItem(t, s, item.ID)
	if (closed.State != "stopping" && closed.State != "closed") || closed.Decision != nil {
		t.Fatalf("the finished run did not settle: %s %+v", closed.State, closed.Decision)
	}
	cancelled := len(effects.cancels)
	version, history := closed.Version, len(closed.History)
	for pass := 0; pass < 3; pass++ {
		runTick(t, c)
	}
	after := currentItem(t, s, item.ID)
	if after.Version != version || len(after.History) != history {
		t.Fatalf("the finished run was rewritten on a later pass: version %d→%d, history %d→%d",
			version, after.Version, history, len(after.History))
	}
	if after.Decision != nil || len(effects.cancels) != cancelled {
		t.Fatalf("a later pass asked or stopped the finished run again: %+v %v", after.Decision, effects.cancels)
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

// TestStuckMergedItemIsAskedOnNextPass covers an item stuck exactly the way
// the Studio redesign round was: a run kept by a completion that merged the
// delivery pull request but did not complete it — a Merge only — settles into a
// worker's question with the merged pull request in its journal and nothing in
// flight. Only the delivery question counts as the closure having been dealt
// with (design D1, D4), so the next pass replaces that question with the
// delivery question instead of leaving the item asking about work that has
// merged. Once it is asked, later passes write nothing at all.
func TestStuckMergedItemIsAskedOnNextPass(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, item := runJournal(t, now, 12)
	item = seedBatch(t, s, item, FactoryMergeBatch{
		ID: "batch-run", RequestID: "merge-run", State: "complete", RunChoice: "continue",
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

	// One pass finds the merge journalled and the item with nothing in flight:
	// the question it was parked on is superseded by the delivery question.
	runTick(t, c)
	asked := currentItem(t, s, waiting.ID)
	if asked.State != "needs_input" || asked.Decision == nil || asked.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merged item stuck on a question was not asked what the run does next: %s %+v", asked.State, asked.Decision)
	}
	superseded, ok := historyOf(asked, "question_superseded")
	if !ok || superseded.Message != "pull request #12 merged, so this no longer needs an answer: which base does the continued run target?" {
		t.Fatalf("the superseded question = %+v, want the worker's words with the pull request's number", superseded)
	}
	// Once the item is asked, nothing about it is written again: the delivery
	// question is the closure dealt with, so the journal stays put.
	version, history := asked.Version, len(asked.History)
	for pass := 0; pass < 3; pass++ {
		current = current.Add(factoryWaitingObserveEvery + time.Minute)
		runTick(t, c)
	}
	after := currentItem(t, s, waiting.ID)
	if after.Version != version {
		t.Fatalf("the asked merge was journalled again: version %d→%d, state %s, new history %v",
			version, after.Version, after.State, historyKinds(asked.History, after.History))
	}
	if after.Decision == nil || after.Decision.Kind != "delivery_decision" || len(after.History) != history {
		t.Fatalf("the delivery question was replaced on a later pass: %s %+v", after.State, after.Decision)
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
