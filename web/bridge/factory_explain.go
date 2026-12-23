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
	e := &contract.FactoryExplain{
		What:   factoryExplainWhat(kind),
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
	case "question", "finding_dispute":
		// The worker asked, or the implementer and reviewer disagree: the
		// person's answer is the one command that moves the work on.
		if admitted["answer"] {
			recommend = factoryExplainAction("answer")
		}
	case "conflict":
		// The pull request's head is the item's own work, rebased outside
		// the factory: adopting the head it stands on now keeps the work
		// rather than throwing it away with a retry.
		if admitted["adopt_head"] {
			recommend = factoryExplainAction("adopt_head")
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
	}
	e.Recommend = recommend
	for _, action := range actions {
		if recommend != nil && action == recommend.Kind {
			continue
		}
		e.Alternatives = append(e.Alternatives, *factoryExplainAction(action))
	}
	return e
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
// and a forge that answered an error is the forge before the code it checked.
var factoryCausePhrases = []struct {
	cause   string
	phrases []string
}{
	{cause: "environment", phrases: []string{
		"no space left", "enospc", "disk", "permission denied", "connection refused", "no such host",
	}},
	{cause: "model", phrases: []string{
		"request ceiling", "no stream activity", "provider's response was interrupted",
		"synthesizer reported an incomplete turn", "rate limit", "quota",
	}},
	{cause: "external", phrases: []string{
		"forge api returned", "github", "503", "502",
	}},
	{cause: "code", phrases: []string{
		"review finding", "checks failed", "ci failed", "build failed",
	}},
	{cause: "plan", phrases: []string{
		"question", "criteria", "plan",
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
	}
	return factoryClipUTF8(strings.TrimSpace(event.Message), factoryExplainTriedTextMax)
}
