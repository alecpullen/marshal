package bridge

import (
	"testing"
	"time"
)

// stoppedItem is loopItem() holding the decision under test and nothing else:
// the cause is derived from the decision kind, the last effect and the
// attestation history, so a test says exactly which of those it means.
func stoppedItem(kind, reason string) FactoryItem {
	i := loopItem()
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "decision-item-1", Kind: kind, Reason: reason}
	return i
}

// TestFactoryStopCauseNamesRecoveryCauses proves a recovery stop projects the
// stale-checkout cause its effect recorded, and the unconfirmed-outcome cause
// for an outcome the bridge named or a legacy decision with no code
// (factory stop recovery R3, R4; legibility D2).
func TestFactoryStopCauseNamesRecoveryCauses(t *testing.T) {
	recovery := func(code string, last *FactoryEffect) FactoryItem {
		i := stoppedItem("recovery", "worker outcome uncertain")
		if last != nil {
			last.FailureCode = code
			i.Effects = []FactoryEffect{*last}
		}
		return i
	}
	review := &FactoryEffect{Kind: "review", Status: "completed", WorkerRole: "reviewer"}
	for _, tc := range []struct {
		name string
		item FactoryItem
		want string
	}{
		{"a stale checkout", recovery(factoryFailureReviewCheckoutChanged, review), factoryCauseReviewCheckoutChanged},
		{"a named unconfirmed outcome", recovery(factoryFailureOutcomeUnconfirmed, review), factoryCauseOutcomeUnconfirmed},
		{"a legacy decision", recovery("", review), factoryCauseOutcomeUnconfirmed},
		{"no effect", recovery("", nil), factoryCauseOutcomeUnconfirmed},
	} {
		if got := factoryStopCause(tc.item); got != tc.want {
			t.Errorf("%s reads as cause %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestFactoryStopCauseNamesARejectedReport proves a worker_failed item whose
// last effect carried ErrFactoryInvalidResult reads as a rejected report rather
// than as a failed step: the worker finished its turn and what it said was
// refused, which is the one thing a person can fix by retrying.
func TestFactoryStopCauseNamesARejectedReport(t *testing.T) {
	i := stoppedItem("worker_failed", "Previous worker stopped; retry requires additional allowance")
	i.Effects = []FactoryEffect{{
		ID: "item-3", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1,
		Outcome: &FactoryOutcome{
			EffectID: "item-3",
			Error:    "factory worker result invalid: factory: completed implementer report requires a narration",
		},
	}}
	if got := factoryStopCause(i); got != factoryCauseReportRejected {
		t.Fatalf("cause = %q, want %q", got, factoryCauseReportRejected)
	}
}

// TestFactoryStopCauseNamesAnAttestedStop proves an operator attestation reads
// as the person's own stop. factoryLastAttested is what decides that, and this
// test builds the item it accepts rather than asserting on the attestation
// rules a second time.
func TestFactoryStopCauseNamesAnAttestedStop(t *testing.T) {
	i := stoppedItem("worker_failed", "Previous worker stopped; retry requires additional allowance")
	i.Effects = []FactoryEffect{{
		ID: "item-3", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1,
		Outcome: &FactoryOutcome{EffectID: "item-3", Error: "operator attested previous worker stopped: I stopped it"},
	}}
	i.History = []FactoryEvent{{At: time.Unix(1, 0), Kind: "operator_attestation", EffectID: "item-3"}}
	if !factoryLastAttested(i) {
		t.Fatalf("the fixture is not an attested stop, so the test would prove nothing")
	}
	if got := factoryStopCause(i); got != factoryCauseWorkerStopped {
		t.Fatalf("cause = %q, want %q", got, factoryCauseWorkerStopped)
	}
}

// TestFactoryStopCauseNamesAFailedStep proves a worker_failed item whose last
// effect failed for any other reason reads as the failed step it was.
func TestFactoryStopCauseNamesAFailedStep(t *testing.T) {
	i := stoppedItem("worker_failed", "the publish failed")
	i.Effects = []FactoryEffect{{
		ID: "item-4", Kind: "publish", Status: "completed", WorkerRole: "implementer",
		Outcome: &FactoryOutcome{EffectID: "item-4", Error: "git push: exit status 128"},
	}}
	if got := factoryStopCause(i); got != factoryCauseStepFailed {
		t.Fatalf("cause = %q, want %q", got, factoryCauseStepFailed)
	}
}

// TestFactoryStopCauseNamesARejectedReportAfterPark proves a worker_failed item
// whose implement or review effect failed with ErrFactoryInvalidResult still
// reads as report_rejected after parkWaiting appends a trailing completed park
// effect with an empty Outcome.Error.
func TestFactoryStopCauseNamesARejectedReportAfterPark(t *testing.T) {
	errMsg := ErrFactoryInvalidResult.Error() + ": factory: missing final JSON report"
	cases := []struct {
		name       string
		effectKind string
		role       string
		resumeTo   string
		reason     string
	}{
		{
			name:       "review rejected then parked (generic reason)",
			effectKind: "review",
			role:       "reviewer",
			resumeTo:   "review",
			reason:     "report rejected",
		},
		{
			name:       "review rejected then parked (production reason)",
			effectKind: "review",
			role:       "reviewer",
			resumeTo:   "review",
			reason:     errMsg,
		},
		{
			name:       "implement rejected then parked",
			effectKind: "implement",
			role:       "implementer",
			resumeTo:   "implement",
			reason:     errMsg,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := stoppedItem("worker_failed", tc.reason)
			i.Effects = []FactoryEffect{
				{
					ID: "effect-9", Kind: tc.effectKind, Status: "completed", WorkerRole: tc.role, Round: 1,
					Outcome: &FactoryOutcome{EffectID: "effect-9", Confirmed: true, Error: errMsg},
				},
				{
					ID: "effect-10", Kind: "park", Status: "completed", WorkerRole: tc.role, ResumeTo: tc.resumeTo,
					Outcome: &FactoryOutcome{EffectID: "effect-10", Confirmed: true},
				},
			}
			if got := factoryStopCause(i); got != factoryCauseReportRejected {
				t.Fatalf("cause = %q, want %q", got, factoryCauseReportRejected)
			}
		})
	}
}

// TestFactoryStopCauseNamesAFailedStepAfterPark proves a worker_failed item
// whose non-park effect failed with a non-ErrFactoryInvalidResult error still
// reads as step_failed after parkWaiting appends a trailing park effect.
func TestFactoryStopCauseNamesAFailedStepAfterPark(t *testing.T) {
	i := stoppedItem("worker_failed", "worker exited with status 1")
	i.Effects = []FactoryEffect{
		{
			ID: "effect-9", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 1,
			Outcome: &FactoryOutcome{EffectID: "effect-9", Confirmed: true, Error: "worker exited with status 1"},
		},
		{
			ID: "effect-10", Kind: "park", Status: "completed", WorkerRole: "reviewer", ResumeTo: "review",
			Outcome: &FactoryOutcome{EffectID: "effect-10", Confirmed: true},
		},
	}
	if got := factoryStopCause(i); got != factoryCauseStepFailed {
		t.Fatalf("cause = %q, want %q", got, factoryCauseStepFailed)
	}
}

// TestFactoryStopCauseSplitsCIUnavailable proves the three ci_unavailable facts
// are told apart: a check that cannot pass, a forge being retried, and a forge
// that cannot be reached. They are one decision kind and three different things
// for a person to do, which is the whole reason D2 refines it.
func TestFactoryStopCauseSplitsCIUnavailable(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		want   string
	}{
		{"a blocked check", factoryChecksBlockedReason, factoryCauseChecksBlocked},
		{"an unreadable repository", factoryRepositoryUnreadablePrefix + "forge API returned 404", factoryCauseRepositoryUnreadable},
		{"a retrying forge", factoryTransientReasonPrefix + "forge API returned 502", factoryCauseForgeRetrying},
		{"an unreachable forge", "forge API returned 502", factoryCauseForgeUnreachable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryStopCause(stoppedItem("ci_unavailable", tc.reason)); got != tc.want {
				t.Fatalf("cause = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFactoryStopCauseIsEmptyWithoutADecision proves a running item has no
// cause: an empty cause is how a client tells "it stopped" from "it is doing
// something", so it must never be filled in for an item that holds no decision.
func TestFactoryStopCauseIsEmptyWithoutADecision(t *testing.T) {
	i := loopItem()
	i.State = "implementing"
	if got := factoryStopCause(i); got != "" {
		t.Fatalf("cause = %q, want empty", got)
	}
	// A kind with no refinement is its own cause.
	if got := factoryStopCause(stoppedItem("conflict", "PR revision changed after review")); got != "conflict" {
		t.Fatalf("cause = %q, want the kind itself", got)
	}
}

// TestFactoryBlockedCheckStopReadsAsChecksBlocked pins the writer of the
// ci_unavailable reason to the classifier that words it. advanceFactory raises
// `checks_blocked` for a required check that cannot pass, and the served cause
// must be that: `forge_unreachable` would tell a person to retry a forge that
// is answering, when the thing to fix is the cancelled, skipped or timed-out
// check itself. Before this test the two agreed only by two copies of the same
// sentence, so rewording the writer silently changed the cause.
func TestFactoryBlockedCheckStopReadsAsChecksBlocked(t *testing.T) {
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	required := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}
	i := loopItem()
	i.State = "checking"
	i.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{required}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base"}}
	i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "implementer", Status: "completed"}}
	ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
		{Key: required, SHA: "head", Status: "completed", Conclusion: "cancelled"},
	}}

	next, effect, err := AdvanceFactory(i, FactoryObservation{CI: &ci}, now)
	if err != nil {
		t.Fatal(err)
	}
	if effect != nil {
		t.Fatalf("a blocked check asked for an effect: %+v", effect)
	}
	if next.Decision == nil || next.Decision.Kind != "ci_unavailable" {
		t.Fatalf("decision = %+v, want a ci_unavailable stop", next.Decision)
	}
	if got := factoryStopCause(next); got != factoryCauseChecksBlocked {
		t.Fatalf("a required check that cannot pass read as %q, want %q", got, factoryCauseChecksBlocked)
	}
}

// TestFactoryRetryNeedsRoundsOnlyWhenSpent proves the one-click retry rule
// (D4): rounds are asked for exactly when the allowance is spent, whether that
// is visible from the decision or from the step the item continues into.
func TestFactoryRetryNeedsRoundsOnlyWhenSpent(t *testing.T) {
	spent := stoppedItem("exhausted", "implementation round allowance exhausted")
	if !factoryRetryNeedsRounds(spent, "implement") {
		t.Fatal("an exhausted item must ask for rounds")
	}

	forge := stoppedItem("ci_unavailable", factoryChecksBlockedReason)
	if factoryRetryNeedsRounds(forge, "publish") {
		t.Fatal("a forge stop that continues into publish must not ask for rounds")
	}

	// Three rounds done against an allowance of three: the next round is
	// beyond what the item may run.
	tight := loopItem()
	tight.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 3, At: time.Unix(1, 0)}}
	tight.Rounds = []FactoryRound{{Number: 1}, {Number: 2}, {Number: 3}}
	if next := factoryNextRound(tight, "implement"); next != 4 {
		t.Fatalf("nextRound = %d, want 4", next)
	}
	if !factoryRetryNeedsRounds(tight, "implement") {
		t.Fatal("an implement step beyond the allowance must ask for rounds")
	}

	roomy := tight
	roomy.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: time.Unix(1, 0)}}
	if factoryRetryNeedsRounds(roomy, "implement") {
		t.Fatal("an implement step within the allowance must not ask for rounds")
	}
	// A step other than implement never asks, whatever the allowance.
	if got := factoryNextRound(roomy, "publish"); got != 0 {
		t.Fatalf("nextRound for publish = %d, want 0", got)
	}
}

// TestFactoryControllerRemembersItsLastObservation proves the controller keeps
// the last read the forge answered and the time it was taken (legibility spec
// D1), and that a later failure does not overwrite it: a status served during an
// outage must report what was last true, not the outage.
func TestFactoryControllerRemembersItsLastObservation(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		o.PR.Mergeable = "conflicting"
		return o, nil
	})
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)

	obs, at, ok := x.c.LastObservation(i.ID)
	if !ok {
		t.Fatal("a successful observation was not remembered")
	}
	if obs.PR == nil || obs.PR.Mergeable != "conflicting" {
		t.Fatalf("remembered observation = %+v, want the conflicting pull request", obs.PR)
	}
	if !at.Equal(x.clock.now()) {
		t.Fatalf("observedAt = %s, want the controller's now %s", at, x.clock.now())
	}

	// A transient failure is backed off, so the second pass reads nothing: the
	// remembered observation and its time stand.
	x.f.setScript(failFor(&forgeAPIError{statusCode: 502}))
	x.tick(t)
	kept, keptAt, ok := x.c.LastObservation(i.ID)
	if !ok || kept.PR == nil || kept.PR.Mergeable != "conflicting" {
		t.Fatalf("a failed observation replaced the remembered one: %+v ok=%v", kept.PR, ok)
	}
	if !keptAt.Equal(at) {
		t.Fatalf("a skipped observation moved observedAt from %s to %s", at, keptAt)
	}

	// Past the backoff the read is made again and fails again. It is still not
	// evidence, so the remembered observation stays; ok stays true, because
	// something good was seen before.
	x.clock.advance(factoryWaitingObserveEvery)
	x.tick(t)
	failed, failedAt, ok := x.c.LastObservation(i.ID)
	if !ok {
		t.Fatal("a failed read forgot the last good observation")
	}
	if failed.PR == nil || failed.PR.Mergeable != "conflicting" {
		t.Fatalf("a failed read replaced the observation with %+v", failed.PR)
	}
	// The time travels with the evidence, not with the attempt: the forge was
	// read again and failed, so serving that attempt would date "conflicts with
	// main" to an outage that confirmed nothing.
	if !failedAt.Equal(at) {
		t.Fatalf("a failed read moved observedAt from %s to %s", at, failedAt)
	}
	// The attempt itself did move, which is what the two times are for: backoff
	// and waiting-on-a-person scheduling read it.
	x.c.obsMu.Lock()
	attempted, seen := x.c.obs.observed[i.ID]
	x.c.obsMu.Unlock()
	if !seen || !attempted.After(at) {
		t.Fatalf("the failed read was not recorded as an attempt: %s, want after %s", attempted, at)
	}

	// An item never observed successfully has none, which is how a client tells
	// "nothing is known" from "an empty observation".
	if _, _, ok := x.c.LastObservation("never-observed"); ok {
		t.Fatal("an item that was never read reported an observation")
	}
}
