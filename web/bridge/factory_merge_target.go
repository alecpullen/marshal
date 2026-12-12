package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// A delivery pull request is merged on the strength of the checks that passed
// on it, and those checks only describe the target branch they ran against.
// Another pull request that merges after them moves the target, and a merge on
// the old evidence lands code nobody tested together: PR #338 passed against a
// main that still had db.ChunkWithVector, merged after #349 removed it, and
// left main red for six hours.
//
// So the factory merges a delivery pull request only while the target branch's
// head is still a commit its checks ran against. When the target has moved, the
// merge is not sent: the batch stops saying so, and the factory brings the
// branch up to date itself — a mechanical merge of the target when git can make
// one, the implementer's conflict repair when it cannot — and the item comes
// back to ready only once checks have passed on the updated head. The person
// asks for the merge again then, and it is checked again against the target as
// it stands at that moment.
//
// Only the item about to merge is updated, and only once per merge asked for: a
// ready item nobody asked to merge is left alone however often the target
// moves, so one merge never sets every other ready item rebuilding.
const (
	// factoryEventMergeTargetMoved is what a merge batch journals when it
	// declines to merge the delivery pull request because the target branch
	// moved after the commit its checks ran against. It is the detection; the
	// update it owes follows.
	factoryEventMergeTargetMoved = "merge_target_moved"
	// factoryEventReadyTargetMoved marks the set_draft a ready item derives to
	// begin that update. Like the conflict draft, it is a step of the update
	// and never a revocation.
	factoryEventReadyTargetMoved = "ready_target_moved"
	// factoryEventUpdateConflict is what an update git could not merge
	// journals: the implementer's conflict repair is the next step.
	factoryEventUpdateConflict = "update_conflict"
)

// factoryMergeTestedOn reports whether target — the target branch's head as the
// remote has it now — is a commit the item's passing checks ran against: the
// base the newest round stands on (the head contains it, so the head's checks
// describe the merge), or the base the delivery pull request recorded when it
// was opened or last brought up to date (no commit has reached the target since,
// so every check that ran on it ran against this target). Anything else is a
// target that moved after the evidence was made.
func factoryMergeTestedOn(i FactoryItem, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	if n := len(i.Rounds); n > 0 && i.Rounds[n-1].BaseSHA == target {
		return true
	}
	if n := len(i.PRs); n > 0 && i.PRs[n-1].BaseSHA == target {
		return true
	}
	return false
}

// factoryDeliveryStep reports whether the merge step is the item's own delivery
// pull request: the branch the factory built, tested and can bring up to date.
// A linked pull request of somebody else's is merged on the person's review
// alone, as it always was.
func factoryDeliveryStep(i FactoryItem, step FactoryMergeStep) bool {
	if len(i.PRs) == 0 {
		return false
	}
	p := i.PRs[len(i.PRs)-1]
	return p.NodeID != "" && p.NodeID == step.NodeID && p.Number == step.Number
}

// factoryMergeTargetReader reads the head of an item's target branch for the
// merge check. The production effects answer it with the remote's own ref; a
// controller without it cannot tell what the checks were run against, and a
// merge batch refuses to merge a delivery pull request rather than guess.
type factoryMergeTargetReader interface {
	mergeTargetHead(ctx context.Context, item FactoryItem) (string, error)
}

// The production effects must answer the merge check, or every delivery merge
// would be refused for want of it.
var _ factoryMergeTargetReader = (*factoryEffects)(nil)

// mergeTargetHead reads the item's target branch head from the remote, exactly
// as a queued item's base is read.
func (f *factoryEffects) mergeTargetHead(ctx context.Context, item FactoryItem) (string, error) {
	repo, cred, err := f.repoCred(ctx, item)
	if err != nil {
		return "", err
	}
	return f.targetHead(ctx, item, repo, cred)
}

// factoryMergeTargetMovedReason says why the merge was not sent, for the step's
// result and the journal.
func factoryMergeTargetMovedReason(i FactoryItem, step FactoryMergeStep, target string) string {
	tested := ""
	if n := len(i.Rounds); n > 0 {
		tested = i.Rounds[n-1].BaseSHA
	}
	if tested == "" && len(i.PRs) > 0 {
		tested = i.PRs[len(i.PRs)-1].BaseSHA
	}
	return fmt.Sprintf("%s moved to %s after the checks of pull request #%d ran against %s, so merging it now would land code that was never tested with what is on %s; the factory is bringing the branch up to date and running its checks again, and the merge can be asked for again once the item is ready",
		step.BaseRef, factorySeedShortSHA(target), step.Number, factorySeedShortSHA(tested), step.BaseRef)
}

// factoryUpdateOwed reports whether a merge the batch declined because the
// target moved has not been answered yet: the newest such detection is newer
// than the draft an update (or a conflict repair, which merges the target too)
// began with. An item that went through either and came back to ready has
// answered it.
func factoryUpdateOwed(i FactoryItem) bool {
	if i.State != "ready" {
		return false
	}
	moved, answered := -1, -1
	for n, ev := range i.History {
		switch ev.Kind {
		case factoryEventMergeTargetMoved:
			moved = n
		case factoryEventReadyTargetMoved, factoryEventReadyConflicting:
			answered = n
		}
	}
	return moved >= 0 && moved > answered
}

// factoryDraftForUpdate reports whether effectID is the set_draft a ready item
// derived to bring its branch up to date with a target that moved.
func factoryDraftForUpdate(i FactoryItem, effectID string) bool {
	if effectID == "" {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventReadyTargetMoved && ev.EffectID == effectID {
			return true
		}
	}
	return false
}

// factoryUpdateAwaited reports whether the item's next step is the update its
// draft began: the newest effect is that completed draft, or the resume of the
// parked implementer that followed it (an update runs in the implementer's
// checkout, so a parked one is reopened first).
func factoryUpdateAwaited(i FactoryItem) bool {
	if i.Stack != nil {
		// A stacked item is brought up to date by its restack.
		return false
	}
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == "resume" && e.Status == "completed" && (e.Outcome == nil || e.Outcome.Error == "") {
			continue
		}
		return e.Kind == "set_draft" && e.Status == "completed" && e.Outcome != nil && e.Outcome.Confirmed && e.Outcome.Error == "" && factoryDraftForUpdate(i, e.ID)
	}
	return false
}

// factoryUpdateConflict reports whether e is an update whose merge git could not
// make, and the target commit it tried to merge. The implementer's conflict
// repair stands on that commit.
func factoryUpdateConflict(e *FactoryEffect) (string, bool) {
	if e == nil || e.Kind != "update" || e.Status != "completed" || e.Outcome == nil || e.Outcome.Error == "" || e.Outcome.BaseSHA == "" {
		return "", false
	}
	return e.Outcome.BaseSHA, true
}

// factoryUpdateConflictReason says, for the implementer that resolves it, the
// target commit a merge could not be made with and the paths that conflicted.
func factoryUpdateConflictReason(target string, paths []string) string {
	return fmt.Sprintf("merging %s conflicts in %s", target, strings.Join(paths, ", "))
}

// stopCompletionStepTargetMoved stops the batch at a delivery pull request
// whose checks ran against an older target, and journals the detection the
// update is derived from. Nothing was dispatched, so the step failed rather than
// became uncertain, and the batch needs a new decision once the item is ready.
func (c *FactoryController) stopCompletionStepTargetMoved(itemID string, n int, reason string) error {
	current, err := c.store.Get(itemID)
	if err != nil {
		return nil
	}
	now := c.now()
	_, err = c.internalUpdate(current, "completion_step_failed", func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		batch := completion.Batch
		if batch == nil || batch.State != "active" || n >= len(batch.Steps) || !factoryMergeStepOpen(batch.Steps[n].State) {
			return ErrFactoryConflict
		}
		step := batch.Steps[n]
		step.State = "failed"
		step.Result = reason
		batch.Steps[n] = step
		batch.State = "stopped"
		completion.Batch = batch
		dst.Completion = &completion
		dst.History = append(dst.History,
			FactoryEvent{At: now, Kind: "completion_batch_stopped", Message: fmt.Sprintf("#%d failed: %s", step.Number, reason)},
			FactoryEvent{At: now, Kind: factoryEventMergeTargetMoved, Message: reason},
		)
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// mergeTargetCurrent answers whether the item's delivery pull request may be
// merged now: the target branch's head is a commit its checks ran against. ok
// false with a nil error is a target that moved, and target names it. An error
// is a target that could not be read, which is never permission to merge.
func (c *FactoryController) mergeTargetCurrent(ctx context.Context, item FactoryItem) (ok bool, target string, err error) {
	reader, has := c.effects.(factoryMergeTargetReader)
	if !has {
		return false, "", fmt.Errorf("%w: the target branch's head cannot be read, so the factory cannot tell what the checks ran against", errFactoryConfig)
	}
	target, err = reader.mergeTargetHead(ctx, item)
	if err != nil {
		return false, "", err
	}
	if strings.TrimSpace(target) == "" {
		return false, "", fmt.Errorf("the target branch %s has no head", factoryTargetBranch(item))
	}
	return factoryMergeTestedOn(item, target), target, nil
}

// update brings the item's branch up to date with the target that moved: the
// target's head is merged into the published head in the implementer's
// checkout and the merge is pushed. A merge git cannot make is aborted, nothing
// is pushed, and the outcome names the target and the paths so the
// implementer's conflict repair can resolve them on it.
func (f *factoryEffects) update(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID}
	if e.Worker == nil {
		return out, fmt.Errorf("%w: update worker missing", ErrFactoryRefused)
	}
	if item.Stack != nil {
		return out, fmt.Errorf("%w: a stacked item is brought up to date by its restack", ErrFactoryRefused)
	}
	target := strings.TrimSpace(e.ExpectedBase)
	if target == "" {
		return out, fmt.Errorf("%w: update names no target commit", ErrFactoryRefused)
	}
	if f.git == nil {
		return out, fmt.Errorf("%w: git unavailable", ErrFactoryRefused)
	}
	oldHead := e.ExpectedHead
	if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadSHA != "" {
		oldHead = item.PRs[len(item.PRs)-1].HeadSHA
	}
	oldBase := ""
	if n := len(item.Rounds); n > 0 {
		oldBase = item.Rounds[n-1].BaseSHA
	}
	head, _, conflicts, err := f.git.MergeTarget(ctx, item, *e.Worker, oldHead, target)
	if err != nil {
		return out, fmt.Errorf("%w: update: %v", ErrFactoryUncertain, err)
	}
	if len(conflicts) > 0 {
		out.BaseSHA = target
		out.Error = factoryUpdateConflictReason(target, conflicts)
		out.Confirmed = true
		return out, nil
	}
	head, tree, err := f.git.Publish(ctx, item, *e.Worker, oldHead)
	if err != nil {
		return out, fmt.Errorf("%w: update publish: %v", ErrFactoryUncertain, err)
	}
	out.HeadSHA, out.TreeSHA, out.BaseSHA = head, tree, target
	if n := len(item.Rounds); n > 0 && item.Rounds[n-1].Review != nil {
		// A head the target was already in is the reviewed head itself; any
		// other carries the review when the item's own patches are unchanged,
		// by the same patch-id reasoning a restack uses (spec §4.3).
		carried := head == oldHead
		if !carried && oldBase != "" {
			if carried, err = f.git.ReviewCarried(ctx, item, *e.Worker, oldBase, oldHead, target, head); err != nil {
				return out, fmt.Errorf("%w: update patch ids: %v", ErrFactoryUncertain, err)
			}
		}
		if carried {
			out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: oldBase, HeadSHA: oldHead, InputsAccessible: true, Summary: "the update merged the target branch without changing the item's own patches"}
		}
	}
	return out, nil
}
