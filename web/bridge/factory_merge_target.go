package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Older daemons journalled an automatic branch update when the target
// advanced. Finish those updates and honor their existing authorizations
// on replay. New merge requests leave target freshness to the forge.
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

// factoryDeliveryStep reports whether the merge step is the item's own delivery
// pull request: the branch the factory built, tested and can bring up to date.
// A linked pull request of somebody else's is merged on the person's review
// alone, as it always was.
//
// The identity compared is the forge's own id, like everywhere else on the
// merge path: a forge that reports no node id still has to recognise its own
// delivery pull request, or the target-currency guard would be skipped rather
// than applied (factoryForgeID, factoryMergeStepID).
func factoryDeliveryStep(i FactoryItem, step FactoryMergeStep) bool {
	if len(i.PRs) == 0 {
		return false
	}
	p := i.PRs[len(i.PRs)-1]
	id := factoryForgeID(p)
	return id != "" && id == factoryMergeStepID(step) && p.Number == step.Number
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
	host, err := f.hostForWorker(item, e.Worker)
	if err != nil {
		return out, err
	}
	oldHead := e.ExpectedHead
	if len(item.PRs) > 0 && item.PRs[len(item.PRs)-1].HeadSHA != "" {
		oldHead = item.PRs[len(item.PRs)-1].HeadSHA
	}
	oldBase := ""
	if n := len(item.Rounds); n > 0 {
		oldBase = item.Rounds[n-1].BaseSHA
	}
	head, mergedTree, conflicts, err := host.MergeTarget(ctx, item, *e.Worker, oldHead, target)
	if err != nil {
		return out, fmt.Errorf("%w: update: %v", ErrFactoryUncertain, err)
	}
	if len(conflicts) > 0 {
		out.BaseSHA = target
		out.Error = factoryUpdateConflictReason(target, conflicts)
		out.Confirmed = true
		return out, nil
	}
	// The project's own quick check runs here too: a target merge git makes
	// cleanly can still not build, and CI finding that costs a whole round for
	// the same reason a failed publish does (design C4). It runs on the merged
	// tree, before anything is pushed, with the target commit in
	// MARSHAL_CHECK_BASE. A merge that changed nothing has nothing new to check:
	// the head it would push is the one already checked when it was published.
	if head != oldHead {
		run, err := host.PrePush(ctx, item, e, *e.Worker, target, head, mergedTree)
		if err != nil {
			if errors.Is(err, ErrFactoryUncertain) {
				return out, err
			}
			return out, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
		}
		if run.Check != nil {
			out.PrePush = run.Check
		}
		if run.PlanEvidence != nil {
			out.PlanEvidence = run.PlanEvidence
		}
		if run.StopReason != "" {
			out.StopReason, out.Error, out.Output, out.Confirmed = run.StopReason, run.Error, run.Output, run.Confirmed
			// Nothing is pushed, and the merge is undone, so the checkout is
			// exactly where it was: the implementer answers the check in the
			// round it is already in, on the target it could not merge.
			if err := host.UndoTargetMerge(ctx, item, *e.Worker, oldHead); err != nil {
				return out, fmt.Errorf("%w: undo update: %v", ErrFactoryUncertain, err)
			}
			return out, nil
		}
	}
	res, err := host.ProduceResult(ctx, item, *e.Worker, target)
	if err != nil {
		return out, fmt.Errorf("%w: update publish: %v", ErrFactoryUncertain, err)
	}
	head, tree, err := f.pushResult(ctx, item, *e.Worker, res, target, oldHead, false)
	if err != nil {
		return out, fmt.Errorf("%w: update publish: %v", ErrFactoryUncertain, err)
	}
	out.HeadSHA, out.TreeSHA, out.BaseSHA = head, tree, target
	if n := len(item.Rounds); n > 0 && (item.Rounds[n-1].Review != nil || item.Rounds[n-1].PlanEvidence != nil) {
		// A head the target was already in is the reviewed head itself; any
		// other carries the review when the item's own patches are unchanged,
		// by the same patch-id reasoning a restack uses (spec §4.3). The plan
		// evidence rides the same comparison, unchecked on a new base (R6).
		carried := head == oldHead
		if !carried && oldBase != "" {
			if carried, err = host.ReviewCarried(ctx, item, *e.Worker, oldBase, oldHead, target, head); err != nil {
				return out, fmt.Errorf("%w: update patch ids: %v", ErrFactoryUncertain, err)
			}
		}
		if carried {
			r := item.Rounds[n-1]
			if r.Review != nil {
				out.Report = &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: oldBase, HeadSHA: oldHead, InputsAccessible: true, Summary: "the update merged the target branch without changing the item's own patches"}
			}
			if r.PlanEvidence != nil && (out.PlanEvidence == nil || out.PlanEvidence.HeadSHA != head) {
				// Fresh evidence the update's own PrePush took on the pushed
				// head stands as it is; the carried evidence applies only when
				// there is none. A head that did not move keeps the test
				// result it had; one the merge moved is checked out again with
				// no test result, so it needs an automatic check or a review
				// (R6).
				ev := *r.PlanEvidence
				ev.BaseSHA, ev.HeadSHA = target, head
				if head != oldHead {
					ev.Checked = false
					ev.Commands = nil
				}
				out.PlanEvidence = &ev
			}
		}
	}
	// The merge ran and was pushed: the outcome is known, exactly as it is for
	// the merge git could not make above. Execute returns this outcome from the
	// "update" case rather than falling through to the confirmation every other
	// mechanical effect gets, so an unconfirmed success reaches
	// CompleteFactoryEffect, is refused as a conflict, and is journalled as an
	// uncertain effect with a recovery decision — the factory telling a person
	// it lost a worker it never lost.
	out.Confirmed = true
	return out, nil
}

// A merge the batch declined because the target moved is carried forward: the
// person asked for it, and the factory's own update changed nothing they
// reviewed. Once the updated head is ready again — its checks passed — the
// factory authorizes the same merge on that head itself and the batch runs it,
// checking CI on the new head at merge time. It carries only when all of
// these hold, and otherwise the person presses Merge again, as before:
//
//   - the update was a mechanical merge of the target (or, for a stacked item,
//     the restack onto it) that left the item's own patch unchanged, by the
//     patch-id comparison that carries the review; an update git could not make,
//     a conflict repair or any other round in between is not;
//   - nothing revoked the person's authorization in between: no command that
//     changes what they decided (a stop, a reopen, an answer, a retry, an
//     acceptance, an adopted head, a new approval), no decision, and no new
//     approval revision;
//   - fewer than factoryMergeCarryLimit automatic updates were made for this
//     merge request, so an item never chases a busy target for ever.
const (
	// factoryEventMergeCarried is the journal's record that a declined merge
	// was authorized again on the updated head without a new press, and why.
	factoryEventMergeCarried = "completion_merge_carried"
	// factoryEventMergeCarryCancelled records a person's command that revoked
	// a carried merge before it ran.
	factoryEventMergeCarryCancelled = "completion_merge_carry_cancelled"
	// factoryEventMergeCarryExhausted records a merge request that met a
	// moved target once more after its automatic updates ran out.
	factoryEventMergeCarryExhausted = "completion_merge_carry_exhausted"
	// factoryMergeCarryLimit is how many automatic updates one merge request
	// may take.
	factoryMergeCarryLimit = 3
)

// factoryMergeCarryKeeps are the commands that leave a carried merge standing:
// ordering the queue, reading pull request evidence, and the planning steps of a
// revision that change nothing until it is authorized and activated (an
// activation appends an approval, which revokes the carry by itself). A new
// merge command authorizes a batch of its own, which supersedes the carry.
// Every other command is a person's decision about the item, and revokes it.
var factoryMergeCarryKeeps = map[string]bool{
	"rank":                    true,
	"link_pr":                 true,
	"refresh_pr_evidence":     true,
	"merge_pr":                true,
	"merge_and_complete":      true,
	"revision_propose":        true,
	"revision_assess_request": true,
	"revision_assess_claim":   true,
	"revision_assess_result":  true,
	"revision_assess_retry":   true,
	"revision_reject":         true,
	"revision_supersede":      true,
	// A route change moves which model a worker starts on and nothing the
	// person decided about the item's work.
	"set_route": true,
}

// factoryMergeRequestStart is the history index of the person's newest merge
// authorization, or -1 when there is none.
func factoryMergeRequestStart(i FactoryItem) int {
	for n := len(i.History) - 1; n >= 0; n-- {
		if i.History[n].Kind == "completion_batch_authorized" {
			return n
		}
	}
	return -1
}

// factoryMergeUpdatesSince counts the declines for a moved target since the
// person's newest merge authorization: each one is an update made for it.
func factoryMergeUpdatesSince(i FactoryItem, start int) int {
	n := 0
	for k := start + 1; k < len(i.History) && k >= 0; k++ {
		if i.History[k].Kind == factoryEventMergeTargetMoved {
			n++
		}
	}
	return n
}

// factoryMergeCarryPending reports whether the newest batch was stopped by a
// decline for a moved target that has not been carried, superseded or
// cancelled yet, and the history index of that decline.
func factoryMergeCarryPending(i FactoryItem) (int, bool) {
	completion := factoryCompletionOf(i)
	if completion.Batch == nil || completion.Batch.State != "stopped" {
		return -1, false
	}
	declined := -1
	for n := len(i.History) - 1; n >= 0; n-- {
		switch i.History[n].Kind {
		case factoryEventMergeTargetMoved:
			declined = n
		case "completion_batch_authorized", factoryEventMergeCarried, factoryEventMergeCarryCancelled, factoryEventMergeCarryExhausted:
			if declined < 0 {
				return -1, false
			}
		}
		if declined >= 0 {
			break
		}
	}
	return declined, declined >= 0
}

// factoryCancelCarriedMerge revokes a pending carried merge when a person's
// command changes what they decided. It is applied inside the command's own
// mutation, so a refused command cancels nothing.
func factoryCancelCarriedMerge(i *FactoryItem, kind string, now time.Time) {
	if factoryMergeCarryKeeps[kind] {
		return
	}
	if _, pending := factoryMergeCarryPending(*i); !pending {
		return
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventMergeCarryCancelled, Message: fmt.Sprintf("the merge declined because the target moved will not go ahead on its own: %s changed what was decided; ask for the merge again once the item is ready", kind)})
}

// factoryMergeCarry answers the batch a pending carried merge becomes, and the
// journal's words for it, when every condition holds; ok is false otherwise,
// and the person merges by hand.
func factoryMergeCarry(i FactoryItem) (FactoryMergeBatch, string, bool) {
	declined, pending := factoryMergeCarryPending(i)
	if !pending || i.State != "ready" || i.Decision != nil || len(i.PRs) == 0 || len(i.Approvals) == 0 {
		return FactoryMergeBatch{}, "", false
	}
	start := factoryMergeRequestStart(i)
	if start < 0 || start > declined {
		return FactoryMergeBatch{}, "", false
	}
	authorizedAt := i.History[start].At
	if factoryLatestWorkApproval(i).ApprovedAt.After(authorizedAt) {
		// A new approval revision after the person asked: they asked for a
		// merge of other work.
		return FactoryMergeBatch{}, "", false
	}
	// The update that answered the decline: its draft is the newest
	// ready_target_moved after the decline.
	draft := ""
	for n := len(i.History) - 1; n > declined; n-- {
		if i.History[n].Kind == factoryEventReadyTargetMoved {
			draft = i.History[n].EffectID
			break
		}
	}
	if draft == "" {
		return FactoryMergeBatch{}, "", false
	}
	from := -1
	for n := range i.Effects {
		if i.Effects[n].ID == draft {
			from = n
			break
		}
	}
	if from < 0 {
		return FactoryMergeBatch{}, "", false
	}
	// Only the update's own steps may stand between the decline and now: any
	// other step (a repair round, a review, a publish) changed the head in a
	// way nobody reviewed for this merge.
	var mechanical *FactoryEffect
	for n := from; n < len(i.Effects); n++ {
		e := &i.Effects[n]
		if e.Status != "completed" || e.Outcome == nil {
			return FactoryMergeBatch{}, "", false
		}
		switch e.Kind {
		case "set_draft", "resume", "park", "set_ready":
			if e.Outcome.Error != "" {
				return FactoryMergeBatch{}, "", false
			}
		case "update", "restack":
			if mechanical != nil || e.Outcome.Error != "" || e.Outcome.Report == nil || e.Outcome.HeadSHA == "" {
				// A second update, one git could not make, or one whose patch
				// ids changed: the person decides.
				return FactoryMergeBatch{}, "", false
			}
			mechanical = e
		default:
			return FactoryMergeBatch{}, "", false
		}
	}
	last := i.Effects[len(i.Effects)-1]
	head := i.PRs[len(i.PRs)-1].HeadSHA
	if mechanical == nil || last.Kind != "set_ready" || !last.Outcome.Confirmed || head == "" || head != mechanical.Outcome.HeadSHA || !factoryRevisionCurrent(i, last.ApprovalRevision) {
		return FactoryMergeBatch{}, "", false
	}
	old := factoryCompletionOf(i).Batch
	failed := -1
	for n, s := range old.Steps {
		if s.State == "failed" {
			failed = n
			break
		}
	}
	if failed < 0 || !factoryDeliveryStep(i, old.Steps[failed]) {
		return FactoryMergeBatch{}, "", false
	}
	updates := factoryMergeUpdatesSince(i, start)
	carried := 0
	for k := start + 1; k < len(i.History); k++ {
		if i.History[k].Kind == factoryEventMergeCarried {
			carried++
		}
	}
	steps := make([]FactoryMergeStep, 0, len(old.Steps)-failed)
	for n := failed; n < len(old.Steps); n++ {
		s := old.Steps[n]
		s.State, s.Result = "unattempted", ""
		if n == failed {
			s.HeadSHA = head
		}
		steps = append(steps, s)
	}
	batch := FactoryMergeBatch{
		ID:            fmt.Sprintf("batch-%s-%s-carry-%d", i.ID, old.RequestID, carried+1),
		RequestID:     old.RequestID,
		State:         "active",
		CompleteAfter: old.CompleteAfter,
		RunChoice:     old.RunChoice,
		Steps:         steps,
	}
	why := fmt.Sprintf("the merge of #%d asked for at %s goes ahead on the updated head %s without a new press: the factory's update merged %s cleanly, the item's own patch is unchanged, and its checks passed (automatic update %d of %d)",
		steps[0].Number, authorizedAt.UTC().Format(time.RFC3339), factorySeedShortSHA(head), factorySeedShortSHA(mechanical.Outcome.BaseSHA), updates, factoryMergeCarryLimit)
	return batch, why, true
}

// carryMergeRequests authorizes again, on the updated head, every merge the
// batch declined for a moved target whose carry conditions now hold
// (factoryMergeCarry). The batch driver runs it like any other, and checks CI
// again before it sends anything.
func (c *FactoryController) carryMergeRequests(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if factoryHeld(item) {
			continue
		}
		if _, _, ok := factoryMergeCarry(item); !ok {
			continue
		}
		now := c.now()
		_, err := c.internalUpdate(item, "completion_merge_carried", func(dst *FactoryItem) error {
			batch, why, ok := factoryMergeCarry(*dst)
			if !ok {
				return ErrFactoryConflict
			}
			completion := factoryCompletionOf(*dst)
			completion.Batch = &batch
			dst.Completion = &completion
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventMergeCarried, Message: why})
			return nil
		})
		if err != nil && !errors.Is(err, ErrFactoryConflict) {
			return err
		}
	}
	return nil
}
