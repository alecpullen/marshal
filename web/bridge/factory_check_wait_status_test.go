package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func optionalCheckingItem(t *testing.T, s *FactoryStore, request string, checks []FactoryCheck, started time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	req.Config.ExpectedChecks = []FactoryCheckKey{conflictCheck}
	req.Config.NoRequiredCIAcknowledged = false
	created, err := s.Create(req, nowForChecks(t))
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.ApprovedAt = started.Add(-time.Hour)
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec),
			Config: req.Config, ApprovedAt: started.Add(-time.Hour),
		}}
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base",
			CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: checks, ObservedAt: started},
		}}
		return nil
	}, started)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func nowForChecks(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
}

func TestRunningCheckIsAWaitOnChecks(t *testing.T) {
	now := nowForChecks(t)
	s := openCheckStore(t)
	started := now.Add(-5 * time.Minute)
	item := optionalCheckingItem(t, s, "running-check", []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "pending", StartedAt: &started, ObservedAt: now},
	}, started)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}
	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want checks", st.WaitingOn)
	}
	if st.WaitingReason != "" {
		t.Fatalf("waitingReason = %q, want none while a required check is running", st.WaitingReason)
	}
	if strings.Contains(st.WaitingReason, "about to derive") {
		t.Fatalf("a running check was reported as the scheduler about to derive a step: %q", st.WaitingReason)
	}
}

func TestStatusNamesTheOptionalCheck(t *testing.T) {
	now := nowForChecks(t)
	s := openCheckStore(t)
	started := now.Add(-5 * time.Minute)
	optional := FactoryCheck{
		Key: closeOnlyKey, SHA: "head", Status: "pending",
		URL: "https://forge.example/owner/repo/actions/runs/12/jobs/34", StartedAt: &started, ObservedAt: now,
	}
	item := optionalCheckingItem(t, s, "optional-check", []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: now},
		optional,
	}, started)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}
	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want checks", st.WaitingOn)
	}
	if st.OptionalCheck == nil {
		t.Fatalf("status names no optional check: %+v", st)
	}
	if st.OptionalCheck.Key != closeOnlyKey || st.OptionalCheck.URL != optional.URL {
		t.Fatalf("optionalCheck = %+v, want the check's key and URL", st.OptionalCheck)
	}
	wantUntil := started.Add(factoryOptionalPendingLimit)
	if st.OptionalCheck.Until == nil || !st.OptionalCheck.Until.Equal(wantUntil) {
		t.Fatalf("until = %v, want %v", st.OptionalCheck.Until, wantUntil)
	}
}

func TestStatusNamesNoOptionalCheckWhileAnotherRuns(t *testing.T) {
	now := nowForChecks(t)
	s := openCheckStore(t)
	started := now.Add(-5 * time.Minute)
	item := optionalCheckingItem(t, s, "optional-check-running", []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "pending", StartedAt: &started, ObservedAt: now},
		{Key: closeOnlyKey, SHA: "head", Status: "pending", StartedAt: &started, ObservedAt: now},
	}, started)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}
	st, ok := api.Statuses(context.Background()).Statuses[item.ID]
	if !ok {
		t.Fatal("no status for the item")
	}
	if st.WaitingOn != contract.FactoryWaitingChecks {
		t.Fatalf("waitingOn = %q, want checks", st.WaitingOn)
	}
	if st.OptionalCheck != nil {
		t.Fatalf("optionalCheck = %+v, want nil while another check runs", st.OptionalCheck)
	}
}

func TestUnchangedReadingIsNotSaved(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	item := answeredCheckingItem(t, s, now)
	startVersion := item.Version
	pr := item.PRs[0]
	baseCI := item.Rounds[0].CI
	fx := &loopEffects{store: s}
	clock := now
	c := NewFactoryController(s, fx, func() time.Time { return clock })
	c.admitAfterRecovery()
	read := func(at time.Time) FactoryObservation {
		ci := *baseCI
		ci.ObservedAt = at
		ci.Checks = append([]FactoryCheck(nil), baseCI.Checks...)
		for n := range ci.Checks {
			ci.Checks[n].ObservedAt = at
		}
		return FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
			HeadSHA: "head", RemoteHead: "head", BaseSHA: "base", PR: &pr, CI: &ci, ObservedAt: at,
		}
	}
	// One pass settles the item's own bookkeeping (the delivery PR link),
	// leaving the version it holds while its checks are unchanged.
	fx.observation = read(now)
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	startVersion = currentItem(t, s, item.ID).Version
	for pass := 0; pass < 3; pass++ {
		clock = now.Add(time.Duration(pass+1) * 30 * time.Second)
		fx.observation = read(clock)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	saved := currentItem(t, s, item.ID)
	if saved.Version != startVersion {
		t.Fatalf("version moved from %d to %d over unchanged readings", startVersion, saved.Version)
	}
}

func TestIdleIsSavedOnce(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	started := now.Add(-20 * time.Minute)
	optional := FactoryCheck{
		Key: closeOnlyKey, SHA: "head", Status: "pending",
		URL: "https://forge.example/owner/repo/actions/runs/12/jobs/34", StartedAt: &started, ObservedAt: now,
	}
	build := FactoryCheck{
		Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success",
		URL: "https://forge.example/owner/repo/actions/runs/12/jobs/33", ObservedAt: now,
	}
	item := answeredCheckingItem(t, s, now)
	item, err := s.Update(item.ID, "idle-saved-once-ci", item.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.Rounds[0].CI = &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: now, Checks: []FactoryCheck{build, optional}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	item = currentItem(t, s, item.ID)
	pr := item.PRs[0]
	fx := &loopEffects{store: s}
	clock := now
	c := NewFactoryController(s, fx, func() time.Time { return clock })
	c.admitAfterRecovery()
	read := func(at time.Time, idle bool) FactoryObservation {
		ci := FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: at, Checks: []FactoryCheck{build, optional}}
		ci.Checks[1].Idle = idle
		ci.Checks[0].ObservedAt = at
		ci.Checks[1].ObservedAt = at
		return FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
			HeadSHA: "head", RemoteHead: "head", BaseSHA: "base", PR: &pr, CI: &ci, ObservedAt: at,
		}
	}
	// Settle the item's bookkeeping first with the check not yet idle.
	fx.observation = read(now, false)
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	settled := currentItem(t, s, item.ID).Version
	clock = now.Add(30 * time.Second)
	fx.observation = read(clock, true)
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	idleVersion := currentItem(t, s, item.ID).Version
	if idleVersion == settled {
		t.Fatal("the idle reading was not saved")
	}
	for pass := 2; pass < 4; pass++ {
		clock = now.Add(time.Duration(pass) * 30 * time.Second)
		fx.observation = read(clock, true)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	saved := currentItem(t, s, item.ID)
	if saved.Version != idleVersion {
		t.Fatalf("version moved from %d to %d over repeated idle readings", idleVersion, saved.Version)
	}
}
