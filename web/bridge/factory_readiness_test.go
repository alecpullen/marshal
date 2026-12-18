package bridge

import (
	"testing"
)

// readinessRevokedDriver drives a ready item whose readiness evidence changed to
// the completed set_draft and its readiness_revoked decision, and returns the item
// after the person retried that decision. observation builds the read that derives
// the draft.
func readinessRevokedDriver(t *testing.T, observation func(*repairDriver) FactoryObservation) *repairDriver {
	t.Helper()
	d := adoptReadyDriver(t)
	d.i.State = "ready"
	d.i.PRs[0].Draft = false

	obs := observation(d)
	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the ready item raised %+v before its draft completed", got.Decision)
	}
	if e == nil || e.Kind != "set_draft" {
		t.Fatalf("effect = %+v, want the draft the changed evidence derives", e)
	}
	if !factoryDraftForReadyEvidence(got, e.ID) {
		t.Fatalf("history %+v, want the draft marked as the changed evidence's", got.History)
	}

	draft := *obs.PR
	draft.Draft = true
	done, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, PR: &draft}, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if done.Decision == nil || done.Decision.Kind != "readiness_revoked" {
		t.Fatalf("decision = %+v, want readiness_revoked", done.Decision)
	}

	d.i = done
	if err := factoryApplyCommand(&d.i, FactoryCommand{
		RequestID: "retry-1", Kind: "retry", DecisionID: d.i.Decision.ID, AdditionalRounds: 1, Reason: "retry",
	}, d.now); err != nil {
		t.Fatal(err)
	}
	if d.i.Decision != nil {
		t.Fatalf("retry left decision %+v", d.i.Decision)
	}
	return d
}

// TestFactoryRetryOfReadinessRevokedDerivesTheStep is factory-polish R1: the
// ready pull request returned to draft because its checks were not passed on its
// head raised `readiness_revoked`, and the person retried that decision. The
// round's CI is read again and the step the evidence now supports is derived
// (`set_ready` here), rather than a decisionless `needs_input` no action admits.
func TestFactoryRetryOfReadinessRevokedDerivesTheStep(t *testing.T) {
	d := readinessRevokedDriver(t, func(d *repairDriver) FactoryObservation {
		obs := d.observe("clean", "base", "")
		obs.CI = failedCI(d.pushed)
		return obs
	})
	obs := d.observe("clean", "base", "")
	obs.CI = passedCI(d.pushed)

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the retried item raised %+v, want the step its evidence supports", got.Decision)
	}
	if got.State == "needs_input" {
		t.Fatalf("the retried item fell to needs_input with decision %+v", got.Decision)
	}
	if e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect = %+v state %q, want set_ready on the passed and reviewed head", e, got.State)
	}
}

// TestFactoryRetryOfReadinessRevokedWithoutEvidenceWaits is the sibling R1 case:
// the retried decision has no checks to read yet, so the item waits in checking
// and derives no effect — never a decisionless `needs_input`.
func TestFactoryRetryOfReadinessRevokedWithoutEvidenceWaits(t *testing.T) {
	d := readinessRevokedDriver(t, func(d *repairDriver) FactoryObservation {
		obs := d.observe("clean", "base", "")
		obs.CI = nil
		return obs
	})
	// The round carries no CI evidence of its own, and the observation has none
	// either: the item waits for the round's checks instead of stopping.
	d.i.Rounds[0].CI = nil
	obs := d.observe("clean", "base", "")
	obs.CI = nil

	got, e, err := AdvanceFactory(d.i, obs, d.now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("waiting for the round's checks raised %+v", got.Decision)
	}
	if got.State != "checking" {
		t.Fatalf("state = %q, want checking while the round's checks are unread", got.State)
	}
	if e != nil {
		t.Fatalf("effect = %+v, want none while the round's checks are unread", e)
	}
}
