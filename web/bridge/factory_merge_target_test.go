package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// movingTargetForge is a batch forge whose merges move the target branch, as a
// merge on a real forge does: each merge it applies is followed by onMerge.
type movingTargetForge struct {
	*batchForge
	onMerge func(FactoryPRMergeRequest)
}

func (f *movingTargetForge) MergeFactoryPR(ctx context.Context, repo Repo, req FactoryPRMergeRequest, cred Credential) error {
	err := f.batchForge.MergeFactoryPR(ctx, repo, req, cred)
	if pr, ok := f.prs[req.Number]; ok && pr.State == "merged" && f.onMerge != nil {
		f.onMerge(req)
	}
	return err
}

// targetMergeController is a batch controller whose target branch head is
// *target, read through the merge check's seam.
func targetMergeController(s *FactoryStore, forge Forge, factory FactoryForge, target *string, clock func() time.Time) *FactoryController {
	effects := &batchEffects{loopEffects: &loopEffects{store: s}, repo: linkRepo(), base: forge, factory: factory, target: target}
	return NewFactoryController(s, effects, clock)
}

// mergeReadyItem authorizes the merge of the ready item's delivery pull request
// #12 at its reviewed head.
func mergeReadyItem(t *testing.T, c *FactoryController, item FactoryItem, requestID string, number int, head string) {
	t.Helper()
	cmd := mergeCommand("merge_and_complete", "squash", "continue", number)
	cmd.PRs[0].HeadSHA = head
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: requestID, Kind: "merge_and_complete", ExpectedVersion: item.Version, Completion: cmd}); err != nil {
		t.Fatal(err)
	}
}

// TestMergeOnTheTargetTheChecksRanAgainstMergesAsBefore proves the check costs
// nothing when the evidence is current: the target branch's head is the base
// the round stands on, so the reviewed merge is sent and confirmed.
func TestMergeOnTheTargetTheChecksRanAgainstMergesAsBefore(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 47, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := "base"
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	advanceBatches(t, c)

	if len(forge.merges) != 1 || forge.merges[0].HeadSHA != "head" {
		t.Fatalf("merges sent: %+v, want the one reviewed merge", forge.merges)
	}
	merged := currentItem(t, s, item.ID)
	if merged.Completion.Batch.State != "complete" || factoryHistoryHas(merged, factoryEventMergeTargetMoved) || factoryHistoryHas(merged, factoryEventMergeCarried) {
		t.Fatalf("batch %+v; the current target was read as moved: %+v", merged.Completion.Batch, merged.History)
	}
}

// TestMergeAfterTheTargetMovedUpdatesAndChecksAgain is the #338 incident: the
// delivery pull request's checks passed against main, another pull request
// merged and moved main, and the person pressed Merge. The merge is not sent.
// The batch stops saying why, the ready item is brought up to date — draft, the
// parked implementer reopened, the target's head merged into the branch — and it
// waits for checks on the updated head. Once they pass it is ready again, and
// the merge asked for then is checked against main as it stands and sent.
func TestMergeAfterTheTargetMovedUpdatesAndChecksAgain(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 47, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := "moved-main"
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	advanceBatches(t, c)

	if len(forge.merges) != 0 {
		t.Fatalf("a merge was sent on checks that ran against an older main: %+v", forge.merges)
	}
	stopped := currentItem(t, s, item.ID)
	batch := stopped.Completion.Batch
	if batch.State != "stopped" || batch.Steps[0].State != "failed" {
		t.Fatalf("batch: %+v", batch)
	}
	for _, want := range []string{"main moved to moved-main", "#12", "ran against base", "bringing the branch up to date"} {
		if !strings.Contains(batch.Steps[0].Result, want) {
			t.Errorf("the step's result lacks %q: %s", want, batch.Steps[0].Result)
		}
	}
	if !factoryHistoryHas(stopped, factoryEventMergeTargetMoved) || !factoryUpdateOwed(stopped) {
		t.Fatalf("the declined merge was not journalled as an owed update: %+v", stopped.History)
	}
	// Another pass sends nothing and writes nothing: the batch is stopped.
	advanceBatches(t, c)
	if again := currentItem(t, s, item.ID); again.Version != stopped.Version || len(forge.merges) != 0 {
		t.Fatalf("a stopped batch moved again: version %d -> %d, merges %+v", stopped.Version, again.Version, forge.merges)
	}

	// The ready item leaves ready through the draft the update starts with.
	ready := readyConflictObservation(stopped, "clean", "")
	got, e, err := AdvanceFactory(stopped, ready, now)
	if err != nil || e == nil || e.Kind != "set_draft" || !factoryHistoryHas(got, factoryEventReadyTargetMoved) || got.Decision != nil {
		t.Fatalf("derived %+v (decision %+v) err=%v, want the update's draft", e, got.Decision, err)
	}
	if factoryUpdateOwed(got) {
		t.Fatal("the update is still owed after its draft was derived")
	}
	drafted := got.PRs[0]
	drafted.Draft = true
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &drafted}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || got.State != "checking" {
		t.Fatalf("the update's draft was read as a revocation: state=%s decision=%+v", got.State, got.Decision)
	}

	// A target that cannot be read is waited for, never guessed.
	draftObs := readyConflictObservation(got, "clean", "")
	draftObs.PR.Draft = true
	if _, e, err = AdvanceFactory(got, draftObs, now); err != nil || e != nil {
		t.Fatalf("with no target head derived %+v err=%v, want a wait", e, err)
	}
	draftObs.TargetHead = "moved-main"
	got, e, err = AdvanceFactory(got, draftObs, now)
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("after the draft derived %+v (decision %+v) err=%v, want the parked implementer reopened", e, got.Decision, err)
	}
	got = completeEffect(t, got, e, now)
	got, e, err = AdvanceFactory(got, draftObs, now)
	if err != nil || e == nil || e.Kind != "update" || e.ExpectedBase != "moved-main" || e.ExpectedHead != "head" {
		t.Fatalf("after the resume derived %+v (decision %+v) err=%v, want the update onto moved-main", e, got.Decision, err)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("the update opened a round: %+v", got.Rounds)
	}

	// The merge was clean: the updated head is pushed and carries the review.
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, HeadSHA: "updated", TreeSHA: "updated-tree", BaseSHA: "moved-main",
		Report: &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: "base", HeadSHA: "head", InputsAccessible: true}}, now)
	if err != nil {
		t.Fatal(err)
	}
	r := got.Rounds[0]
	if r.BaseSHA != "moved-main" || r.HeadSHA != "updated" || r.CI != nil || r.CarriedReviewFrom != "head" || got.PRs[0].BaseSHA != "moved-main" || got.PRs[0].HeadSHA != "updated" || got.State != "checking" {
		t.Fatalf("after the update: state=%s round=%+v pr=%+v", got.State, r, got.PRs[0])
	}

	// The checks of the updated head are pending, then pass.
	updated := got.PRs[0]
	updated.Draft = true
	pending := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "updated", RemoteHead: "updated", PR: &updated,
		CI: &FactoryCI{HeadSHA: "updated", Complete: false, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "updated", Status: "in_progress"}}}}
	got, e, err = AdvanceFactory(got, pending, now)
	if err != nil || e == nil || e.Kind != "park" {
		t.Fatalf("after the update derived %+v (decision %+v) err=%v, want the implementer parked to wait for checks", e, got.Decision, err)
	}
	got = completeEffect(t, got, e, now)
	if _, e, err = AdvanceFactory(got, pending, now); err != nil || e != nil {
		t.Fatalf("pending checks derived %+v err=%v, want a wait", e, err)
	}
	passed := pending
	passed.CI = &FactoryCI{HeadSHA: "updated", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "updated", Status: "completed", Conclusion: "success"}}}
	got, e, err = AdvanceFactory(got, passed, now)
	if err != nil || e == nil || e.Kind != "set_ready" || e.ExpectedHead != "updated" || e.ExpectedBase != "moved-main" {
		t.Fatalf("passing checks derived %+v (decision %+v) err=%v, want set_ready on the updated head with the carried review", e, got.Decision, err)
	}
	readied := updated
	readied.Draft = false
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &readied}, now)
	if err != nil || got.State != "ready" {
		t.Fatalf("set_ready: state=%s err=%v", got.State, err)
	}
	if factoryUpdateOwed(got) {
		t.Fatal("the answered update is owed again")
	}
	if !factoryMergeTestedOn(got, "moved-main") || factoryMergeTestedOn(got, "base") {
		t.Fatal("the updated item does not read as tested on the target it merged")
	}

	// Ready again on the updated head: the merge the person asked for goes
	// ahead without a second press, checked against main once more.
	saveItem(t, s, got, now)
	merged := forge.prs[12]
	merged.HeadSHA = "updated"
	forge.prs[12] = merged
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	carried := currentItem(t, s, item.ID)
	if !factoryHistoryHas(carried, factoryEventMergeCarried) || carried.Completion.Batch.State != "active" || carried.Completion.Batch.Steps[0].HeadSHA != "updated" {
		t.Fatalf("the declined merge was not carried onto the updated head: batch %+v", carried.Completion.Batch)
	}
	why := carried.History[len(carried.History)-1].Message
	for _, want := range []string{"#12", "without a new press", "updated", "patch is unchanged", "update 1 of 3"} {
		if !strings.Contains(why, want) {
			t.Errorf("the carry's journal entry lacks %q: %s", want, why)
		}
	}
	advanceBatches(t, c)
	if len(forge.merges) != 1 || forge.merges[0].HeadSHA != "updated" {
		t.Fatalf("merges sent: %+v, want the one carried merge of the updated head", forge.merges)
	}
	done := currentItem(t, s, item.ID)
	if done.Completion.Batch.State != "complete" || factoryCompletionStatus(done) != "complete" {
		t.Fatalf("after the carried merge: batch %+v status %s", done.Completion.Batch, factoryCompletionStatus(done))
	}
	// It is carried once: another pass authorizes nothing more.
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := currentItem(t, s, item.ID); again.Version != done.Version {
		t.Fatal("a completed carried merge was carried again")
	}
}

// saveItem writes the item the pure rules derived back into the journal.
func saveItem(t *testing.T, s *FactoryStore, got FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	current := currentItem(t, s, got.ID)
	saved, err := s.Update(got.ID, fmt.Sprintf("save-%d", current.Version), current.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		version := dst.Version
		*dst = factoryCopy(got)
		dst.Version = version
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// declinedForMovedTarget is readyBatchJournal's item after its merge was asked
// for and declined because main moved to target: the batch is stopped and the
// update owed. forge answers #12 at the head given.
func declinedForMovedTarget(t *testing.T, now time.Time) (*FactoryStore, FactoryItem, *batchForge, *string, *FactoryController) {
	t.Helper()
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := "main-1"
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	advanceBatches(t, c)
	declined := currentItem(t, s, item.ID)
	if !factoryUpdateOwed(declined) || len(forge.merges) != 0 {
		t.Fatalf("fixture: owed %v merges %+v", factoryUpdateOwed(declined), forge.merges)
	}
	return s, declined, forge, &target, c
}

// updateInJournal journals the update that answers a decline: the draft, the
// update onto base that pushed head, the park and the ready step, with the item
// ready again on head. carried says whether the update left the item's own
// patch unchanged (the review carried); extra may add steps in between.
func updateInJournal(t *testing.T, s *FactoryStore, forge *batchForge, id, head, base string, carried bool, extra []FactoryEffect, now time.Time) FactoryItem {
	t.Helper()
	current := currentItem(t, s, id)
	saved, err := s.Update(id, "update-"+head, current.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		n := len(dst.Effects)
		effect := func(k int, kind string, out FactoryOutcome) FactoryEffect {
			e := FactoryEffect{ID: fmt.Sprintf("%s-u%d", dst.ID, n+k), Kind: kind, Status: "completed", ApprovalRevision: 1, CreatedAt: now}
			out.EffectID, out.Confirmed = e.ID, true
			e.Outcome = &out
			return e
		}
		draft := effect(0, "set_draft", FactoryOutcome{})
		update := FactoryOutcome{HeadSHA: head, TreeSHA: head + "-tree", BaseSHA: base}
		if carried {
			update.Report = &FactoryReport{Outcome: "complete", HeadSHA: "head", InputsAccessible: true}
		}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventReadyTargetMoved, EffectID: draft.ID})
		dst.Effects = append(dst.Effects, draft, effect(1, "update", update))
		for k, e := range extra {
			e.ID = fmt.Sprintf("%s-x%d", dst.ID, n+k)
			dst.Effects = append(dst.Effects, e)
		}
		dst.Effects = append(dst.Effects, effect(2, "park", FactoryOutcome{}), effect(3, "set_ready", FactoryOutcome{}))
		dst.PRs[0].HeadSHA, dst.PRs[0].BaseSHA = head, base
		r := &dst.Rounds[len(dst.Rounds)-1]
		r.HeadSHA, r.BaseSHA = head, base
		dst.State = "ready"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	p := forge.prs[12]
	p.HeadSHA = head
	forge.prs[12] = p
	return saved
}

// TestMergeIsNotCarriedWhenThePersonMustDecide proves the carry falls back to
// the person's press whenever the update was not a clean mechanical merge of an
// unchanged patch: the patch ids changed, or the update needed the
// implementer's conflict repair and a round of its own.
func TestMergeIsNotCarriedWhenThePersonMustDecide(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		carried bool
		extra   []FactoryEffect
	}{
		"the patch changed":      {carried: false},
		"a conflict repair ran":  {carried: true, extra: []FactoryEffect{{Kind: "implement", Status: "completed", Round: 2, Outcome: &FactoryOutcome{Confirmed: true}}, {Kind: "publish", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}}}},
		"a review was made anew": {carried: true, extra: []FactoryEffect{{Kind: "review", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			s, item, forge, target, c := declinedForMovedTarget(t, now)
			*target = "main-1"
			ready := updateInJournal(t, s, forge, item.ID, "updated", "main-1", tc.carried, tc.extra, now)
			if err := c.carryMergeRequests(context.Background()); err != nil {
				t.Fatal(err)
			}
			advanceBatches(t, c)
			after := currentItem(t, s, item.ID)
			if after.Version != ready.Version || len(forge.merges) != 0 || after.Completion.Batch.State != "stopped" {
				t.Fatalf("carried without the person: merges %+v batch %+v", forge.merges, after.Completion.Batch)
			}
		})
	}
	// And an update git could not make never reaches a carry at all: its
	// outcome is a conflict, which the chain refuses.
	s, item, forge, _, c := declinedForMovedTarget(t, now)
	_ = updateInJournal(t, s, forge, item.ID, "updated", "main-1", true, nil, now)
	conflicted, err := s.Update(item.ID, "conflict-outcome", currentItem(t, s, item.ID).Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		for n := range dst.Effects {
			if dst.Effects[n].Kind == "update" {
				dst.Effects[n].Outcome.Error = factoryUpdateConflictReason("main-1", []string{"f.txt"})
			}
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := currentItem(t, s, item.ID); after.Version != conflicted.Version {
		t.Fatal("an update that conflicted was carried")
	}
}

// TestCarriedMergeIsCancelledByAPersonsCommand proves a person's decision in
// between revokes the carried merge: a stop, and a reopen of the completion,
// each journal the cancellation, and the item that comes back to ready waits for
// a new press. Ordering the queue does not.
func TestCarriedMergeIsCancelledByAPersonsCommand(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	for _, kind := range []string{"stop", "reopen", "rank"} {
		t.Run(kind, func(t *testing.T) {
			s, item, forge, _, _ := declinedForMovedTarget(t, now)
			ready := updateInJournal(t, s, forge, item.ID, "updated", "main-1", true, nil, now)
			if _, _, ok := factoryMergeCarry(ready); !ok {
				t.Fatal("fixture: the update should be carried")
			}
			i := factoryCopy(ready)
			var cmd FactoryCommand
			switch kind {
			case "stop":
				cmd = FactoryCommand{RequestID: "stop-1", Kind: "stop"}
			case "reopen":
				completion := factoryCompletionOf(i)
				completion.Status = "complete"
				i.Completion = &completion
				cmd = FactoryCommand{RequestID: "reopen-1", Kind: "reopen"}
			case "rank":
				cmd = FactoryCommand{RequestID: "rank-1", Kind: "rank"}
			}
			_ = factoryApplyCommand(&i, cmd, now)
			// Whatever the command did to the state, the item that is ready
			// again on the same head is the case that matters.
			i.State = "ready"
			if completion := factoryCompletionOf(i); completion.Batch == nil {
				t.Fatal("the command removed the batch")
			}
			_, _, ok := factoryMergeCarry(i)
			if kind == "rank" {
				if !ok || factoryHistoryHas(i, factoryEventMergeCarryCancelled) {
					t.Fatal("ordering the queue cancelled the carried merge")
				}
				return
			}
			if ok || !factoryHistoryHas(i, factoryEventMergeCarryCancelled) {
				t.Fatalf("%s did not cancel the carried merge: carry %v history %+v", kind, ok, i.History)
			}
		})
	}
}

// TestCarriedMergeStopsAfterItsAutomaticUpdates proves the bound: main moves on
// every attempt, the factory updates and carries the merge three times, and the
// fourth time main has moved the batch stops for the person with the reason,
// owing no further update.
func TestCarriedMergeStopsAfterItsAutomaticUpdates(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	s, item, forge, target, c := declinedForMovedTarget(t, now)
	for n := 1; n <= factoryMergeCarryLimit; n++ {
		base := fmt.Sprintf("main-%d", n)
		head := fmt.Sprintf("updated-%d", n)
		updateInJournal(t, s, forge, item.ID, head, base, true, nil, now)
		// Another pull request merges while the checks of the updated head
		// run: main has moved again by the time the carried merge is tried.
		*target = fmt.Sprintf("main-%d", n+1)
		if err := c.carryMergeRequests(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "active" {
			t.Fatalf("update %d was not carried: batch %+v", n, got.Completion.Batch)
		}
		advanceBatches(t, c)
	}
	stopped := currentItem(t, s, item.ID)
	if len(forge.merges) != 0 {
		t.Fatalf("a merge was sent on a main that kept moving: %+v", forge.merges)
	}
	if got := factoryHistoryCount(stopped, factoryEventMergeTargetMoved); got != factoryMergeCarryLimit {
		t.Fatalf("%d updates were asked for, want %d", got, factoryMergeCarryLimit)
	}
	if got := factoryHistoryCount(stopped, factoryEventMergeCarried); got != factoryMergeCarryLimit {
		t.Fatalf("%d merges were carried, want %d", got, factoryMergeCarryLimit)
	}
	if !factoryHistoryHas(stopped, factoryEventMergeCarryExhausted) || factoryUpdateOwed(stopped) || stopped.Completion.Batch.State != "stopped" {
		t.Fatalf("after the bound: exhausted %v owed %v batch %+v", factoryHistoryHas(stopped, factoryEventMergeCarryExhausted), factoryUpdateOwed(stopped), stopped.Completion.Batch)
	}
	if result := stopped.Completion.Batch.Steps[0].Result; !strings.Contains(result, "3 times") || !strings.Contains(result, "ask for the merge again") {
		t.Fatalf("the stop does not say why: %s", result)
	}
	// Nothing more happens on its own.
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	advanceBatches(t, c)
	if again := currentItem(t, s, item.ID); again.Version != stopped.Version {
		t.Fatal("the item moved after the bound stopped it")
	}
}

// TestMergeOfAnUpdatedItemIsSent proves the second half of the flow at the
// batch: an item whose round stands on the target's current head merges, and
// the same item read against a target that moved again is declined again.
func TestMergeOfAnUpdatedItemIsSent(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 30, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	item, err := s.Update(item.ID, "updated-fixture", item.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.Rounds[0].BaseSHA = "moved-main"
		dst.PRs[0].BaseSHA = "moved-main"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := "moved-again"
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	advanceBatches(t, c)
	declined := currentItem(t, s, item.ID)
	if len(forge.merges) != 0 || !factoryUpdateOwed(declined) {
		t.Fatalf("a target that moved again: merges %+v, owed %v", forge.merges, factoryUpdateOwed(declined))
	}

	// The same item once the target is where its checks ran merges.
	s2, item2 := readyBatchJournal(t, now)
	item2, err = s2.Update(item2.ID, "updated-fixture", item2.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.Rounds[0].BaseSHA = "moved-main"
		dst.PRs[0].BaseSHA = "moved-main"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	forge2 := &batchForge{prs: map[int]FactoryPR{12: pr}}
	current := "moved-main"
	c2 := targetMergeController(s2, forge2, forge2, &current, func() time.Time { return now })
	mergeReadyItem(t, c2, item2, "merge-1", 12, "head")
	advanceBatches(t, c2)
	if len(forge2.merges) != 1 || currentItem(t, s2, item2.ID).Completion.Batch.State != "complete" {
		t.Fatalf("an item tested on the current target was not merged: %+v", forge2.merges)
	}
}

// TestMergeWithAnUnreadableTargetWaits proves a target head that cannot be read
// is never permission to merge: the step stays as it was, nothing is sent, and
// the next pass asks again.
func TestMergeWithAnUnreadableTargetWaits(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 47, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := ""
	effects := &batchEffects{loopEffects: &loopEffects{store: s}, repo: linkRepo(), base: forge, factory: forge, target: &target, targetErr: errors.New("ls-remote: connection reset")}
	c := NewFactoryController(s, effects, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	advanceBatches(t, c)
	waiting := currentItem(t, s, item.ID)
	if len(forge.merges) != 0 || waiting.Completion.Batch.State != "active" || waiting.Completion.Batch.Steps[0].State != "unattempted" {
		t.Fatalf("an unreadable target: merges %+v batch %+v", forge.merges, waiting.Completion.Batch)
	}
}

// TestUpdateGitCannotMergeGoesToTheConflictRepair proves the fallback: a merge
// of the target that conflicts is aborted by the update, and the implementer's
// conflict repair on that target is the next step, as for a pull request the
// forge says conflicts. The person is not asked.
func TestUpdateGitCannotMergeGoesToTheConflictRepair(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	i.State = "checking"
	i.Workers[0].Parked = false
	i.Effects = append(i.Effects,
		FactoryEffect{ID: "draft-update", Kind: "set_draft", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "draft-update", Confirmed: true}},
		FactoryEffect{ID: "resume-update", Kind: "resume", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0], Outcome: &FactoryOutcome{EffectID: "resume-update", Confirmed: true}},
		FactoryEffect{ID: "update", Kind: "update", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0], ExpectedHead: "head", ExpectedBase: "moved-main"},
	)
	i.History = append(i.History, FactoryEvent{Kind: factoryEventMergeTargetMoved}, FactoryEvent{Kind: factoryEventReadyTargetMoved, EffectID: "draft-update"})

	reason := factoryUpdateConflictReason("moved-main", []string{"internal/retrieval/hardening_test.go"})
	got, err := CompleteFactoryEffect(i, "update", FactoryOutcome{EffectID: "update", Confirmed: true, Error: reason, BaseSHA: "moved-main"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || !factoryHistoryHas(got, factoryEventUpdateConflict) {
		t.Fatalf("a conflicting update asked a person or went unrecorded: decision %+v history %+v", got.Decision, got.History)
	}
	if state, _ := factoryConflictStatus(got); state != factoryConflictRepairing {
		t.Fatalf("conflict status %q, want the factory repairing it", state)
	}
	obs := readyConflictObservation(got, "conflicting", "moved-main")
	obs.PR.Draft = true
	got, e, err := AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 || e.ExpectedBase != "moved-main" {
		t.Fatalf("after the conflicting update derived %+v (decision %+v) err=%v, want round 2 on moved-main", e, got.Decision, err)
	}
	if got.State != "repairing" || got.Rounds[1].BaseSHA != "moved-main" {
		t.Fatalf("state=%s rounds=%+v", got.State, got.Rounds)
	}
	prompt, err := BuildFactoryPrompt(got, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"conflicts with its target branch main", "git merge moved-main"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestUpdatedHeadWhoseChecksFailIsRepaired proves a clean merge whose checks
// fail on the new base — #338's own case: textually clean, broken by what the
// other pull request removed — is never marked ready on its carried review. The
// failure goes to a reviewer and a repair round, as on any other head.
func TestUpdatedHeadWhoseChecksFailIsRepaired(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	i.State = "checking"
	i.Workers[0].Parked = false
	i.Effects = append(i.Effects,
		FactoryEffect{ID: "draft-update", Kind: "set_draft", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "draft-update", Confirmed: true}},
		FactoryEffect{ID: "update", Kind: "update", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &i.Workers[0], ExpectedHead: "head", ExpectedBase: "moved-main"},
	)
	i.History = append(i.History, FactoryEvent{Kind: factoryEventReadyTargetMoved, EffectID: "draft-update"})
	got, err := CompleteFactoryEffect(i, "update", FactoryOutcome{EffectID: "update", Confirmed: true, HeadSHA: "updated", TreeSHA: "t", BaseSHA: "moved-main",
		Report: &FactoryReport{OperationID: "update", Outcome: "complete", BaseSHA: "base", HeadSHA: "head", InputsAccessible: true}}, now)
	if err != nil {
		t.Fatal(err)
	}
	pr := got.PRs[0]
	pr.Draft = true
	obs := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "updated", RemoteHead: "updated", PR: &pr,
		CI: &FactoryCI{HeadSHA: "updated", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "updated", Status: "completed", Conclusion: "failure"}}}}
	got, e, err := AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "park" {
		t.Fatalf("derived %+v err=%v, want the park that waits on checks", e, err)
	}
	got = completeEffect(t, got, e, now)
	_, e, err = AdvanceFactory(got, obs, now)
	if err != nil || e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("failed checks on the updated head derived %+v err=%v, want a reviewer, never set_ready", e, err)
	}
}

// TestMergeRaceStaysBounded proves several ready items asked to merge at once
// do not set each other rebuilding in a loop. Batches are served in rank order:
// the first merges and moves main, the next is checked against the main that
// merge left and is sent to be brought up to date — once — and an item nobody
// asked to merge is never touched. Further passes change nothing until a person
// asks again.
func TestMergeRaceStaysBounded(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 47, 0, 0, time.UTC)
	s, a := readyBatchJournal(t, now)
	b := addReadyBatchItem(t, s, now, "second", 13)
	idle := addReadyBatchItem(t, s, now, "idle", 14)
	numbers := map[string]int{a.ID: 12, b.ID: 13}
	// Rank decides, not the order the journal lists items in (by id): the item
	// with the greater id is first in the queue.
	lead, next := a, b
	if a.ID < b.ID {
		lead, next = b, a
	}
	lead = rankItem(t, s, lead, "c")
	next = rankItem(t, s, next, "m")

	prs := map[int]FactoryPR{}
	for _, n := range []int{12, 13, 14} {
		p := reviewedPR(n)
		p.HeadSHA = "head"
		prs[n] = p
	}
	target := "base"
	forge := &movingTargetForge{batchForge: &batchForge{prs: prs}, onMerge: func(req FactoryPRMergeRequest) { target = fmt.Sprintf("after-%d", req.Number) }}
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	mergeReadyItem(t, c, next, "merge-next", numbers[next.ID], "head")
	mergeReadyItem(t, c, lead, "merge-lead", numbers[lead.ID], "head")

	for pass := 0; pass < 5; pass++ {
		advanceBatches(t, c)
	}
	if len(forge.merges) != 1 || forge.merges[0].Number != numbers[lead.ID] {
		t.Fatalf("merges sent: %+v, want only the first-ranked item's #%d", forge.merges, numbers[lead.ID])
	}
	if got := currentItem(t, s, lead.ID); got.Completion.Batch.State != "complete" || factoryHistoryHas(got, factoryEventMergeTargetMoved) {
		t.Fatalf("the first-ranked item: batch %+v", got.Completion.Batch)
	}
	waiting := currentItem(t, s, next.ID)
	if waiting.Completion.Batch.State != "stopped" || !factoryUpdateOwed(waiting) || factoryHistoryCount(waiting, factoryEventMergeTargetMoved) != 1 {
		t.Fatalf("the next item: batch %+v, owed %v, detections %d; want one update owed", waiting.Completion.Batch, factoryUpdateOwed(waiting), factoryHistoryCount(waiting, factoryEventMergeTargetMoved))
	}
	if got := currentItem(t, s, idle.ID); got.Version != idle.Version || factoryHistoryHas(got, factoryEventMergeTargetMoved) {
		t.Fatalf("a ready item nobody asked to merge was touched: version %d -> %d", idle.Version, got.Version)
	}
	// Only the item that was asked to merge leaves ready to be updated.
	if _, e, _ := AdvanceFactory(currentItem(t, s, idle.ID), readyConflictObservation(idle, "clean", ""), now); e != nil {
		t.Fatalf("the idle ready item derived %+v", e)
	}
}

// addReadyBatchItem adds one more ready item to s, shaped as readyBatchJournal's,
// whose delivery pull request is number.
func addReadyBatchItem(t *testing.T, s *FactoryStore, now time.Time, name string, number int) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	ready, _ := readyDeliveryItem(5)
	saved, err := s.Update(created.ID, "ready-fixture-"+name, created.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "ready"
		dst.BaseSHA = "base"
		dst.Branch = "marshal/factory/item"
		p := reviewedPR(number)
		p.HeadSHA = "head"
		dst.PRs = []FactoryPR{p}
		dst.Rounds, dst.Workers, dst.Effects = ready.Rounds, ready.Workers, ready.Effects
		for n := range dst.Effects {
			dst.Effects[n].ID = dst.ID + "-seed-" + dst.Effects[n].ID
		}
		dst.Grants = ready.Grants
		completion := factoryCompletionOf(*dst)
		completion.Links = []FactoryPRLink{{RepoID: "repo", PR: p, Origin: "user", ObservedAt: now, Fresh: true}}
		completion.Links[0].PR.Mergeable = "clean"
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// rankItem gives item a queue rank.
func rankItem(t *testing.T, s *FactoryStore, item FactoryItem, rank string) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "rank-fixture-"+item.ID, item.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.Rank = rank
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// factoryHistoryCount counts the item's history entries of one kind.
func factoryHistoryCount(i FactoryItem, kind string) int {
	n := 0
	for _, e := range i.History {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// TestFactoryMergeTargetMergesCleanlyAndPublishes drives the update effect
// against real git: the need the dependent was built on has merged into main
// and main moved on, so the update merges main's head into the dependent's
// published head in its implementer's checkout, pushes the merge, and carries
// the review because the item's own patches are unchanged.
func TestFactoryMergeTargetMergesCleanlyAndPublishes(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	// The need merges into main, and main moves on in a line the dependent
	// never touched.
	gitText(t, f.work, "checkout", "main")
	gitText(t, f.work, "merge", "--no-ff", "-m", "merge the need", f.needAt)
	setLine(t, f.work, "line 2", "line 2 main")
	gitText(t, f.work, "commit", "-am", "main moves")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil || out.Error != "" {
		t.Fatalf("update: %v (%s)", err, out.Error)
	}
	if out.BaseSHA != mainAt || out.HeadSHA == "" || out.HeadSHA == f.depAt || out.TreeSHA == "" {
		t.Fatalf("outcome %+v", out)
	}
	parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", out.HeadSHA))[1:]
	if len(parents) != 2 || parents[0] != f.depAt || parents[1] != mainAt {
		t.Fatalf("the pushed head %s has parents %v, want the published head %s and main %s", out.HeadSHA, parents, f.depAt, mainAt)
	}
	if got := f.pushed(item.Branch); got != out.HeadSHA {
		t.Fatalf("the branch is at %q, want the update %q", got, out.HeadSHA)
	}
	if body := gitText(t, f.bare, "show", out.HeadSHA+":f.txt"); !strings.Contains(body, "line 2 main") || !strings.Contains(body, "line 10 dependent") {
		t.Fatalf("the merged tree lacks a side:\n%s", body)
	}
	if out.Report == nil || out.Report.HeadSHA != f.depAt {
		t.Fatalf("the review was not carried: %+v", out.Report)
	}
}

// TestFactoryMergeTargetConflictLeavesTheCheckoutAsItWas proves a merge git
// cannot make is aborted: the paths are answered for the conflict repair, the
// checkout is clean at the published head, and nothing is pushed.
func TestFactoryMergeTargetConflictLeavesTheCheckoutAsItWas(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	gitText(t, f.work, "checkout", "main")
	setLine(t, f.work, "line 10", "line 10 main")
	gitText(t, f.work, "commit", "-am", "main changes the dependent's line")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil {
		t.Fatalf("a conflicting update: %v", err)
	}
	if out.BaseSHA != mainAt || !strings.Contains(out.Error, "f.txt") || out.HeadSHA != "" || !out.Confirmed {
		t.Fatalf("outcome %+v, want the conflict on f.txt against main", out)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != f.depAt {
		t.Fatalf("the checkout moved to %s", got)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("the checkout is not clean: %q", status)
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the branch was pushed to %q", got)
	}
}

// unstackedDependent is the fixture's dependent as an item with no stack: its
// delivery pull request merges into main, so its update merges main.
func unstackedDependent(f *restackFixture) (FactoryItem, FactoryWorker) {
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	item := f.dep
	item.Stack = nil
	item.Needs = nil
	item.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: item.Branch, BaseRef: "main", HeadSHA: f.depAt, BaseSHA: f.needAt, State: "open", Draft: true}}
	item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: f.needAt, HeadSHA: f.depAt, TreeSHA: "tree",
		Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: f.needAt, HeadSHA: f.depAt, Findings: []ReviewFinding{}}}}
	return item, worker
}

// TestDeliveryStepIsClassifiedByForgeID is spec F1 on the merge path: a forge
// that reports only its own id for a pull request, with no node id — what Gitea
// and Forgejo will do — still has its own delivery pull request classified as
// the delivery one, so the #382 target-currency guard applies. Here the target
// moved after the checks ran, so the merge is not sent and the batch stops
// saying why. A classification that fell back to the node id would find none,
// take the item's own delivery pull request for somebody else's, skip the guard
// and merge code that was never tested against what is on the target.
func TestDeliveryStepIsClassifiedByForgeID(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 47, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	forgeOnly, err := s.Update(item.ID, "forge-only-identity", item.Version, []byte(`{"forgeOnly":true}`), func(dst *FactoryItem) error {
		dst.PRs[0].ForgeID, dst.PRs[0].NodeID = "forge-12", ""
		dst.Completion.Links[0].PR.ForgeID, dst.Completion.Links[0].PR.NodeID = "forge-12", ""
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	pr := forgeOnly.PRs[0]
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	target := "moved-main"
	c := targetMergeController(s, forge, forge, &target, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0] = FactoryCompletionPR{RepoID: "repo", Number: 12, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef}
	if _, err := c.Command(context.Background(), forgeOnly.ID, FactoryCommand{
		RequestID: "merge-forge-only", Kind: "merge_and_complete", ExpectedVersion: forgeOnly.Version, Completion: cmd,
	}); err != nil {
		t.Fatalf("the review naming only the forge id was not accepted: %v", err)
	}
	advanceBatches(t, c)

	if len(forge.merges) != 0 {
		t.Fatalf("a merge was sent on checks that ran against an older main: %+v", forge.merges)
	}
	stopped := currentItem(t, s, forgeOnly.ID)
	if batch := stopped.Completion.Batch; batch.State != "stopped" || batch.Steps[0].State != "failed" {
		t.Fatalf("batch %+v: the target-currency guard did not apply to the delivery pull request", batch)
	}
	if !factoryHistoryHas(stopped, factoryEventMergeTargetMoved) {
		t.Fatalf("history %+v: the declined merge was not journalled as the target having moved", stopped.History)
	}
}
