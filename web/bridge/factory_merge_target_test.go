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
	if merged.Completion.Batch.State != "complete" || factoryHistoryHas(merged, factoryEventMergeTargetMoved) {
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
