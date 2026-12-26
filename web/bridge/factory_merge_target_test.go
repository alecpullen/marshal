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

func TestMergeDeliveryAfterTargetMoves(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name      string
		ci        *FactoryCI
		err       error
		wantMerge bool
	}{
		{"green", passedCI("head"), nil, true},
		{"failed", failedCI("head"), nil, false},
		{"other head", passedCI("other"), nil, false},
		{"incomplete", &FactoryCI{HeadSHA: "head"}, nil, false},
		{"pending", &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{SHA: "head", Status: "in_progress"}}}, nil, false},
		{"read error", nil, errors.New("offline"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, item := readyBatchJournal(t, now)
			pr := reviewedPR(12)
			pr.HeadSHA, pr.BaseSHA, pr.Mergeable = "head", "new-main", "clean"
			forge := &batchForge{prs: map[int]FactoryPR{12: pr}, ci: tc.ci, ciErr: tc.err}
			c := batchController(s, forge, forge, func() time.Time { return now })
			mergeReadyItem(t, c, item, "merge", 12, "head")
			advanceBatches(t, c)
			got := currentItem(t, s, item.ID)
			if len(forge.ciHeads) != 1 || forge.ciHeads[0] != "head" || factoryUpdateOwed(got) || factoryHistoryHas(got, factoryEventMergeTargetMoved) || len(got.Rounds) != len(item.Rounds) {
				t.Fatalf("CI reads %v, history %+v", forge.ciHeads, got.History)
			}
			batch := got.Completion.Batch
			if tc.wantMerge {
				if len(forge.merges) != 1 || forge.merges[0].HeadSHA != "head" || batch.State != "complete" {
					t.Fatalf("merges %+v, batch %+v", forge.merges, batch)
				}
			} else if len(forge.merges) != 0 || batch.State != "stopped" || !strings.Contains(batch.Steps[0].Result, "checks") {
				t.Fatalf("merges %+v, batch %+v", forge.merges, batch)
			}
		})
	}
}

// seedDeliveryDraft marks the journal's own delivery pull request #12 as a
// draft, as the factory leaves it before a review settles, and returns the
// updated item.
func seedDeliveryDraft(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	saved, err := s.Update(item.ID, "draft-fixture", item.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.PRs[0].Draft = true
		for n := range dst.Completion.Links {
			dst.Completion.Links[n].PR.Draft = true
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// mergeDeliveryForge sets up the ready item and its forge for a merge of the
// delivery pull request #12 at head "head", in draft when draft is set.
func mergeDeliveryForge(t *testing.T, now time.Time, draft bool) (*FactoryStore, FactoryItem, *batchForge, *FactoryController) {
	t.Helper()
	s, item := readyBatchJournal(t, now)
	if draft {
		item = seedDeliveryDraft(t, s, item, now)
	}
	pr := reviewedPR(12)
	pr.HeadSHA, pr.BaseSHA, pr.Mergeable, pr.Draft = "head", "new-main", "clean", draft
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	c := batchController(s, forge, forge, func() time.Time { return now })
	return s, item, forge, c
}

// TestMergeTakesTheDeliveryPROutOfDraft covers spec D1: a merge of the item's
// own draft delivery pull request takes it out of draft first and then sends
// the merge, with no second question asked.
func TestMergeTakesTheDeliveryPROutOfDraft(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, true)
	mergeReadyItem(t, c, item, "merge-draft", 12, "head")
	advanceBatches(t, c)
	got := currentItem(t, s, item.ID)
	if len(forge.drafts) != 1 || forge.drafts[0] {
		t.Fatalf("drafts set: %v, want the one ready", forge.drafts)
	}
	if len(forge.merges) != 1 || forge.merges[0].HeadSHA != "head" {
		t.Fatalf("merges: %+v, want one merge of the reviewed head", forge.merges)
	}
	if got.Completion.Batch.State != "complete" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestMergeOfAReadyPRSetsNoDraft proves a pull request already out of draft is
// merged without any draft mutation.
func TestMergeOfAReadyPRSetsNoDraft(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, false)
	mergeReadyItem(t, c, item, "merge-ready", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 0 {
		t.Fatalf("drafts set: %v, want none", forge.drafts)
	}
	if len(forge.merges) != 1 {
		t.Fatalf("merges: %+v, want one", forge.merges)
	}
	if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "complete" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestMergeDraftKeptWhenChecksFail covers spec D2: a refused guard leaves the
// draft alone and sends nothing.
func TestMergeDraftKeptWhenChecksFail(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, true)
	forge.ci = failedCI("head")
	mergeReadyItem(t, c, item, "merge-draft-ci", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 0 {
		t.Fatalf("drafts set: %v, want none while checks fail", forge.drafts)
	}
	if len(forge.merges) != 0 {
		t.Fatalf("merges: %+v, want none", forge.merges)
	}
	if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "stopped" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestMergeStopsWhenTheDraftCannotBeCleared proves a forge that refuses to
// clear the draft stops the step without sending a merge.
func TestMergeStopsWhenTheDraftCannotBeCleared(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, true)
	forge.draftErr = errors.New("forge refused to mark it ready")
	mergeReadyItem(t, c, item, "merge-draft-err", 12, "head")
	advanceBatches(t, c)
	if len(forge.merges) != 0 {
		t.Fatalf("merges: %+v, want none", forge.merges)
	}
	got := currentItem(t, s, item.ID)
	batch := got.Completion.Batch
	if batch.State != "stopped" || batch.Steps[0].State != "failed" || !strings.Contains(batch.Steps[0].Result, "could not be taken out of draft") {
		t.Fatalf("batch: %+v", batch)
	}
}

// TestMergeRefusesALinkedDraft covers spec D5: a linked pull request that is
// not the item's own is never taken out of draft.
func TestMergeRefusesALinkedDraft(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item := batchJournal(t, now, 13)
	pr := reviewedPR(13)
	pr.Draft = true
	forge := &batchForge{prs: map[int]FactoryPR{13: pr}}
	c := batchController(s, forge, forge, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-linked-draft", 13, "head-13")
	advanceBatches(t, c)
	if len(forge.drafts) != 0 {
		t.Fatalf("drafts set: %v, want none for somebody else's pull request", forge.drafts)
	}
	if len(forge.merges) != 0 {
		t.Fatalf("merges: %+v, want none", forge.merges)
	}
	got := currentItem(t, s, item.ID)
	batch := got.Completion.Batch
	if batch.State != "stopped" || !strings.Contains(batch.Steps[0].Result, "mark it ready on the forge") {
		t.Fatalf("batch: %+v", batch)
	}
}

// TestRefusedMergeRestoresTheDraft covers spec D4: after the forge refuses the
// merge, the draft the journal holds is put back so a later set_ready can run.
func TestRefusedMergeRestoresTheDraft(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, true)
	forge.mergeErr = fmt.Errorf("%w: checks are not green", ErrFactoryMergeRejected)
	mergeReadyItem(t, c, item, "merge-refused-draft", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 2 || forge.drafts[0] || !forge.drafts[1] {
		t.Fatalf("drafts set: %v, want [false true]", forge.drafts)
	}
	if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "stopped" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestRefusedMergeOfAReadyItemStaysReady proves a pull request the journal
// holds as ready is not put in draft by a refused merge.
func TestRefusedMergeOfAReadyItemStaysReady(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, false)
	forge.mergeErr = fmt.Errorf("%w: checks are not green", ErrFactoryMergeRejected)
	mergeReadyItem(t, c, item, "merge-refused-ready", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 0 {
		t.Fatalf("drafts set: %v, want none", forge.drafts)
	}
	if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "stopped" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestRefusedMergeRestoresADraftClearedBeforeARestart covers the restart
// between clearing the draft and the refused merge: the journal still holds it
// as a draft, so the forge's pull request goes back in draft.
func TestRefusedMergeRestoresADraftClearedBeforeARestart(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, false)
	item = seedDeliveryDraft(t, s, item, now)
	forge.mergeErr = fmt.Errorf("%w: checks are not green", ErrFactoryMergeRejected)
	mergeReadyItem(t, c, item, "merge-refused-restart", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 1 || !forge.drafts[0] {
		t.Fatalf("drafts set: %v, want [true]", forge.drafts)
	}
	if got := currentItem(t, s, item.ID); got.Completion.Batch.State != "stopped" {
		t.Fatalf("batch: %+v", got.Completion.Batch)
	}
}

// TestUncertainMergeLeavesTheDraftCleared proves an uncertain merge may have
// landed, so the draft is not restored.
func TestUncertainMergeLeavesTheDraftCleared(t *testing.T) {
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)
	s, item, forge, c := mergeDeliveryForge(t, now, true)
	forge.mergeErr = fmt.Errorf("%w: connection reset", ErrFactoryMergeUncertain)
	mergeReadyItem(t, c, item, "merge-uncertain-draft", 12, "head")
	advanceBatches(t, c)
	if len(forge.drafts) != 1 || forge.drafts[0] {
		t.Fatalf("drafts set: %v, want [false]", forge.drafts)
	}
	got := currentItem(t, s, item.ID)
	batch := got.Completion.Batch
	if batch.State != "stopped" || batch.Steps[0].State != "uncertain" {
		t.Fatalf("batch: %+v", batch)
	}
}

// A journal written by an older daemon can already owe a branch update.
func TestLegacyTargetUpdateCompletesAndCarriesMerge(t *testing.T) {
	now := time.Now().UTC()
	s, stopped, forge, c := declinedForMovedTarget(t, now)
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
	// Ready again on the updated head: the merge the person asked for goes
	// ahead without a second press.
	saveItem(t, s, got, now)
	merged := forge.prs[12]
	merged.HeadSHA = "updated"
	forge.prs[12] = merged
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	carried := currentItem(t, s, stopped.ID)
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
	done := currentItem(t, s, stopped.ID)
	if done.Completion.Batch.State != "complete" || factoryCompletionStatus(done) != "complete" {
		t.Fatalf("after the carried merge: batch %+v status %s", done.Completion.Batch, factoryCompletionStatus(done))
	}
	// It is carried once: another pass authorizes nothing more.
	if err := c.carryMergeRequests(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := currentItem(t, s, stopped.ID); again.Version != done.Version {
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
func declinedForMovedTarget(t *testing.T, now time.Time) (*FactoryStore, FactoryItem, *batchForge, *FactoryController) {
	t.Helper()
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	c := batchController(s, forge, forge, func() time.Time { return now })
	mergeReadyItem(t, c, item, "merge-1", 12, "head")
	declined := currentItem(t, s, item.ID)
	declined.Completion.Batch.State = "stopped"
	declined.Completion.Batch.Steps[0].State = "failed"
	declined.History = append(declined.History, FactoryEvent{At: now, Kind: factoryEventMergeTargetMoved})
	return s, saveItem(t, s, declined, now), forge, c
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
			s, item, forge, c := declinedForMovedTarget(t, now)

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
	s, item, forge, c := declinedForMovedTarget(t, now)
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
			s, item, forge, _ := declinedForMovedTarget(t, now)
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

// Each authorized head can merge in rank order even as each merge advances main.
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
	forge := &movingTargetForge{batchForge: &batchForge{prs: prs}, onMerge: func(req FactoryPRMergeRequest) {
		for number, pr := range prs {
			if pr.State == "open" {
				pr.BaseSHA = fmt.Sprintf("after-%d", req.Number)
				prs[number] = pr
			}
		}
	}}
	c := batchController(s, forge, forge, func() time.Time { return now })
	mergeReadyItem(t, c, next, "merge-next", numbers[next.ID], "head")
	mergeReadyItem(t, c, lead, "merge-lead", numbers[lead.ID], "head")

	for pass := 0; pass < 5; pass++ {
		advanceBatches(t, c)
	}
	if len(forge.merges) != 2 || forge.merges[0].Number != numbers[lead.ID] || forge.merges[1].Number != numbers[next.ID] {
		t.Fatalf("expected both merges in rank order, got %+v", forge.merges)
	}
	for _, id := range []string{lead.ID, next.ID} {
		if got := currentItem(t, s, id); got.Completion.Batch.State != "complete" || factoryHistoryHas(got, factoryEventMergeTargetMoved) {
			t.Fatalf("batch %+v", got.Completion.Batch)
		}
	}
	if got := currentItem(t, s, idle.ID); got.Version != idle.Version || factoryHistoryHas(got, factoryEventMergeTargetMoved) {
		t.Fatalf("a ready item nobody asked to merge was touched: version %d -> %d", idle.Version, got.Version)
	}
	// Idle items remain ready.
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
// the delivery one, so the guard that precedes a merge applies. Here that
// guard's evidence is failing, so the merge is not sent and the batch stops
// saying why. A classification that fell back to the node id would find none,
// take the item's own delivery pull request for somebody else's, skip the guard
// and merge on evidence nobody checked.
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
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}, ci: failedCI("head")}
	c := batchController(s, forge, forge, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0] = FactoryCompletionPR{RepoID: "repo", Number: 12, ForgeID: "forge-12", HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef}
	if _, err := c.Command(context.Background(), forgeOnly.ID, FactoryCommand{
		RequestID: "merge-forge-only", Kind: "merge_and_complete", ExpectedVersion: forgeOnly.Version, Completion: cmd,
	}); err != nil {
		t.Fatalf("the review naming only the forge id was not accepted: %v", err)
	}
	advanceBatches(t, c)

	if len(forge.ciHeads) != 1 || forge.ciHeads[0] != "head" {
		t.Fatalf("CI reads %v: the guard did not run for the item's own delivery pull request", forge.ciHeads)
	}
	if len(forge.merges) != 0 {
		t.Fatalf("a merge was sent on checks that had not passed: %+v", forge.merges)
	}
	stopped := currentItem(t, s, forgeOnly.ID)
	batch := stopped.Completion.Batch
	if batch.State != "stopped" || batch.Steps[0].State != "failed" || !strings.Contains(batch.Steps[0].Result, "checks") {
		t.Fatalf("batch %+v: the pre-merge guard did not apply to the delivery pull request", batch)
	}
}
