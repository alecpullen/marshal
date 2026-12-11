package bridge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readyDeliveryItem is an item the factory marked ready: round 1 was reviewed
// and its checks passed, the delivery pull request is out of draft, and the
// implementer is parked. grantedRounds is the item's allowance.
func readyDeliveryItem(grantedRounds int) (FactoryItem, time.Time) {
	i, published := parkedDeliveryItem(60)
	i.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: grantedRounds, At: published}}
	i.State = "ready"
	i.PRs[0].Draft = false
	i.Rounds[0].Review = &FactoryReport{OperationID: "review", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}
	i.Rounds[0].FinishedAt = published.Add(10 * time.Minute)
	i.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success"}}}
	i.Effects = append(i.Effects, FactoryEffect{ID: "set-ready", Kind: "set_ready", Status: "completed", ApprovalRevision: 1, ExpectedHead: "head", ExpectedBase: "base", Outcome: &FactoryOutcome{EffectID: "set-ready", Confirmed: true}})
	return i, published
}

// readyConflictObservation is what the forge says about the ready pull request: its
// required check passed on the head, and mergeable is its word on merging.
func readyConflictObservation(i FactoryItem, mergeable, targetHead string) FactoryObservation {
	pr := i.PRs[len(i.PRs)-1]
	pr.Mergeable = mergeable
	head := pr.HeadSHA
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: head, RemoteHead: head, BaseSHA: i.BaseSHA, TargetHead: targetHead, PR: &pr,
		CI: &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}},
	}
}

// TestReadyItemWhoseConflictAppearsIsRepaired is the live case: PR #271 was
// clean when the item became ready, other pull requests merged, and the forge
// now says it conflicts. The item leaves ready through the draft a repair starts
// with, resumes the implementer on the target head, and runs a round that merges
// it, exactly as the repair of a pull request that conflicts while it waits for
// checks does.
func TestReadyItemWhoseConflictAppearsIsRepaired(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)

	got, e, err := AdvanceFactory(i, readyConflictObservation(i, "conflicting", "target"), now)
	if err != nil || e == nil || e.Kind != "set_draft" {
		t.Fatalf("a ready pull request that conflicts derived %+v (decision %+v) err=%v, want the draft the repair starts with", e, got.Decision, err)
	}
	if got.Decision != nil || got.State == "ready" || !factoryHistoryHas(got, factoryEventReadyConflicting) {
		t.Fatalf("state=%s decision=%+v history=%+v", got.State, got.Decision, got.History)
	}
	// The forge's answer to the draft: the same pull request, now a draft.
	pr := got.PRs[0]
	pr.Draft = true
	got, err = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &pr}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || got.State != "checking" {
		t.Fatalf("the repair's draft was treated as a revocation: state=%s decision=%+v", got.State, got.Decision)
	}

	draft := readyConflictObservation(got, "conflicting", "target")
	got, e, err = AdvanceFactory(got, draft, now)
	if err != nil || e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("after the draft derived %+v (decision %+v) err=%v, want the implementer's resume", e, got.Decision, err)
	}
	got = completeEffect(t, got, e, now)
	got, e, err = AdvanceFactory(got, draft, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 || e.ExpectedBase != "target" {
		t.Fatalf("after the resume derived %+v (decision %+v) err=%v, want round 2 on the target head", e, got.Decision, err)
	}
	if got.State != "repairing" || got.Rounds[1].BaseSHA != "target" {
		t.Fatalf("state=%s rounds=%+v", got.State, got.Rounds)
	}
	prompt, err := BuildFactoryPrompt(got, *e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"conflicts with its target branch main", "git merge target", "both sides' intent", "Run the relevant tests"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestReadyItemUnknownMergeabilityIsAskedAgain proves GitHub's lazily computed
// "unknown" is never read as clean or as conflicting: the ready item is left
// alone, its link records that nothing is known, and the read that follows is
// acted on.
func TestReadyItemUnknownMergeabilityIsAskedAgain(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)

	clean, e, err := AdvanceFactory(i, readyConflictObservation(i, "clean", "target"), now)
	if err != nil || e != nil || clean.State != "ready" {
		t.Fatalf("a clean read derived %+v state=%s err=%v", e, clean.State, err)
	}
	if got := clean.Completion.Links[0].PR.Mergeable; got != "clean" {
		t.Fatalf("link mergeable = %q, want clean", got)
	}

	unknown, e, err := AdvanceFactory(clean, readyConflictObservation(clean, "unknown", "target"), now.Add(time.Minute))
	if err != nil || e != nil || unknown.State != "ready" || unknown.Decision != nil {
		t.Fatalf("an unknown read derived %+v state=%s decision=%+v err=%v", e, unknown.State, unknown.Decision, err)
	}
	if got := unknown.Completion.Links[0].PR.Mergeable; got != "unknown" {
		t.Fatalf("link mergeable = %q after an unknown read: it must not keep saying clean", got)
	}

	conflicting, e, err := AdvanceFactory(unknown, readyConflictObservation(unknown, "conflicting", "target"), now.Add(2*time.Minute))
	if err != nil || e == nil || e.Kind != "set_draft" {
		t.Fatalf("the read after unknown derived %+v err=%v, want the repair to start", e, err)
	}
	if got := conflicting.Completion.Links[0].PR.Mergeable; got != "conflicting" {
		t.Fatalf("link mergeable = %q, want conflicting: a stale clean link is the bug", got)
	}
}

// TestCleanReadyItemIsLeftAlone proves a ready item whose pull request still
// merges cleanly is not touched, however often it is read.
func TestCleanReadyItemIsLeftAlone(t *testing.T) {
	i, published := readyDeliveryItem(5)
	now := published.Add(3 * time.Hour)
	first, e, err := AdvanceFactory(i, readyConflictObservation(i, "clean", "target"), now)
	if err != nil || e != nil || first.State != "ready" || first.Decision != nil {
		t.Fatalf("%+v %+v %v", e, first.Decision, err)
	}
	again, e, err := AdvanceFactory(first, readyConflictObservation(first, "clean", "target"), now.Add(time.Hour))
	if err != nil || e != nil || again.Version != first.Version || len(again.Effects) != len(first.Effects) || len(again.History) != len(first.History) {
		t.Fatalf("a repeated clean read moved the item: effect=%+v", e)
	}
}

// TestReadyConflictWithNoRoundsLeftAsksAPerson proves the repair respects the
// round allowance: with none left, the item says what is wrong and what the
// person can do, as a decision they can answer, instead of repairing for free or
// sitting ready.
func TestReadyConflictWithNoRoundsLeftAsksAPerson(t *testing.T) {
	i, published := readyDeliveryItem(1)
	now := published.Add(3 * time.Hour)
	got, e, _ := AdvanceFactory(i, readyConflictObservation(i, "conflicting", "target"), now)
	pr := got.PRs[0]
	pr.Draft = true
	got, _ = CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &pr}, now)
	draft := readyConflictObservation(got, "conflicting", "target")
	got, e, _ = AdvanceFactory(got, draft, now)
	got = completeEffect(t, got, e, now)
	got, e, err := AdvanceFactory(got, draft, now)
	if err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "exhausted" || len(got.Rounds) != 1 {
		t.Fatalf("no rounds left: effect=%+v decision=%+v rounds=%d err=%v", e, got.Decision, len(got.Rounds), err)
	}
	for _, want := range []string{"#1", "conflicts with main", "allowance is spent", "grant a round"} {
		if !strings.Contains(got.Decision.Reason, want) {
			t.Errorf("the decision's reason lacks %q: %s", want, got.Decision.Reason)
		}
	}
	// Granting a round resumes the repair on the same conflict.
	if err := factoryApplyCommand(&got, FactoryCommand{RequestID: "more", Kind: "retry", DecisionID: got.Decision.ID, AdditionalRounds: 1, Reason: "repair it"}, now); err != nil {
		t.Fatal(err)
	}
	got, e, err = AdvanceFactory(got, draft, now)
	if err != nil || e == nil || e.Kind != "implement" || e.Round != 2 {
		t.Fatalf("after the grant derived %+v (decision %+v) err=%v", e, got.Decision, err)
	}
}

// readyBatchJournal is a journal holding the ready item of the live case: its
// delivery pull request is #12, linked as the completion's reviewed pull
// request, and the batch to merge it is authorized.
func readyBatchJournal(t *testing.T, now time.Time) (*FactoryStore, FactoryItem) {
	t.Helper()
	s, item := batchJournal(t, now, 12)
	ready, _ := readyDeliveryItem(5)
	saved, err := s.Update(item.ID, "ready-fixture", item.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Branch = "marshal/factory/item"
		dst.PRs = []FactoryPR{reviewedPR(12)}
		dst.PRs[0].HeadSHA = "head"
		dst.Rounds, dst.Workers, dst.Effects = ready.Rounds, ready.Workers, ready.Effects
		for n := range dst.Effects {
			dst.Effects[n].ID = dst.ID + "-seed-" + dst.Effects[n].ID
		}
		dst.Grants = ready.Grants
		completion := factoryCompletionOf(*dst)
		completion.Links[0].PR = dst.PRs[0]
		completion.Links[0].PR.Mergeable = "clean"
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return s, saved
}

// TestMergeRefusedForConflictsStopsTheBatchAndStartsTheRepair replays the live
// history: the person pressed "Merge and complete", and the forge answered 405
// "Pull Request has merge conflicts". The batch stops with that said, the
// refusal is journalled as a detection even though the forge's mergeability read
// still says clean, and the ready item is sent to repair.
func TestMergeRefusedForConflictsStopsTheBatchAndStartsTheRepair(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	refusal := &forgeAPIError{statusCode: 405, message: "Pull Request has merge conflicts"}
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}, mergeErr: errors.Join(ErrFactoryMergeRejected, refusal)}
	c := batchController(s, forge, forge, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0].HeadSHA = "head"
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "merge-1", Kind: "merge_and_complete", ExpectedVersion: item.Version, Completion: cmd}); err != nil {
		t.Fatal(err)
	}
	advanceBatches(t, c)

	stopped := currentItem(t, s, item.ID)
	batch := stopped.Completion.Batch
	if batch.State != "stopped" || batch.Steps[0].State != "failed" {
		t.Fatalf("batch: %+v", batch)
	}
	for _, want := range []string{"#12", "conflicts with main", "405", "sending the implementer"} {
		if !strings.Contains(batch.Steps[0].Result, want) {
			t.Errorf("the step's result lacks %q: %s", want, batch.Steps[0].Result)
		}
	}
	if got := stopped.Completion.Links[0].PR.Mergeable; got != "conflicting" {
		t.Fatalf("the reviewed link still says %q after the forge refused its merge for conflicts", got)
	}
	if !factoryHistoryHas(stopped, factoryEventMergeConflict) {
		t.Fatalf("the refusal was not journalled as a detection: %+v", stopped.History)
	}

	// The forge's read still says clean (it has not recomputed): the refusal is
	// what starts the repair.
	obs := readyConflictObservation(stopped, "clean", "target")
	next, e, err := AdvanceFactory(stopped, obs, now)
	if err != nil || e == nil || e.Kind != "set_draft" || !factoryHistoryHas(next, factoryEventReadyConflicting) {
		t.Fatalf("after the refusal derived %+v (decision %+v) err=%v, want the repair to start", e, next.Decision, err)
	}
	// And a repair that already started is not started twice by the same refusal.
	pr2 := next.PRs[0]
	pr2.Draft = true
	next, _ = CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &pr2}, now)
	if factoryReadyConflictOwed(next) || factoryConflictRepairOwed(next) == false {
		t.Fatalf("owed=%v pending=%v after the draft", factoryReadyConflictOwed(next), factoryConflictRepairOwed(next))
	}
}

// TestMergeRefusedForOtherReasonsIsNotAConflict proves only a refusal about
// conflicts starts a repair: a refusal for failing checks stops the batch and
// leaves the item alone.
func TestMergeRefusedForOtherReasonsIsNotAConflict(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}, mergeErr: errors.Join(ErrFactoryMergeRejected, &forgeAPIError{statusCode: 405, message: "Required status check is expected"})}
	c := batchController(s, forge, forge, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0].HeadSHA = "head"
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "merge-1", Kind: "merge_and_complete", ExpectedVersion: item.Version, Completion: cmd}); err != nil {
		t.Fatal(err)
	}
	advanceBatches(t, c)
	stopped := currentItem(t, s, item.ID)
	if stopped.Completion.Batch.State != "stopped" || factoryHistoryHas(stopped, factoryEventMergeConflict) || stopped.Completion.Links[0].PR.Mergeable != "clean" {
		t.Fatalf("a refusal that is not about conflicts: %+v", stopped.Completion)
	}
}

// TestMergeIsNotAuthorizedForAKnownConflict proves the batch is refused before
// anything is sent when the link the person reviewed already says conflicting.
func TestMergeIsNotAuthorizedForAKnownConflict(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	item, err := s.Update(item.ID, "conflict-link", item.Version, []byte(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.Completion.Links[0].PR.Mergeable = "conflicting"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	pr := reviewedPR(12)
	pr.HeadSHA = "head"
	forge := &batchForge{prs: map[int]FactoryPR{12: pr}}
	c := batchController(s, forge, forge, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0].HeadSHA = "head"
	_, err = c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "merge-1", Kind: "merge_and_complete", ExpectedVersion: item.Version, Completion: cmd})
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "conflicts with main") {
		t.Fatalf("err = %v, want a conflict refusal naming main", err)
	}
	if len(forge.merges) != 0 {
		t.Fatalf("a merge was sent: %v", forge.merges)
	}
}

// TestReadyMonitorSendsAConflictingPullRequestToRepair proves the repair is
// reached by the controller, not only by the pure rule: the monitor that reads a
// ready item's pull request journals the repair's draft the moment the forge
// says it conflicts, and leaves a clean one unwritten.
func TestReadyMonitorSendsAConflictingPullRequestToRepair(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		mergeable string
		repaired  bool
	}{{"clean", false}, {"unknown", false}, {"conflicting", true}} {
		t.Run(tc.mergeable, func(t *testing.T) {
			s, item := readyBatchJournal(t, now)
			f := &loopEffects{store: s, observation: readyConflictObservation(item, tc.mergeable, "target")}
			c := NewFactoryController(s, f, func() time.Time { return now })
			c.admitAfterRecovery()
			c.monitorReadyOnce(context.Background())
			saved := currentItem(t, s, item.ID)
			last := factoryLastEffect(saved)
			if tc.repaired {
				if saved.State == "ready" || last == nil || last.Kind != "set_draft" || last.Status != "prepared" || saved.Decision != nil {
					t.Fatalf("a conflicting ready item: state=%s last=%+v decision=%+v", saved.State, last, saved.Decision)
				}
				return
			}
			if saved.State != "ready" || len(saved.Effects) != len(item.Effects) {
				t.Fatalf("a %s ready item was moved: state=%s effects=%d", tc.mergeable, saved.State, len(saved.Effects))
			}
		})
	}
}

// TestFactoryGetSaysAFailedMergeAndAConflict proves factory_get tells a client
// what the Studio tells a person: the merge that failed and why, that the
// pull request conflicts, and whether the factory is repairing it or needs a
// person.
func TestFactoryGetSaysAFailedMergeAndAConflict(t *testing.T) {
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	s, item := readyBatchJournal(t, now)
	forge := &batchForge{prs: map[int]FactoryPR{12: func() FactoryPR { p := reviewedPR(12); p.HeadSHA = "head"; return p }()},
		mergeErr: errors.Join(ErrFactoryMergeRejected, &forgeAPIError{statusCode: 405, message: "Pull Request has merge conflicts"})}
	c := batchController(s, forge, forge, func() time.Time { return now })
	cmd := mergeCommand("merge_and_complete", "squash", "continue", 12)
	cmd.PRs[0].HeadSHA = "head"
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "merge-1", Kind: "merge_and_complete", ExpectedVersion: item.Version, Completion: cmd}); err != nil {
		t.Fatal(err)
	}
	advanceBatches(t, c)
	stopped := currentItem(t, s, item.ID)

	view := (&Server{}).factoryToolDetail("project", stopped)
	if view.Completion == nil || view.Completion.Mergeable != "conflicting" || view.Completion.Batch == nil || view.Completion.Batch.State != "stopped" {
		t.Fatalf("completion: %+v", view.Completion)
	}
	if st := view.Completion.Batch.Steps[0]; st.State != "failed" || !strings.Contains(st.Result, "conflicts with main") {
		t.Fatalf("step: %+v", st)
	}
	if view.Conflict == nil || view.Conflict.State != factoryConflictRepairing {
		t.Fatalf("conflict: %+v, want the factory repairing it", view.Conflict)
	}

	// The same conflict with the factory unable to repair it is the person's.
	factoryDecision(&stopped, "exhausted", factoryConflictBudgetReason(stopped), now)
	stopped.State = "needs_input"
	view = (&Server{}).factoryToolDetail("project", stopped)
	if view.Conflict == nil || view.Conflict.State != factoryConflictNeedsYou || !strings.Contains(view.Conflict.Reason, "allowance is spent") {
		t.Fatalf("conflict: %+v, want needs_you with the reason", view.Conflict)
	}

	clean, _ := readyDeliveryItem(5)
	if v := (&Server{}).factoryToolDetail("project", clean); v.Conflict != nil {
		t.Fatalf("a clean ready item reports a conflict: %+v", v.Conflict)
	}
}

// TestFactoryObserveReadsTheTargetHeadWhenARepairIsOwed proves the observation
// carries the target head for a repair the journal owes even while the forge's
// mergeability read says clean or unknown: a merge the forge refused for
// conflicts, and the conflict draft that waits for the implementer's resume,
// both need the commit to merge, and neither may wait for the forge to catch up.
func TestFactoryObserveReadsTheTargetHeadWhenARepairIsOwed(t *testing.T) {
	h := newDeliveryHarness(t)
	h.created = true
	i, err := h.store.Get(h.id)
	if err != nil {
		t.Fatal(err)
	}
	i.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", BaseSHA: h.base}}
	work := filepath.Join(t.TempDir(), "main")
	gitText(t, "", "clone", h.bare, work)
	gitText(t, work, "config", "user.email", "fixture@example.com")
	gitText(t, work, "config", "user.name", "Fixture")
	gitText(t, work, "push", "origin", "HEAD:refs/heads/"+i.Branch)
	gitText(t, work, "commit", "--allow-empty", "-m", "main moves")
	gitText(t, work, "push", "origin", "HEAD:main")
	moved := gitText(t, work, "rev-parse", "HEAD")

	refused := factoryCopy(i)
	refused.State = "ready"
	refused.History = append(refused.History, FactoryEvent{Kind: factoryEventMergeConflict})
	drafted := factoryCopy(i)
	drafted.State = "checking"
	drafted.Effects = append(drafted.Effects, FactoryEffect{ID: "draft", Kind: "set_draft", Status: "completed"})
	drafted.History = append(drafted.History, FactoryEvent{Kind: factoryEventReadyConflicting, EffectID: "draft"})

	h.mergeable = "true"
	for name, tc := range map[string]struct {
		item FactoryItem
		want string
	}{"a merge refused for conflicts": {refused, moved}, "a conflict draft awaiting the repair": {drafted, moved}, "a clean pull request": {i, ""}} {
		o, err := h.effects.Observe(context.Background(), tc.item)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if o.TargetHead != tc.want {
			t.Fatalf("%s: target head %q, want %q", name, o.TargetHead, tc.want)
		}
	}
}
