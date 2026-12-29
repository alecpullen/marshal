package bridge

import (
	"context"
	"testing"
	"time"
)

// cancelledCheckObservation is a cancelled check on the race item's head
// beside the other two checks passing, with the forge offering re-runs.
func cancelledCheckObservation(i FactoryItem, at time.Time, conclusion string) FactoryObservation {
	return raceObservation(i, at,
		raceCheck(raceGoKey, "1", "completed", "success"),
		raceCheck(raceAppKey, "2", "completed", conclusion),
		raceCheck(raceRemoteKey, "3", "completed", "success"))
}

// TestACancelledCheckIsRunAgain proves a check the forge ended before it gave
// a result is re-run once instead of stopping the item for a person.
func TestACancelledCheckIsRunAgain(t *testing.T) {
	for _, conclusion := range []string{"cancelled", "timed_out", "startup_failure"} {
		t.Run(conclusion, func(t *testing.T) {
			i, published := raceItem(t, 1800, nil)
			now := published.Add(3 * time.Minute)
			obs := cancelledCheckObservation(i, now, conclusion)

			got, e, err := AdvanceFactory(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("a %s check raised a decision: %+v", conclusion, got.Decision)
			}
			if e == nil || e.Kind != "rerun" {
				t.Fatalf("a %s check derived %+v, want the check re-run", conclusion, e)
			}
		})
	}
}

// TestACancelledCheckIsRunAgainAfterTheReview proves the same on the round's
// head once the reviewer has parked, whether the review was clean or sent the
// item back.
func TestACancelledCheckIsRunAgainAfterTheReview(t *testing.T) {
	for _, tc := range []struct {
		name    string
		finding bool
	}{{"clean review", false}, {"findings", true}} {
		t.Run(tc.name, func(t *testing.T) {
			i, published := raceItem(t, 1800, nil)
			if tc.finding {
				i.Rounds[0].Review.Findings = []ReviewFinding{{Title: "rename it", Severity: "should-fix"}}
			}
			now := published.Add(3 * time.Minute)
			obs := cancelledCheckObservation(i, now, "cancelled")

			got, e, err := AdvanceFactory(i, obs, now)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("%s: a cancelled check raised a decision: %+v", tc.name, got.Decision)
			}
			if e == nil || e.Kind != "rerun" {
				t.Fatalf("%s: a cancelled check derived %+v, want the check re-run", tc.name, e)
			}
		})
	}
}

// TestACheckCancelledTwiceAsksAPerson proves the second cancelled result on the
// head stops the item for a person rather than re-running forever.
func TestACheckCancelledTwiceAsksAPerson(t *testing.T) {
	requested := time.Date(2026, 12, 3, 13, 56, 0, 0, time.UTC)
	i, published := raceItem(t, 1800, &requested)
	now := published.Add(3 * time.Minute)
	obs := cancelledCheckObservation(i, now, "cancelled")
	completed := now
	for n := range obs.CI.Checks {
		if obs.CI.Checks[n].Key == raceAppKey {
			obs.CI.Checks[n].CompletedAt = &completed
		}
	}

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("a second cancellation derived effect %+v, want none", e)
	}
	if got.Decision == nil || got.Decision.Kind != "ci_unavailable" || got.Decision.Reason != factoryChecksBlockedReason {
		t.Fatalf("a check cancelled twice: decision=%+v, want ci_unavailable", got.Decision)
	}
}

// TestACancelledCheckWaitsForItsRun proves the re-run waits while another job
// of the run is still in flight.
func TestACancelledCheckWaitsForItsRun(t *testing.T) {
	i, published := raceItem(t, 1800, nil)
	now := published.Add(3 * time.Minute)
	obs := raceObservation(i, now,
		raceCheck(raceGoKey, "1", "in_progress", ""),
		raceCheck(raceAppKey, "2", "completed", "cancelled"),
		raceCheck(raceRemoteKey, "3", "completed", "success"))

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision != nil || got.State != "checking" {
		t.Fatalf("a cancelled check while its run runs: effect=%+v decision=%+v state=%s, want the item waiting in checking", e, got.Decision, got.State)
	}
}

// TestACheckWaitingForApprovalIsNotRunAgain proves a check waiting for a
// person's approval stops the item, alone and beside a cancelled check.
func TestACheckWaitingForApprovalIsNotRunAgain(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		i, published := raceItem(t, 1800, nil)
		now := published.Add(3 * time.Minute)
		obs := cancelledCheckObservation(i, now, "action_required")
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("action_required derived effect %+v, want none", e)
		}
		if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
			t.Fatalf("action_required: decision=%+v, want ci_unavailable", got.Decision)
		}
	})
	t.Run("beside cancelled", func(t *testing.T) {
		i, published := raceItem(t, 1800, nil)
		now := published.Add(3 * time.Minute)
		obs := raceObservation(i, now,
			raceCheck(raceGoKey, "1", "completed", "cancelled"),
			raceCheck(raceAppKey, "2", "completed", "action_required"),
			raceCheck(raceRemoteKey, "3", "completed", "success"))
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil {
			t.Fatal(err)
		}
		if e != nil {
			t.Fatalf("action_required beside a cancelled check derived effect %+v, want none", e)
		}
		if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
			t.Fatalf("action_required beside a cancelled check: decision=%+v, want ci_unavailable", got.Decision)
		}
	})
}

// TestACancelledCheckOnAForgeWithNoRerun proves a forge that offers no re-run
// stops the item as it does today.
func TestACancelledCheckOnAForgeWithNoRerun(t *testing.T) {
	i, published := raceItem(t, 1800, nil)
	now := published.Add(3 * time.Minute)
	obs := cancelledCheckObservation(i, now, "cancelled")
	obs.CheckReRunnable = false

	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e != nil {
		t.Fatalf("a forge with no re-run derived effect %+v, want none", e)
	}
	if got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
		t.Fatalf("a forge with no re-run: decision=%+v, want ci_unavailable", got.Decision)
	}
}

// TestTheRerunAsksForCancelledChecks proves the re-run effect asks the forge
// once for a run holding a failed and a cancelled job, and records both.
func TestTheRerunAsksForCancelledChecks(t *testing.T) {
	f := &rerunForge{factoryForgeCore: &factoryForgeCore{}}
	effects := &factoryEffects{openForge: openForgeWith(f, f)}
	item := loopItem()
	item.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
		CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			raceCheck(raceGoKey, "1", "completed", "failure"),
			raceCheck(raceAppKey, "2", "completed", "cancelled"),
		}},
	}}
	e := FactoryEffect{ID: "rerun-1", Kind: "rerun", Status: "dispatched", ExpectedHead: "head"}
	out, err := effects.Execute(context.Background(), item, e)
	if err != nil {
		t.Fatalf("re-run the failed and cancelled checks: %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("the run was asked %d times, want once: %+v", len(f.calls), f.calls)
	}
	if len(out.Reruns) != 2 {
		t.Fatalf("re-run outcome = %+v, want both checks recorded", out.Reruns)
	}
	keys := map[FactoryCheckKey]bool{}
	for _, rr := range out.Reruns {
		keys[rr.Key] = true
	}
	if !keys[raceGoKey] || !keys[raceAppKey] {
		t.Fatalf("re-run outcome = %+v, want both the failed and the cancelled check", out.Reruns)
	}
}
