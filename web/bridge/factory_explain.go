package bridge

import (
	"fmt"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryExplainTriedMax bounds what the tried list carries: the newest
// automatic events about the stop, so a card never grows without limit.
const factoryExplainTriedMax = 5

// factoryExplainTriedTextMax bounds one automatic event's phrase when the
// bridge has no own words for its kind and reads the event's message.
const factoryExplainTriedTextMax = 160

// factoryExplain is a stop told plainly (factory decision cards R1): what
// happened, what kind of cause it is, what the factory already tried, and the
// one command the person should most likely send, with the other admitted
// commands beside it.
//
// It is a pure function over the item, the actions its status admits now, and
// the journal the view reads its conflicting needs from, so the guidance and
// the actions can never disagree: every recommendation and every alternative
// is one of actions, and a kind the item does not admit is never offered.
// The raw decision reason stays as Detail, unchanged. An item that holds no
// decision is not stopped with a cause and has nothing to explain.
func factoryExplain(i FactoryItem, actions []string, view factoryItemView) *contract.FactoryExplain {
	if i.Decision == nil {
		return nil
	}
	kind := i.Decision.Kind
	reason := i.Decision.Reason
	what := factoryExplainWhat(kind)
	if factoryRepositoryUnreadable(i.Decision) {
		what = "The item's repository couldn't be read."
	}
	if kind == "recovery" && factoryReportUnwritable(i) {
		what = "The step finished; its report could not be written"
	}
	e := &contract.FactoryExplain{
		What:   what,
		Cause:  factoryCauseOf(kind, reason),
		Tried:  factoryExplainTried(i),
		Detail: reason,
	}
	admitted := make(map[string]bool, len(actions))
	for _, action := range actions {
		admitted[action] = true
	}
	var recommend *contract.FactoryExplainAction
	switch kind {
	case "recovery":
		// An outcome nobody knows is read again rather than repaired: the
		// factory holds the stop until the next read says what happened.
		if admitted["reconcile"] {
			recommend = factoryExplainAction("reconcile")
		}
	case "worker_failed", "not_converging", "exhausted":
		// The work stopped with its steps still worth keeping: a retry goes
		// on from the committed work, and carries what the factory already
		// knows it has to fix (factory retry guidance).
		if admitted["retry"] {
			recommend = factoryExplainAction("retry")
			recommend.Reason = factoryRetryBrief(i)
		}
	case "question", "finding_dispute", factoryUnreportableKind:
		// The worker asked, or the implementer and reviewer disagree: the
		// person's answer is the one command that moves the work on.
		if admitted["answer"] {
			recommend = factoryExplainAction("answer")
		}
	case "need_failed":
		// A need this item builds on failed: the item goes on without it, or
		// stops. It is the Studio's need card, whose primary is the drop.
		if admitted["drop_need"] {
			recommend = factoryExplainAction("drop_need")
		}
	case "conflict":
		// The pull request's head is the item's own work, rebased outside
		// the factory: adopting the head it stands on now keeps the work
		// rather than throwing it away with a retry.
		if admitted["adopt_head"] {
			recommend = factoryExplainAction("adopt_head")
		}
	case factoryStalledKind:
		// Nothing is moving the item and nothing explains it: check again
		// reads it and lets the scheduler look for its next step.
		if admitted["reconcile"] {
			recommend = factoryExplainAction("reconcile")
		}
	case "need_conflict":
		// A conflict with a need the factory still owns and has not merged
		// is the factory's to wait for, not the person's to answer: the
		// question clears itself once the need's head moves or merges, and
		// no primary action is offered until then (design C3). Only a
		// conflict whose needs have settled is answered by dropping one.
		if waiting := factoryExplainNeedConflictWaiting(i, view); waiting != "" {
			e.Waiting = waiting
		} else if admitted["drop_need"] {
			recommend = factoryExplainAction("drop_need")
		}
	default:
		// A kind outside the plan's own list still gets the most likely
		// admitted command rather than no primary action at all (factory
		// decision cards R1: every stop recommends the one command the person
		// should most likely send).
		recommend = factoryExplainDefaultRecommendation(i, admitted)
	}
	e.Recommend = recommend
	if kind == "recovery" && factoryReportUnwritable(i) {
		// Check again is the recommendation; Change the model comes second, so
		// moving the route is the next thing a person reaches for when no
		// approved model could write the report.
		if recommend == nil && admitted["reconcile"] {
			e.Recommend = factoryExplainAction("reconcile")
			recommend = e.Recommend
		}
		if admitted["set_route"] {
			e.Alternatives = append(e.Alternatives, *factoryExplainAction("set_route"))
		}
		for _, action := range actions {
			if (recommend != nil && action == recommend.Kind) || action == "set_route" {
				continue
			}
			e.Alternatives = append(e.Alternatives, *factoryExplainAction(action))
		}
		return e
	}
	for _, action := range actions {
		if recommend != nil && action == recommend.Kind {
			continue
		}
		e.Alternatives = append(e.Alternatives, *factoryExplainAction(action))
	}
	return e
}

// factoryReportUnwritable reports whether the stop is a finished step whose
// report no approved model could write. It reads the effect's journalled
// failure code, never the decision's prose, so an older journal without the
// code keeps its own words.
func factoryReportUnwritable(i FactoryItem) bool {
	last := factoryLastNonParkEffect(i)
	return last != nil && last.FailureCode == factoryFailureReportUnwritable
}

// factoryExplainDefaultRecommendation is the one command a stop kind the plan
// did not name should most likely send, chosen from the actions the item
// admits now. A retry carries the item's retry brief, as the named kinds do.
func factoryExplainDefaultRecommendation(i FactoryItem, admitted map[string]bool) *contract.FactoryExplainAction {
	for _, kind := range []string{"retry", "reconcile", "resume", "drop_need", "adopt_head", "accept", "soft_start"} {
		if !admitted[kind] {
			continue
		}
		action := factoryExplainAction(kind)
		if kind == "retry" {
			action.Reason = factoryRetryBrief(i)
		}
		return action
	}
	return nil
}

// factoryExplainAction words one admitted action for the card: its kind, the
// label the Studio draws on its button, the one line saying what it does, and
// the brief a retry is pre-filled with (set by the caller).
func factoryExplainAction(kind string) *contract.FactoryExplainAction {
	label, consequence := factoryExplainWords(kind)
	return &contract.FactoryExplainAction{
		Kind:        kind,
		Label:       label,
		Consequence: consequence,
	}
}

// factoryExplainWords is the label and the one-line consequence of one action
// kind. The labels are the Studio's own words, so a card drawn from the
// explain says what the card always said, and the consequence is a fixed line
// per kind: what pressing it does to the item and its work.
func factoryExplainWords(kind string) (label, consequence string) {
	switch kind {
	case "retry":
		return "Retry", "starts the work again from where it stopped"
	case "stop":
		return "Pause", "ends the item; its branch stays"
	case "resume":
		return "Resume", "continues the work from where it stopped"
	case "close":
		return "Close", "ends the work for good"
	case "reconcile":
		return "Check again", "reads the outcome again and clears the stop when it is known"
	case "drop_need":
		return "Drop this need", "removes the need and stacks on what is left"
	case "adopt_head":
		return "Adopt the pull request’s head", "takes the pull request's current head as the item's own work"
	case "soft_start":
		return "Start on current head", "starts on the blocking need's current head without dropping the need"
	case "delivery_choice":
		return "Finish here", "ends the run here, with the delivery pull request merged"
	case "recover":
		return "The worker has stopped", "records the worker stopped so the next attempt may start"
	case "stop_worker":
		return "Stop the worker and confirm", "stops the worker's process and records it stopped"
	case "discard":
		return "Discard", "throws the item away"
	case "set_route":
		return "Change the model", "changes the model for the next step"
	case "hold":
		return "Hold", "holds the item until you release it"
	case "extend_hold":
		return "Extend the hold", "keeps the item held longer"
	case "release_hold":
		return "Release the hold", "releases the item to go on"
	case "take_over":
		return "Take over the hold", "takes the hold over from its owner"
	case "approve":
		return "Approve and start", "approves the plan and starts the work"
	case "answer":
		return "Answer", "sends your answer and continues the work"
	case "accept":
		return "Accept", "accepts the known findings and moves on"
	case "merge_pr":
		return "Merge", "merges the reviewed pull request on the forge"
	case "merge_and_complete":
		return "Merge and complete", "merges the reviewed pull request and marks the work done"
	case "complete":
		return "Complete", "marks the work done without merging"
	case "reopen":
		return "Reopen", "reopens the item for more work"
	}
	return "Act on it", "sends the command to the factory"
}

// factoryExplainWhat is the one plain sentence saying what happened, by
// decision kind. A kind the bridge has no own sentence for stopped the item
// without saying more, and reads as "The item stopped." rather than as the
// bridge's raw words, which stay in Detail.
func factoryExplainWhat(kind string) string {
	switch kind {
	case "recovery":
		return "A step's outcome couldn't be confirmed."
	case "worker_failed":
		return "The worker's turn ended without finishing."
	case "not_converging":
		return "Reviews keep finding the same kind of problem."
	case "exhausted":
		return "The item used all its rounds."
	case "need_conflict":
		return "Two of the work this item builds on conflict."
	case "question":
		return "The worker asked a question."
	case "conflict":
		return "The pull request changed outside the factory."
	case "finding_dispute":
		return "The implementer and reviewer disagree about a finding."
	case factoryUnreportableKind:
		return "The plan requires checks its Git host cannot report."
	case "merge_cap":
		return "The work used all the conflict merges it was allowed."
	case "ci_unavailable":
		return "The pull request's checks couldn't be confirmed."
	case "restack_conflict":
		return "The work no longer stacks on its needs' branches."
	case "no_progress":
		return "A repair attempt changed nothing."
	case "verification_failed":
		return "The verification check failed."
	case "nothing_to_repair":
		return "There was nothing left to repair."
	case factoryStalledKind:
		return "Nothing is moving this item."
	case "need_failed":
		return "A need this item builds on failed."
	case "invalid_result":
		return "The worker's report was rejected."
	case "retarget_unavailable":
		return "The pull request couldn't be retargeted."
	case "readiness_revoked":
		return "The pull request's readiness was revoked."
	case "prepush_failed":
		return "The pre-push check kept failing."
	case "host_lost_pinned":
		return "The host this item is pinned to is unreachable."
	case "ready_refused":
		return "The item couldn't be marked ready."
	}
	return "The item stopped."
}

// factoryCauseOf classifies why the item stopped into the closed vocabulary
// the Studio groups stops by: environment, model, code, plan, external,
// conflict or unknown (factory decision cards R2).
//
// A conflict kind is a conflict whatever its reason says: the reason names the
// pull request's head or the commit git could not replay, not what the person
// has to repair. Every other kind reads the reason: the first phrase found
// wins, and a reason that names none is unknown rather than guessed from the
// kind, because "stopped" says nothing about why.
func factoryCauseOf(kind, reason string) string {
	switch kind {
	case "need_conflict", "conflict", "finding_dispute":
		return "conflict"
	case factoryUnreportableKind:
		return "external"
	case factoryStalledKind:
		return "environment"
	}
	lower := strings.ToLower(reason)
	for _, group := range factoryCausePhrases {
		for _, phrase := range group.phrases {
			if strings.Contains(lower, phrase) {
				return group.cause
			}
		}
	}
	return "unknown"
}

// factoryCausePhrases is the phrase table factoryCauseOf reads, in the order
// it is tried: a disk that is full is the environment before a quota it names,
// the code a review or check reported is code before a forge it ran through,
// and a plan question is read from the bridge's own words rather than a bare
// "plan" that could appear in any sentence.
var factoryCausePhrases = []struct {
	cause   string
	phrases []string
}{
	{cause: "environment", phrases: []string{
		"no space left", "enospc", "disk exhaustion", "disk full", "disk",
		"permission denied", "connection refused", "no such host",
		"is unreachable since",
	}},
	{cause: "model", phrases: []string{
		"request ceiling", "no stream activity", "reconnect budget of",
		"read stream: context deadline exceeded", "stream stalled",
		"provider's response was interrupted", "the provider's response was interrupted",
		"synthesizer reported an incomplete turn", "rate limit", "quota",
		"no usage left", "malformed report", "invalid worker report", "worker result invalid",
	}},
	{cause: "code", phrases: []string{
		"review finding", "per review", "should-fix and blocking",
		"checks failed", "ci failed", "build failed", "checks unavailable",
		"ci evidence unavailable", "ci evidence", "verification failed",
		"pre-push check", "times in a row", "has been resumed",
	}},
	{cause: "external", phrases: []string{
		"forge api returned", "github", "503", "502", "forge is unreachable",
	}},
	{cause: "plan", phrases: []string{
		"question", "criteria", "which plan", "plan change", "plan approval",
		"plan meet", "plan should",
	}},
}

// factoryExplainNeedConflictWaiting words the need a need_conflict decision
// waits for when that need is still owned by the factory and unmerged:
// "waiting for <title> (<state>)", or "" when every conflicting need has
// settled and the conflict is the person's.
//
// The needs are the decision's own, so nothing is read out of the reason's
// prose; a conflict journalled before NeedIDs existed names its one need in
// NeedID, as factoryDecisionNamesNeed reads it.
func factoryExplainNeedConflictWaiting(i FactoryItem, view factoryItemView) string {
	if i.Decision == nil || view == nil {
		return ""
	}
	ids := i.Decision.NeedIDs
	if len(ids) == 0 && i.Decision.NeedID != "" {
		ids = []string{i.Decision.NeedID}
	}
	for _, id := range ids {
		need, ok := factoryEdgeTarget(view, id)
		if !ok || !factoryNeedActive(need) {
			continue
		}
		title := strings.TrimSpace(need.Title)
		if title == "" {
			title = id
		}
		return fmt.Sprintf("waiting for %s (%s)", title, need.State)
	}
	return ""
}

// factoryExplainTried is what the factory already did about the stop: the
// automatic history events since a day before the decision was raised, oldest
// first, the newest factoryExplainTriedMax kept.
func factoryExplainTried(i FactoryItem) []string {
	if i.Decision == nil {
		return nil
	}
	since := i.Decision.CreatedAt.Add(-24 * time.Hour)
	var tried []string
	for _, event := range i.History {
		if event.At.Before(since) || !factoryExplainAutomatic(event) {
			continue
		}
		phrase := factoryExplainTriedPhrase(event)
		if phrase == "" {
			continue
		}
		tried = append(tried, phrase)
	}
	if len(tried) > factoryExplainTriedMax {
		tried = tried[len(tried)-factoryExplainTriedMax:]
	}
	return tried
}

// factoryExplainAutomatic reports whether a history event is one the factory
// took on its own: marked automatic when the journal carries the field, and
// for a journal written before the field existed the kinds the factory
// auto-settle wrote.
func factoryExplainAutomatic(event contract.FactoryEvent) bool {
	if event.Auto {
		return true
	}
	switch event.Kind {
	case "stall_retry", "auto_reconcile", "need_conflict_resolved", "escalation_grant", "escalation_fallback":
		return true
	}
	return false
}

// factoryExplainTriedPhrase is the short phrase one automatic event is told
// by. A kind the bridge has its own words for is said plainly; anything
// else automatic reads the event's own message, bounded, because an event a
// later bridge adds is still something the factory tried.
func factoryExplainTriedPhrase(event contract.FactoryEvent) string {
	switch event.Kind {
	case "stall_retry":
		return "retried after a stall"
	case "auto_reconcile":
		return "checked again automatically"
	case "need_conflict_resolved":
		return "the conflicting needs merged, so the question withdrew itself"
	case "escalation_grant":
		return "granted a guided round"
	case "escalation_fallback":
		return "switched to the fallback route"
	case "escalation_restore":
		return "restored the implementer route after the fallback rounds"
	case "need_conflict_retry":
		return "tried stacking again after a need moved"
	case "need_conflict_answered":
		return "the conflict was answered, so the item was queued to stack again"
	case "need_conflict_waiting":
		return "waited for a conflicting need to move or merge"
	case "pr_head_adopted":
		return "adopted the pull request's head, which descends from the recorded one"
	case "restack_refused_cleared":
		return "the restack was refused before it changed anything"
	case factoryEventStackApproved:
		return "approved a stack merge"
	case factoryEventStackGoesOn:
		return "went on with the stack merge on the rebased head"
	case factoryEventStackStopped:
		return "the stack merge stopped"
	}
	return factoryClipUTF8(strings.TrimSpace(event.Message), factoryExplainTriedTextMax)
}
