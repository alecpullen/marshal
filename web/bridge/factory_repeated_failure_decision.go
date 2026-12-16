// web/bridge/factory_repeated_failure_decision.go — the decision a step that
// keeps failing the same way raises, and the journal entry a person's retry of
// it leaves (journal-size design J3). The count behind it is in
// factory_repeated_failure.go.
package bridge

import (
	"fmt"
	"strings"
	"time"
)

// factoryDecisionRepeatedFailure is the decision kind a step that keeps failing
// the same way raises. It is a plain string like every other kind, so a client
// that does not know it still renders a decision (contract.FactoryDecision).
const factoryDecisionRepeatedFailure = "repeated_failure"

// factoryRepeatedFailureQuestion is what the person is asked. The count is
// three in the ordinary case, because the rule fires the first time a third
// identical failure appears; a journal written before the rule existed can
// carry a longer run, and the question then says how long.
func factoryRepeatedFailureQuestion(count int) string {
	if count == factoryRepeatedFailureLimit {
		return "This step has failed the same way three times. Retry it, or stop the item?"
	}
	return fmt.Sprintf("This step has failed the same way %d times. Retry it, or stop the item?", count)
}

// factoryRepeatedFailureDecision stops the item on a step that has failed the
// same way three times in a row. The reason names the step, the count and the
// last error as it was, so the person reads the failure itself and not a
// paraphrase of it.
func factoryRepeatedFailureDecision(i *FactoryItem, next FactoryEffect, count int, now time.Time) {
	reason := fmt.Sprintf("%s failed %d times in a row with the same error", next.Kind, count)
	if last := factoryLastFailedOutcome(*i, next.Kind); last != "" {
		reason += ": " + last
	}
	factoryDecision(i, factoryDecisionRepeatedFailure, reason, now)
	i.Decision.Question = factoryRepeatedFailureQuestion(count)
}

// factoryLastFailedOutcome is the newest completed step of this kind's error as
// the worker reported it, for the decision's reason: the person reads the
// failure itself rather than a paraphrase of it.
func factoryLastFailedOutcome(i FactoryItem, kind string) string {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind != kind || e.Status != "completed" || e.Outcome == nil {
			continue
		}
		return strings.TrimSpace(e.Outcome.Error)
	}
	return ""
}

// factoryJournalsRepeatedFailureRetry records the person's retry of a repeated
// failure: the step that retry sends is where the count starts again, so the
// failures it answered are behind the floor factoryRepeatedFailureFloor reads.
func factoryJournalsRepeatedFailureRetry(i *FactoryItem, now time.Time) {
	ev := FactoryEvent{At: now, Kind: factoryEventRepeatedFailureRetried, Message: "the step is sent again; the count starts from this retry"}
	if last := factoryLastEffect(*i); last != nil {
		ev.EffectID = last.ID
	}
	i.History = append(i.History, ev)
}

// factoryRoundFreeResumeLimit is how many times one round may be resumed
// without publishing anything before the factory asks a person instead of
// resuming again. It is the same three CI speed 4 puts on a pre-push failure,
// applied to the free work design D2 keeps inside its round: an answered
// question and an interrupted turn each cost nothing, and three in a row on one
// round without a head is a situation rather than a wait.
const factoryRoundFreeResumeLimit = 3

// factoryFreeResumeDecision stops the item on a round that has been resumed
// without publishing anything three times in a row (design D2). It is the
// item's existing repeated-failure decision, so the person's retry clears the
// count the way it clears any other, and the question says what the round kept
// doing rather than that a step failed.
func factoryFreeResumeDecision(i *FactoryItem, r FactoryRound, count int, now time.Time) {
	reason := fmt.Sprintf("round %d has been resumed %d times in a row without publishing anything", r.Number, count)
	if last := factoryLastFailedOutcome(*i, "implement"); last != "" {
		reason += ": " + last
	}
	factoryDecision(i, factoryDecisionRepeatedFailure, reason, now)
	i.Decision.Question = fmt.Sprintf("Round %d has been resumed %d times in a row without publishing anything. Retry it, or stop the item?", r.Number, count)
}
