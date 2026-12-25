package bridge

import (
	"testing"
	"time"
)

func TestOptionalPendingStopsHoldingAfterAnHour(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	passed := FactoryCheck{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed}
	for _, tc := range []struct {
		name string
		at   *time.Time
		want string
	}{
		{"61 minutes", ptrTime(observed.Add(-61 * time.Minute)), "passed"},
		{"59 minutes", ptrTime(observed.Add(-59 * time.Minute)), "waiting"},
		{"no started time", nil, "waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := []FactoryCheck{passed, {
				Key:        FactoryCheckKey{Kind: "commit_status", Name: "close-only"},
				SHA:        "head",
				Status:     "pending",
				StartedAt:  tc.at,
				ObservedAt: observed,
			}}
			ci := FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: observed, Checks: checks}
			if got, _ := EvaluateFactoryCI(ci, expected, false); got != tc.want {
				t.Fatalf("state = %q, want %q", got, tc.want)
			}
		})
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestExpectedPendingAlwaysHolds(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	key := FactoryCheckKey{Kind: "commit_status", Name: "build"}
	ci := FactoryCI{
		HeadSHA:    "head",
		Complete:   true,
		ObservedAt: observed,
		Checks: []FactoryCheck{{
			Key:        key,
			SHA:        "head",
			Status:     "pending",
			StartedAt:  ptrTime(observed.Add(-24 * time.Hour)),
			ObservedAt: observed,
		}},
	}
	if got, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{key}, false); got != "waiting" {
		t.Fatalf("expected pending for a day gave state %q, want waiting", got)
	}
}

func TestOptionalFailureStillCounts(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{
		HeadSHA:    "head",
		Complete:   true,
		ObservedAt: observed,
		Checks: []FactoryCheck{
			{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed},
			{
				Key:        FactoryCheckKey{Kind: "commit_status", Name: "optional"},
				SHA:        "head",
				Status:     "completed",
				Conclusion: "failure",
				StartedAt:  ptrTime(observed.Add(-24 * time.Hour)),
				ObservedAt: observed,
			},
		},
	}
	if got, _ := EvaluateFactoryCI(ci, expected, false); got != "failed" {
		t.Fatalf("old optional failure gave state %q, want failed", got)
	}
}

func TestOptionalPendingHoldsWithNoExpectedChecks(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	ci := FactoryCI{
		HeadSHA:    "head",
		Complete:   true,
		ObservedAt: observed,
		Checks: []FactoryCheck{{
			Key:        FactoryCheckKey{Kind: "commit_status", Name: "optional"},
			SHA:        "head",
			Status:     "pending",
			StartedAt:  ptrTime(observed.Add(-24 * time.Hour)),
			ObservedAt: observed,
		}},
	}
	if got, _ := EvaluateFactoryCI(ci, nil, true); got != "waiting" {
		t.Fatalf("optional pending with no expected checks gave state %q, want waiting", got)
	}
}

func TestOptionalAwaitedCheckKeepsHolding(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{
		HeadSHA:    "head",
		Complete:   true,
		ObservedAt: observed,
		Checks: []FactoryCheck{
			{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed},
			{
				Key:        FactoryCheckKey{Kind: "commit_status", Name: "argos"},
				SHA:        "head",
				Status:     "pending",
				Awaits:     "328 added — waiting for your decision",
				StartedAt:  ptrTime(observed.Add(-24 * time.Hour)),
				ObservedAt: observed,
			},
		},
	}
	if got, _ := EvaluateFactoryCI(ci, expected, false); got != "waiting" {
		t.Fatalf("old optional awaited check gave state %q, want waiting", got)
	}
}
