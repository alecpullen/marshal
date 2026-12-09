package bridge

import (
	"strings"
	"time"
)

// Why a factory item stopped, as the Studio words it (legibility spec D2).
//
// A cause refines a decision kind only where the kind covers more than one
// situation: a worker that failed says whether its report was rejected or its
// step failed, and a forge that could not be read says whether a check blocks
// the work, the forge is being retried, or it cannot be reached at all. Every
// other kind is its own cause, so a client switches on one closed vocabulary
// and never parses the bridge's prose.
const (
	factoryCauseWorkerStopped    = "worker_stopped"
	factoryCauseReportRejected   = "report_rejected"
	factoryCauseStepFailed       = "step_failed"
	factoryCauseChecksBlocked    = "checks_blocked"
	factoryCauseForgeRetrying    = "forge_retrying"
	factoryCauseForgeUnreachable = "forge_unreachable"
)

// The newest worker's state, as the fleet holds it (legibility spec D1).
const (
	// factoryWorkerLive: a runtime is running for the worker.
	factoryWorkerLive = "live"
	// factoryWorkerParked: the item gave the worker back and keeps its
	// checkout, so the work survives without a runtime.
	factoryWorkerParked = "parked"
	// factoryWorkerStopped: neither a runtime nor a park.
	factoryWorkerStopped = "stopped"
)

// factoryChecksBlockedReason is the reason advanceFactory writes for a
// `ci_unavailable` decision it raises when EvaluateFactoryCI found required
// evidence that cannot pass: a check that was cancelled, skipped or timed out,
// or one that needs approval on the forge. It is the one such reason that is
// about the checks rather than about reading them, which is what separates
// `checks_blocked` from the forge causes.
const factoryChecksBlockedReason = "CI evidence unavailable or blocked"

// factoryStopCause names why the item stopped, in the closed vocabulary above.
// It is empty when the item holds no decision: an item that is running has not
// stopped, and an empty cause is how a client tells the two apart.
func factoryStopCause(i FactoryItem) string {
	if i.Decision == nil {
		return ""
	}
	switch i.Decision.Kind {
	case "worker_failed":
		// An operator attestation is a person's word that the worker stopped,
		// so it is not the factory's step that failed (D2). It is checked
		// through the same rule the recovery path uses, never re-derived here:
		// what counts as an attested last effect is that function's business.
		if factoryLastAttested(i) {
			return factoryCauseWorkerStopped
		}
		if last := factoryLastEffect(i); last != nil && last.Outcome != nil &&
			strings.HasPrefix(last.Outcome.Error, ErrFactoryInvalidResult.Error()) {
			return factoryCauseReportRejected
		}
		return factoryCauseStepFailed
	case "invalid_result":
		// A report the controller's own checks rejected: the worker finished
		// its turn, but what it reported does not stand.
		return factoryCauseReportRejected
	case "ci_unavailable":
		switch {
		case i.Decision.Reason == factoryChecksBlockedReason:
			return factoryCauseChecksBlocked
		case strings.HasPrefix(i.Decision.Reason, factoryTransientReasonPrefix):
			// The factory is waiting a persistent transient failure out and
			// clears the decision itself on the next good read, so the person
			// is told to keep trying rather than to repair anything.
			return factoryCauseForgeRetrying
		default:
			return factoryCauseForgeUnreachable
		}
	}
	return i.Decision.Kind
}

// factoryLastRoundGrant is the newest grant that adds rounds to the item's
// allowance, beyond the initial one. The initial grant is the first in the
// journal: it is how many rounds the approval allowed, so it is the allowance
// itself rather than an extension of it.
//
// It exists because a retry may grant no rounds (legibility spec D4). Such a
// grant is journalled — the person's action is recorded — but it must never be
// read as "the allowance was extended", which is the question the no_progress
// rule asks of the grants when it decides whether a repair was attempted after
// the round it is looking at.
func factoryLastRoundGrant(i FactoryItem) (FactoryGrant, bool) {
	for n := len(i.Grants) - 1; n >= 1; n-- {
		if i.Grants[n].AdditionalRounds > 0 {
			return i.Grants[n], true
		}
	}
	return FactoryGrant{}, false
}

// factoryNoRoundGrantSince reports whether no grant has extended the item's
// allowance since t. It is the no_progress rule's question: a repair round that
// changed nothing is only worth stopping for when nobody has since granted
// more rounds. A zero-round retry grants nothing, so it never answers yes here
// — which is exactly why the rule reads the grants this way and not the newest
// one.
func factoryNoRoundGrantSince(i FactoryItem, t time.Time) bool {
	g, ok := factoryLastRoundGrant(i)
	return !ok || !g.At.After(t)
}

// factoryNextRound is the round number a `next` of `implement` would run, and 0
// for any other step: only an implementation step has a round.
func factoryNextRound(i FactoryItem, next string) int {
	if next != "implement" {
		return 0
	}
	return len(i.Rounds) + 1
}

// factoryRetryNeedsRounds reports whether a retry of this item must grant
// rounds (legibility spec D4).
//
// It is true when the item stopped because its allowance is spent — an
// `exhausted` or `no_progress` decision — because a retry then has nothing left
// to run. It is also true when the step the item continues into is an
// implementation round beyond the allowance, which is the same fact reached
// from the schedule rather than from the decision. Every other stop is a
// one-click retry: the work it continues into is already allowed.
func factoryRetryNeedsRounds(i FactoryItem, next string) bool {
	if i.Decision != nil && (i.Decision.Kind == "exhausted" || i.Decision.Kind == "no_progress") {
		return true
	}
	return next == "implement" && factoryNextRound(i, next) > factoryAllowance(i)
}
