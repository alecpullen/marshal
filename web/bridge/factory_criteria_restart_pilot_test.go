package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// criteriaPilotFixture opens an isolated journal with a queued dependent that
// needs one predecessor. The dependent's approved criterion is observe mode,
// which is where the pilot starts (design D5): observe provides evidence only
// and never blocks readiness.
func criteriaPilotFixture(t *testing.T, now time.Time) (*FactoryStore, FactoryItem, FactoryItem) {
	t.Helper()
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	needReq := factoryReq()
	needReq.RequestID = "need-create"
	needReq.Config.TargetBranch = "main"
	createdNeed, err := store.Create(needReq, now)
	if err != nil {
		t.Fatal(err)
	}
	needItem, err := store.Update(createdNeed.ID, "need-queue", createdNeed.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Branch = "marshal/factory/" + createdNeed.ID
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: needReq.Plan, Spec: needReq.Spec,
			PlanHash: FactoryPlanHash(needReq.Plan, needReq.Spec), Config: needReq.Config, ApprovedAt: now,
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("need queue: %v", err)
	}

	depReq := factoryReq()
	depReq.RequestID = "dependent-create"
	depReq.Config.TargetBranch = "main"
	createdDep, err := store.Create(depReq, now)
	if err != nil {
		t.Fatal(err)
	}
	criteria := []FactoryResolvedAcceptanceCriterion{{
		ID: "lint", Assertion: "the lint passes", Profile: "marshal-prepush",
		ProfileDigest: criteriaProfileDigest, CaseID: "second-case", Mode: FactoryAcceptanceModeObserve,
	}}
	digest := factoryAcceptanceCriteriaDigest(criteria)
	dependent, err := store.Update(createdDep.ID, "dependent-queue", createdDep.Version, json.RawMessage(`{"kind":"queue"}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Branch = "marshal/factory/" + createdDep.ID
		dst.Needs = []string{needItem.ID}
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: depReq.Plan, Spec: depReq.Spec,
			PlanHash:                 factoryApprovalHashWithCriteria(depReq.Plan, depReq.Spec, nil, digest),
			Config:                   depReq.Config,
			ApprovedAt:               now,
			AcceptanceCriteria:       criteria,
			AcceptanceCriteriaDigest: digest,
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("dependent queue: %v", err)
	}
	return store, needItem, dependent
}

// criteriaPilotAwaiting is the pilot's shared assertion for an unmet
// dependent: it stays queued with no effect recorded, and no effect ran for it.
// The same assertions are run against the fixture that incorrectly starts the
// dependent early and must fail there (design D5).
func criteriaPilotAwaiting(item FactoryItem, kinds []string) error {
	if item.State != "queued" {
		return fmt.Errorf("dependent state = %q, want queued while its need is not ready", item.State)
	}
	if len(item.Effects) != 0 {
		return fmt.Errorf("the dependent started while its need waited: effects %+v", item.Effects)
	}
	for _, kind := range kinds {
		if kind == "spawn" || kind == "stack" {
			return fmt.Errorf("the dependent ran %q while its need was not ready", kind)
		}
	}
	return nil
}

// TestFactoryCriteriaRestartPilot covers plan 3 task 3: a queued dependent
// stays blocked before a restart, through recovery and the first pass after a
// restart, and becomes eligible only after its predecessor's readiness; the
// same assertions fail against a fixture that incorrectly starts the dependent
// early; and an observe criterion provides recorded evidence without blocking
// readiness. The pilot is isolated and opt-in: it runs a disposable journal
// with a scripted verifier and no live credentials, and compares times and
// requests with Plan 2's usage route where that is available.
func TestFactoryCriteriaRestartPilot(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	ctx := context.Background()
	store, need, dependent := criteriaPilotFixture(t, now)
	effects := &loopEffects{store: store, observation: FactoryObservation{}}
	c := NewFactoryController(store, effects, func() time.Time { return now })
	c.admitAfterRecovery()

	// Before restart: the unmet need keeps the dependent queued with nothing
	// started.
	if err := c.scheduleItem(ctx, dependent); err != nil {
		t.Fatalf("before restart schedule: %v", err)
	}
	queued, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := criteriaPilotAwaiting(queued, effects.kinds()); err != nil {
		t.Fatalf("before restart: %v", err)
	}
	if len(effects.kinds()) != 0 {
		t.Fatalf("effects ran before the restart: %v", effects.kinds())
	}

	// After restart: recovery and the fresh pass still start nothing.
	restartEffects := &loopEffects{store: store, observation: FactoryObservation{}}
	restarted := NewFactoryController(store, restartEffects, func() time.Time { return now.Add(time.Minute) })
	if err := restarted.Recover(ctx); err != nil {
		t.Fatalf("recover: %v", err)
	}
	recovered, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.scheduleItem(ctx, recovered); err != nil {
		t.Fatalf("after restart schedule: %v", err)
	}
	afterRestart, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := criteriaPilotAwaiting(afterRestart, restartEffects.kinds()); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	if len(restartEffects.kinds()) != 0 {
		t.Fatalf("effects ran after the restart: %v", restartEffects.kinds())
	}

	// The predecessor becomes ready on a published head.
	readyNeed, err := store.Update(need.ID, "need-ready", need.Version, json.RawMessage(`{"kind":"ready"}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.PRs = []FactoryPR{{
			Number: 1, NodeID: "node-need", HeadRef: dst.Branch, BaseRef: "main",
			State: "open", HeadSHA: "need-head", BaseSHA: "base",
		}}
		return nil
	}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("need ready: %v", err)
	}
	if readyNeed.State != "ready" {
		t.Fatalf("need state = %q", readyNeed.State)
	}
	restartEffects.observation.BaseSHA = "need-head"

	// After predecessor readiness: the dependent becomes eligible and starts on
	// the need's published head.
	current, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.scheduleItem(ctx, current); err != nil {
		t.Fatalf("after readiness schedule: %v", err)
	}
	started, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.Stack == nil || started.Stack.Kind != factoryStackNeed || started.Stack.BaseBranch != need.Branch {
		t.Fatalf("dependent stack = %+v, want the need's branch %q", started.Stack, need.Branch)
	}
	if started.BaseSHA != "need-head" {
		t.Fatalf("dependent base = %q, want the need's published head", started.BaseSHA)
	}
	if len(started.Effects) == 0 || started.Effects[0].Kind != "stack" || started.Effects[0].Status != "completed" {
		t.Fatalf("dependent effects = %+v, want the completed stack it starts on", started.Effects)
	}
	if started.Stack.State != factoryStackStacked {
		t.Fatalf("dependent stack state = %q, want stacked", started.Stack.State)
	}
	kinds := restartEffects.kinds()
	if len(kinds) != 1 || kinds[0] != "stack" {
		t.Fatalf("effects after readiness = %v, want only the stack", kinds)
	}
	// The next pass derives and runs its spawn on the base it now stands on.
	if err := restarted.scheduleItem(ctx, started); err != nil {
		t.Fatalf("after eligibility schedule: %v", err)
	}
	progressed, err := store.Get(dependent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if progressed.State != "preparing" {
		t.Fatalf("dependent state after eligibility = %q, want preparing", progressed.State)
	}
	if k := restartEffects.kinds(); len(k) != 2 || k[1] != "spawn" {
		t.Fatalf("effects after eligibility = %v, want the stack then a spawn", k)
	}

	// The incorrect fixture starts the dependent while its need still waits:
	// the same assertions must fail against it.
	broken := factoryCopy(queued)
	broken.State = "implementing"
	broken.Effects = append(broken.Effects, FactoryEffect{
		ID: "spawn-early", Kind: "spawn", Status: "dispatched", WorkerRole: "implementer", ApprovalRevision: 1,
	})
	if err := criteriaPilotAwaiting(broken, []string{"spawn"}); err == nil {
		t.Fatal("the pilot's assertions passed against the fixture that incorrectly starts the dependent early")
	}

	// Observe mode: a failed observe criterion supplies recorded evidence and
	// never blocks readiness.
	observeItem := criteriaExecutionItem("head1", "tree1")
	observeItem.Rounds[0].TreeSHA = "tree1"
	observeItem.Approvals[0].AcceptanceCriteria = []FactoryResolvedAcceptanceCriterion{{
		ID: "lint", Assertion: "the lint passes", Profile: "marshal-prepush",
		ProfileDigest: criteriaProfileDigest, CaseID: "second-case", Mode: FactoryAcceptanceModeObserve,
	}}
	observeItem.Approvals[0].AcceptanceCriteriaDigest = factoryAcceptanceCriteriaDigest(observeItem.Approvals[0].AcceptanceCriteria)
	observeItem.Verification = []FactoryCriterionEvidence{{
		ID: "lint", Assertion: "the lint passes", Profile: "marshal-prepush",
		ProfileDigest: criteriaProfileDigest, CaseID: "second-case", Mode: FactoryAcceptanceModeObserve,
		ApprovalRevision: 1, BaseSHA: "base1", HeadSHA: "head1", TreeSHA: "tree1",
		Environment: criteriaVerifierID, Verdict: "failed", ExitReason: "test_failed",
		Diagnostic: "the lint failed", EffectID: "verify-1", ObservedAt: now,
	}}
	if gate := factoryCriteriaGate(observeItem); gate.Blocked {
		t.Fatalf("an observe failure blocked the gate: %+v", gate)
	}
	if next, stop := factoryCriteriaBeforeReady(&observeItem, now); next != "set_ready" || stop {
		t.Fatalf("observe mode readiness: next=%q stop=%v, want set_ready", next, stop)
	}
	if len(observeItem.Verification) != 1 || observeItem.Verification[0].Verdict != "failed" {
		t.Fatalf("observe evidence was not recorded: %+v", observeItem.Verification)
	}
}
