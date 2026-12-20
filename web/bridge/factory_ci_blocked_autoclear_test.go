package bridge

import (
	"testing"
	"time"
)

// ciBlockedAutoClearCheck is the required check the blocked decision names.
var ciBlockedAutoClearCheck = FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}

// ciBlockedAutoClearItem is an item stopped on the blocked-checks decision
// for the head of its only round, its implementer parked.
func ciBlockedAutoClearItem(t *testing.T, s *FactoryStore) FactoryItem {
	t.Helper()
	return resilienceItem(t, s, "plan", func(dst *FactoryItem) {
		dst.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{ciBlockedAutoClearCheck}
		dst.Approvals[0].Config.NoRequiredCIAcknowledged = false
		factoryDecision(dst, "ci_unavailable", factoryChecksBlockedReason, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))
	})
}

// ciBlockedAutoClearObservation is an observation of the item's round head
// carrying one check whose head, status and conclusion the caller names.
func ciBlockedAutoClearObservation(i FactoryItem, head, status, conclusion string) FactoryObservation {
	p := i.PRs[len(i.PRs)-1]
	return FactoryObservation{
		PR: &p,
		CI: &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{
			Key: ciBlockedAutoClearCheck, SHA: head, Status: status, Conclusion: conclusion,
		}}},
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
	}
}

func assertCIBlockedAutoCleared(t *testing.T, got FactoryItem) {
	t.Helper()
	if got.Decision != nil {
		t.Fatalf("the blocked-checks decision did not clear: %+v", got.Decision)
	}
	if !itemHasEvent(got, "ci_unavailable_cleared") {
		t.Fatalf("clearing left no ci_unavailable_cleared event: %+v", got.History)
	}
	if !itemHasEvent(got, factoryEventChecksStarted) {
		t.Fatalf("clearing left no checks_started event: %+v", got.History)
	}
	if got.State == "needs_input" {
		t.Fatalf("the item stayed stopped after the block cleared (state=%s)", got.State)
	}
	if len(got.Grants) != 1 {
		t.Fatalf("clearing granted rounds: %+v", got.Grants)
	}
}

func TestCIBlockedAutoClearsWhenChecksWaiting(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		return ciBlockedAutoClearObservation(it, "head", "in_progress", ""), nil
	})
	i := ciBlockedAutoClearItem(t, x.s)
	x.tick(t)
	got := x.item(t, i.ID)
	assertCIBlockedAutoCleared(t, got)
}

func TestCIBlockedAutoClearsWhenChecksPassed(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		return ciBlockedAutoClearObservation(it, "head", "completed", "success"), nil
	})
	i := ciBlockedAutoClearItem(t, x.s)
	x.tick(t)
	got := x.item(t, i.ID)
	assertCIBlockedAutoCleared(t, got)
}

func TestCIBlockedAutoClearsWhenChecksFailed(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		return ciBlockedAutoClearObservation(it, "head", "completed", "failure"), nil
	})
	i := ciBlockedAutoClearItem(t, x.s)
	x.tick(t)
	got := x.item(t, i.ID)
	assertCIBlockedAutoCleared(t, got)
}

func TestCIBlockedStaysWhenStillBlockedOrStaleHead(t *testing.T) {
	cases := []struct {
		name  string
		build func(i FactoryItem) FactoryObservation
	}{
		{"still blocked", func(i FactoryItem) FactoryObservation {
			return ciBlockedAutoClearObservation(i, "head", "completed", "cancelled")
		}},
		{"required check skipped", func(i FactoryItem) FactoryObservation {
			return ciBlockedAutoClearObservation(i, "head", "completed", "skipped")
		}},
		{"stale head", func(i FactoryItem) FactoryObservation {
			return ciBlockedAutoClearObservation(i, "older-head", "completed", "success")
		}},
		{"no CI evidence", func(i FactoryItem) FactoryObservation {
			obs := ciBlockedAutoClearObservation(i, "head", "completed", "success")
			obs.CI = nil
			return obs
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
				return tc.build(it), nil
			})
			i := ciBlockedAutoClearItem(t, x.s)
			x.tick(t)
			got := x.item(t, i.ID)
			if got.Decision == nil || got.Decision.ID != i.Decision.ID ||
				got.Decision.Kind != "ci_unavailable" || got.Decision.Reason != factoryChecksBlockedReason {
				t.Fatalf("the blocked-checks decision was replaced or cleared: %+v", got.Decision)
			}
			if got.State != "needs_input" {
				t.Fatalf("state = %s, want needs_input", got.State)
			}
			if itemHasEvent(got, "ci_unavailable_cleared") {
				t.Fatalf("the item journaled ci_unavailable_cleared: %+v", got.History)
			}
			if itemHasEvent(got, factoryEventChecksStarted) {
				t.Fatalf("the item journaled checks_started: %+v", got.History)
			}
		})
	}
}
