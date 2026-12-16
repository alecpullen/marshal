package bridge

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// A ready item's delivery pull request can start conflicting with its base after
// the factory marked it ready: other pull requests merge, and the forge says so
// when it is asked. The factory asks while the item waits, and a conflict makes
// the item leave ready for the repair a conflicting pull request always gets
// (the implementer merges the target branch in, and the round goes back through
// checks and review), built on the same pieces rather than a second path.
const (
	// factoryEventReadyConflicting marks the set_draft a ready item derives
	// because its pull request conflicts. Such a draft is a step of the repair,
	// never a revocation: the item does not ask a person about it.
	factoryEventReadyConflicting = "ready_conflicting"
	// factoryEventMergeConflict is what a merge the forge refused for conflicts
	// journals. It is detection by the forge's own refusal, which holds even
	// while the forge's mergeability read still says otherwise.
	factoryEventMergeConflict = "completion_merge_conflict"
)

// factoryMergeRefusedForConflict reports whether a merge the forge refused was
// refused because the pull request conflicts with its base. GitHub answers 405
// "Pull Request has merge conflicts"; the test is the status and the word
// rather than the exact sentence, because the sentence is the forge's.
func factoryMergeRefusedForConflict(err error) bool {
	if err == nil || !errors.Is(err, ErrFactoryMergeRejected) {
		return false
	}
	var api *forgeAPIError
	if errors.As(err, &api) {
		switch api.statusCode {
		case 405, 409, 422:
			return strings.Contains(strings.ToLower(api.message), "conflict")
		}
	}
	return false
}

// factoryReadyConflictOwed reports whether a merge the forge refused for
// conflicts has not been answered yet: the newest such event is newer than the
// draft the repair began with. An item that went through the repair and came
// back to ready has answered it.
func factoryReadyConflictOwed(i FactoryItem) bool {
	if i.State != "ready" {
		return false
	}
	merge, drafted := -1, -1
	for n, ev := range i.History {
		switch ev.Kind {
		case factoryEventMergeConflict:
			merge = n
		case factoryEventReadyConflicting:
			drafted = n
		}
	}
	return merge >= 0 && merge > drafted
}

// factoryDraftForConflict reports whether effectID is the set_draft a ready item
// derived for a conflict with its base.
func factoryDraftForConflict(i FactoryItem, effectID string) bool {
	for _, ev := range i.History {
		if ev.Kind == factoryEventReadyConflicting && ev.EffectID == effectID {
			return true
		}
	}
	return false
}

// factoryEventReadyAdoptedHead marks the set_draft a ready item derives because it
// stands on a head an adoption moved it onto that no review has read yet. Like the
// conflict draft it is a step of the run, never a revocation: the adopted head's
// checks and its review follow, and no decision is raised (design D2).
const factoryEventReadyAdoptedHead = "ready_head_adopted"

// factoryDraftForAdoptedHead reports whether effectID is the set_draft a ready item
// derived for a head an adoption moved it onto: the head the item stands on is
// reviewed again before the pull request merges.
func factoryDraftForAdoptedHead(i FactoryItem, effectID string) bool {
	if effectID == "" {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventReadyAdoptedHead && ev.EffectID == effectID {
			return true
		}
	}
	return false
}

// factoryEventDraftForWork marks the set_draft an item derives to return its
// delivery pull request to draft before the step it owes: the work it
// continues into (a restack, an implement, a review, an update), or its ready
// step, whose evidence reads the draft. It is the one rule every exit from
// ready goes through — a refused merge, an answered need conflict, a retry —
// and, like the conflict and target drafts, a step of the run and never a
// revocation. Message names the step the draft precedes.
const factoryEventDraftForWork = "ready_drafted"

// factoryWorkStep reports whether kind is a step that does the item's work or
// brings a worker to it: a restack, an implement, a review, an update, or the
// resume of a parked worker that runs one.
func factoryWorkStep(kind string) bool {
	switch kind {
	case "restack", "implement", "describe", "review", "update", "resume":
		return true
	}
	return false
}

// factoryEventReadyOwnership marks the set_draft a ready item derives because the
// pull request's identity, branch, base or head moved outside factory ownership.
// Its completion raises the ownership conflict, not a revoked readiness: the
// person's adoption is the answer, and `conflict` means ownership only (design D2).
const factoryEventReadyOwnership = "ready_ownership_changed"

// factoryDraftForOwnership reports whether effectID is the set_draft a ready item
// derived for a change outside factory ownership.
func factoryDraftForOwnership(i FactoryItem, effectID string) bool {
	if effectID == "" {
		return false
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventReadyOwnership && ev.EffectID == effectID {
			return true
		}
	}
	return false
}

// factoryDeriveOwnershipDraft derives the set_draft a ready pull request takes when
// its identity, branch, base or head moved outside factory ownership. The ready
// pull request steps back to draft and its completion raises the ownership conflict
// the person answers, rather than a revoked readiness that would not admit an
// adoption (design D2).
func factoryDeriveOwnershipDraft(i *FactoryItem, now time.Time, message string) *FactoryEffect {
	e := factoryNext(i, "set_draft", "", 0, now)
	i.State = "checking"
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyOwnership, EffectID: e.ID, Message: message})
	return e
}

// factoryDeriveAdoptedHeadDraft derives the set_draft a ready pull request takes when
// the head it stands on is one an adoption moved the item onto. A ready pull request
// is never rewritten under its reviewer or its checks, so it steps back to draft, and
// the adopted head's checks and a review of it run before it merges again (design D2).
func factoryDeriveAdoptedHeadDraft(i *FactoryItem, now time.Time) *FactoryEffect {
	e := factoryNext(i, "set_draft", "", 0, now)
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventReadyAdoptedHead, EffectID: e.ID,
		Message: fmt.Sprintf("delivery PR #%d stands on head %s, which no review has read; returning it to draft so that head's checks and review run before it merges",
			i.PRs[len(i.PRs)-1].Number, factorySeedShortSHA(i.Rounds[len(i.Rounds)-1].HeadSHA))})
	i.State = "checking"
	return e
}

// factoryJournalPRNotDraft reports whether the journal records the item's
// newest pull request as an open pull request that is not a draft: the ready
// pull request the factory marked ready and has not returned to draft since.
func factoryJournalPRNotDraft(i FactoryItem) bool {
	if len(i.PRs) == 0 {
		return false
	}
	p := i.PRs[len(i.PRs)-1]
	return p.State == "open" && !p.Draft
}

// factoryPRNeedsDraft reports whether the item's delivery pull request has to be
// returned to draft before the work it owes: the journal records it as open and
// not a draft, and the observation — when it carries the pull request — does not
// already report it a draft. A forge that reports a draft needs no draft
// derived for it, whatever the journal still says.
func factoryPRNeedsDraft(i FactoryItem, o FactoryObservation) bool {
	if !factoryJournalPRNotDraft(i) {
		return false
	}
	if o.PR != nil && factoryPRMatches(i, *o.PR) && o.PR.State == "open" && o.PR.Draft {
		return false
	}
	return true
}

// factoryDraftForWork reports the step a set_draft was derived to precede, and
// whether the draft was derived to return a ready pull request to draft at all.
func factoryDraftForWork(i FactoryItem, effectID string) (string, bool) {
	if effectID == "" {
		return "", false
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventDraftForWork && ev.EffectID == effectID {
			return ev.Message, true
		}
	}
	return "", false
}

// factoryDraftForStep derives the set_draft an item owes before the step it
// continues into: it journals the step the draft precedes, and puts the item
// where a draft's wait is read.
func factoryDraftForStep(i *FactoryItem, step string, now time.Time) *FactoryEffect {
	e := factoryNext(i, "set_draft", "", 0, now)
	i.State = "checking"
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventDraftForWork, EffectID: e.ID, Message: step})
	return e
}

// factoryDraftForWorkReason says, for the journal and the timeline, why a
// ready pull request went back to draft and what the item waits on next.
func factoryDraftForWorkReason(step string) string {
	if step == "set_ready" {
		return "the pull request went back to draft so the ready step can read it as a draft again; the item waits on the checks of the head it re-readies"
	}
	return "the pull request went back to draft for the " + step + " the item owes; the item waits on the head that step pushes"
}

// factoryConflictRepairOwed reports whether the journal owes the item a conflict
// repair that the next observation has to carry the target head for: a ready item
// whose merge the forge refused for conflicts, or one whose conflict draft is
// the newest step and waits for the repair to start.
func factoryConflictRepairOwed(i FactoryItem) bool {
	if factoryReadyConflictOwed(i) {
		return true
	}
	if last := factoryLastEffect(i); last != nil && last.Kind == "set_draft" && last.Status == "completed" && factoryDraftForConflict(i, last.ID) {
		return true
	}
	return false
}

// factoryReadyConflictTarget is the target branch commit a ready item's conflict
// repair merges, or empty when the item has no conflict to repair: the forge says
// the open pull request conflicts, or the forge refused its merge for conflicts
// and the repair is still owed. "unknown" is never a conflict and never clean —
// GitHub has not computed it yet — so it asks again on the next read.
func factoryReadyConflictTarget(i FactoryItem, o FactoryObservation) string {
	if i.State != "ready" || i.Stack != nil || o.PR == nil || o.PR.State != "open" || o.Error != "" {
		return ""
	}
	if o.PR.Mergeable != "conflicting" && !factoryReadyConflictOwed(i) {
		return ""
	}
	return strings.TrimSpace(o.TargetHead)
}

// factoryConflictRepairTarget is the target branch commit the implementer's turn
// merges because the delivery pull request conflicts, and whether a conflict is
// owed at all (design D4).
//
// It is read from the journal's newest unanswered conflict, never from the step
// beside the implement effect. A conflict outlives the effect that first saw it:
// a stop for the allowance, the person's grant, the park that hands the lane
// back and the resume that ends the wait all stand between it and the turn, and
// the round the grant buys is still the round the conflict asked for. Reading it
// from the adjacent effect is what made a granted repair change nothing, because
// after a park and a resume the effect beside the implement is a plain resume.
//
// A conflict is answered when a publish completes after it — the merge the
// repair made landed — and by nothing else: a park, a resume and a failed turn
// leave it owed, and an effect that ended without publishing never answered it.
func factoryConflictRepairTarget(i FactoryItem) (string, bool) {
	found := -1
	for n, ev := range i.History {
		switch {
		case ev.Kind == "pr_conflicting", ev.Kind == factoryEventUpdateConflict:
			found = n
		case ev.Kind == "effect_completed" && ev.Message == "publish" && factoryPublishPushed(i, ev.EffectID):
			found = -1
		}
	}
	if found < 0 {
		return "", false
	}
	id := i.History[found].EffectID
	for n := range i.Effects {
		if i.Effects[n].ID != id {
			continue
		}
		e := &i.Effects[n]
		// An update whose merge git could not make names the target it tried to
		// merge; a resume derived for a delivery conflict names it as the base
		// the repair stands on.
		if target, ok := factoryUpdateConflict(e); ok {
			return target, true
		}
		if e.Kind == "resume" && e.ExpectedBase != "" {
			return e.ExpectedBase, true
		}
		break
	}
	return "", false
}

// factoryPublishPushed reports whether the publish an `effect_completed` event
// names reached the remote, which is what answers a conflict.
//
// A publish the pre-push check stopped pushed nothing and is completed all the
// same, so the implementer answers the check in the round it is already in
// (design C4). Its completion is journalled with the publish's own kind, so on
// the timeline it reads like a push that landed — and the merge it never made
// answers nothing. The journal says which it was twice: a `prepush_failed`
// entry naming the effect, and the outcome's own pre-push stop reason.
func factoryPublishPushed(i FactoryItem, effectID string) bool {
	for _, ev := range i.History {
		if ev.Kind == "prepush_failed" && ev.EffectID == effectID {
			return false
		}
	}
	for n := range i.Effects {
		if i.Effects[n].ID != effectID {
			continue
		}
		if o := i.Effects[n].Outcome; o != nil && (o.StopReason == factoryPrePushFailed || o.StopReason == factoryPrePushUnavailable) {
			return false
		}
		break
	}
	return true
}

// factoryConflictBudgetReason says why a conflict repair cannot start for want
// of a round, in words for the person who can grant one.
func factoryConflictBudgetReason(i FactoryItem) string {
	number := 0
	if len(i.PRs) > 0 {
		number = i.PRs[len(i.PRs)-1].Number
	}
	return fmt.Sprintf("pull request #%d conflicts with %s and the implementation round allowance is spent, so no implementer can be sent to resolve it; grant a round to have the conflict repaired, or resolve it by hand", number, factoryTargetBranch(i))
}

// The states a conflict between the delivery pull request and its base can be
// in, as an item reports them (factory_get, and the Studio's own reading of the
// same journal).
const (
	// factoryConflictRepairing: the factory is resolving it on its own, so the
	// item is being repaired and asks nothing of the person.
	factoryConflictRepairing = "repairing"
	// factoryConflictNeedsYou: the factory cannot resolve it itself, and the
	// item's decision says why.
	factoryConflictNeedsYou = "needs_you"
)

// factoryConflictEvents are the journal entries that record a conflict between
// the delivery pull request and its base being found.
var factoryConflictEvents = map[string]bool{
	"pr_conflicting":             true,
	"restack_conflict":           true,
	factoryEventReadyConflicting: true,
	factoryEventMergeConflict:    true,
	factoryEventUpdateConflict:   true,
}

// factoryConflictStatus reads the item's journal for a conflict the factory
// found and has not finished answering. The answer is empty when there is none
// or it is over — the repair published its head, so checks and review follow as
// they do after any round, and a pull request that is ready again is not
// conflicting.
func factoryConflictStatus(i FactoryItem) (state, reason string) {
	found := -1
	for n, ev := range i.History {
		if factoryConflictEvents[ev.Kind] {
			found = n
		}
	}
	if found < 0 {
		return "", ""
	}
	switch i.State {
	case "draft", "stopped", "stopping", "closed", "discarded":
		return "", ""
	case "ready":
		if !factoryReadyConflictOwed(i) {
			return "", ""
		}
	}
	for _, ev := range i.History[found+1:] {
		if ev.Kind == "effect_completed" && ev.Message == "publish" {
			return "", ""
		}
	}
	if i.Decision != nil {
		return factoryConflictNeedsYou, i.Decision.Reason
	}
	return factoryConflictRepairing, i.History[found].Message
}

// factoryEventCIWait is the journal entry that says the checks of the head the
// item pushed are taking longer than its wait allowance. It is a fact about the
// wait and not a question: the factory goes on reading the forge by itself.
const factoryEventCIWait = "ci_wait"

// factoryCIWaitNoted reports whether the long wait that began at since is
// already in the journal, so a wait that goes on is said once and not on every
// read.
func factoryCIWaitNoted(i FactoryItem, since time.Time) bool {
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if ev.Kind == factoryEventCIWait && !ev.At.Before(since) {
			return true
		}
	}
	return false
}

// factoryNoteChecksWait journals, once per pushed head, that the checks are
// taking longer than the item's wait allowance. Slow checks are a wait the
// factory keeps itself, reading the forge on its own cadence until they finish:
// nothing here is a question for a person, and the item stays where it is.
//
// The wait is the checks of the head the item last pushed — a publish, or a
// restack or update that published a new head — so it is counted from that step
// and not from an earlier one, which would spend the whole wait before the
// checks of a head pushed a moment ago could even start.
func factoryNoteChecksWait(i *FactoryItem, r FactoryRound, conf FactoryConfig, now time.Time) {
	if i == nil || conf.CIWaitSeconds <= 0 {
		return
	}
	since := r.StartedAt
	for n := len(i.Effects) - 1; n >= 0; n-- {
		if e := i.Effects[n]; e.Kind == "publish" || ((e.Kind == "restack" || e.Kind == "update") && !factoryRestackRepair(&e) && (e.Outcome == nil || e.Outcome.Error == "")) {
			since = e.CreatedAt
			break
		}
	}
	if since.IsZero() || now.Sub(since) < time.Duration(conf.CIWaitSeconds)*time.Second || factoryCIWaitNoted(*i, since) {
		return
	}
	i.History = append(i.History, FactoryEvent{At: now, Kind: factoryEventCIWait, Message: "required checks are still pending; the factory keeps reading them and carries on when they finish"})
}
