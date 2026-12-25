package bridge

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCheckIdleNeedsItsRunFinished(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	runURL := func(n int) string {
		return "https://forge.example/owner/repo/actions/runs/77/jobs/" + strconv.Itoa(n)
	}
	buildKey := FactoryCheckKey{Kind: "commit_status", Name: "build"}
	targetKey := FactoryCheckKey{Kind: "commit_status", Name: "Delete preview Worker"}
	started := observed.Add(-11 * time.Minute)
	build := FactoryCheck{Key: buildKey, SHA: "head", Status: "completed", Conclusion: "success", URL: runURL(1), ObservedAt: observed}
	target := FactoryCheck{Key: targetKey, SHA: "head", Status: "pending", URL: runURL(2), StartedAt: &started, ObservedAt: observed}

	for _, tc := range []struct {
		name   string
		ci     FactoryCI
		target FactoryCheck
		want   bool
	}{
		{
			name:   "idle",
			ci:     FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{build, target}, ObservedAt: observed},
			target: target,
			want:   true,
		},
		{
			name: "a sibling still running",
			ci: FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{
				{Key: buildKey, SHA: "head", Status: "pending", URL: runURL(1), StartedAt: &started, ObservedAt: observed},
				target,
			}, ObservedAt: observed},
			target: target,
		},
		{
			name: "nine minutes",
			ci:   FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{build, target}, ObservedAt: observed},
			target: func() FactoryCheck {
				t := target
				at := observed.Add(-9 * time.Minute)
				t.StartedAt = &at
				return t
			}(),
		},
		{
			name: "no StartedAt",
			ci:   FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{build, target}, ObservedAt: observed},
			target: func() FactoryCheck {
				t := target
				t.StartedAt = nil
				return t
			}(),
		},
		{
			name: "no run in the URL",
			ci:   FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{build, target}, ObservedAt: observed},
			target: func() FactoryCheck {
				t := target
				t.URL = "https://forge.example/owner/repo/status/1"
				return t
			}(),
		},
		{
			name:   "no sibling",
			ci:     FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{target}, ObservedAt: observed},
			target: target,
		},
		{
			name: "a person awaited",
			ci:   FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{build, target}, ObservedAt: observed},
			target: func() FactoryCheck {
				t := target
				t.Awaits = "328 added — waiting for your decision"
				return t
			}(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryCheckIdle(tc.ci, tc.target); got != tc.want {
				t.Fatalf("factoryCheckIdle = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMarkChecksPrefersThePersonsChoice(t *testing.T) {
	key := FactoryCheckKey{Kind: "commit_status", Name: "Delete preview Worker"}
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{{
		Key: key, SHA: "head", Status: "pending",
	}}}
	factoryMarkChecks(&ci, expected, []FactoryCheckKey{key}, func(FactoryCheckKey) bool { return true })
	if got := ci.Checks[0].NotWaited; got != FactoryNotWaitedChosen {
		t.Fatalf("NotWaited = %q, want chosen", got)
	}
}

func TestMarkChecksLearnsNothingWithoutExpectedChecks(t *testing.T) {
	key := FactoryCheckKey{Kind: "commit_status", Name: "Delete preview Worker"}
	ci := FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{{
		Key: key, SHA: "head", Status: "pending",
	}}}
	asked := false
	factoryMarkChecks(&ci, nil, nil, func(FactoryCheckKey) bool { asked = true; return true })
	if ci.Checks[0].NotWaited != "" {
		t.Fatalf("NotWaited = %q, want empty without expected checks", ci.Checks[0].NotWaited)
	}
	if asked {
		t.Fatal("never was asked without expected checks")
	}
}

func TestNotWaitedCheckDoesNotHold(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{
		HeadSHA: "head", Complete: true, ObservedAt: observed,
		Checks: []FactoryCheck{
			{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed},
			{Key: FactoryCheckKey{Kind: "commit_status", Name: "close-only"}, SHA: "head", Status: "pending", NotWaited: FactoryNotWaitedLearned, ObservedAt: observed},
		},
	}
	if got, _ := EvaluateFactoryCI(ci, expected, false); got != "passed" {
		t.Fatalf("state = %q, want passed", got)
	}
}

func TestExpectedCheckHoldsEvenWhenNotWaited(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	key := FactoryCheckKey{Kind: "commit_status", Name: "build"}
	ci := FactoryCI{
		HeadSHA: "head", Complete: true, ObservedAt: observed,
		Checks: []FactoryCheck{{Key: key, SHA: "head", Status: "pending", NotWaited: FactoryNotWaitedChosen, ObservedAt: observed}},
	}
	if got, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{key}, false); got != "waiting" {
		t.Fatalf("state = %q, want waiting", got)
	}
}

func TestNotWaitedCheckThatFailedIsAFailure(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{
		HeadSHA: "head", Complete: true, ObservedAt: observed,
		Checks: []FactoryCheck{
			{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed},
			{Key: FactoryCheckKey{Kind: "commit_status", Name: "close-only"}, SHA: "head", Status: "completed", Conclusion: "failure", NotWaited: FactoryNotWaitedChosen, ObservedAt: observed},
		},
	}
	if got, _ := EvaluateFactoryCI(ci, expected, false); got != "failed" {
		t.Fatalf("state = %q, want failed", got)
	}
}

func TestNotWaitedCheckThatAwaitsAPersonHolds(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	expected := []FactoryCheckKey{{Kind: "commit_status", Name: "build"}}
	ci := FactoryCI{
		HeadSHA: "head", Complete: true, ObservedAt: observed,
		Checks: []FactoryCheck{
			{Key: expected[0], SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: observed},
			{Key: FactoryCheckKey{Kind: "commit_status", Name: "argos"}, SHA: "head", Status: "pending", Awaits: "328 added — waiting for your decision", NotWaited: FactoryNotWaitedChosen, ObservedAt: observed},
		},
	}
	if got, _ := EvaluateFactoryCI(ci, expected, false); got != "waiting" {
		t.Fatalf("state = %q, want waiting", got)
	}
}

func TestDefaultsRefuseABadCheckNotWaited(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    *FactoryDefaults
		want string
	}{
		{
			name: "bad identity",
			d:    &FactoryDefaults{ChecksNotWaited: []FactoryCheckKey{{Kind: "check_run", AppID: 0, Name: "build"}}},
			want: "checksNotWaited",
		},
		{
			name: "too many",
			d:    &FactoryDefaults{ChecksNotWaited: make([]FactoryCheckKey, 51)},
			want: "checksNotWaited",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryValidateDefaults(tc.d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want message containing %q", err, tc.want)
			}
		})
	}
	ok := &FactoryDefaults{ChecksNotWaited: []FactoryCheckKey{{Kind: "commit_status", Name: "Delete preview Worker"}}}
	if err := factoryValidateDefaults(ok); err != nil {
		t.Fatalf("valid checksNotWaited refused: %v", err)
	}
}
