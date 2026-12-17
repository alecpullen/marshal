package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// criteriaReadyItem builds a ready derivation fixture whose approved criteria
// name one required case, with the given verification evidence recorded on the
// round's head (head/tree).
func criteriaReadyItem(now time.Time, evidence ...FactoryCriterionEvidence) (FactoryItem, FactoryObservation) {
	i, obs := reviewedItemOnAdvancedBase()
	i.Rounds[0].TreeSHA = "tree"
	criteria := []FactoryResolvedAcceptanceCriterion{
		{ID: "build", Assertion: "the build passes its build check", Profile: "marshal-prepush", ProfileDigest: criteriaProfileDigest, CaseID: "prepublish-case", Mode: FactoryAcceptanceModeRequired},
	}
	i.Approvals[0].AcceptanceCriteria = criteria
	i.Approvals[0].AcceptanceCriteriaDigest = factoryAcceptanceCriteriaDigest(criteria)
	i.Verification = evidence
	return i, obs
}

// criteriaReadyEvidence is one criterion evidence record for the ready fixture's
// candidate at approval revision 1.
func criteriaReadyEvidence(id string, now time.Time, verdict, exitReason string) FactoryCriterionEvidence {
	mode := FactoryAcceptanceModeRequired
	caseID := "prepublish-case"
	if id == "lint" {
		mode, caseID = FactoryAcceptanceModeObserve, "second-case"
	}
	return FactoryCriterionEvidence{
		ID: id, Assertion: "the build passes its " + id + " check", Profile: "marshal-prepush",
		ProfileDigest: criteriaProfileDigest, CaseID: caseID, Mode: mode,
		ApprovalRevision: 1, BaseSHA: "seed-tip", HeadSHA: "head", TreeSHA: "tree",
		Environment: criteriaVerifierID, Verdict: verdict, ExitReason: exitReason,
		DurationMillis: 20, EffectID: "verify-1", ObservedAt: now,
	}
}

// TestFactoryCriteriaGate covers plan 2 task 3: passing CI plus a required
// failure blocks readiness with expected behaviour, actual outcome and next
// actions; a stale pass after a restack needs fresh evidence; an observe
// failure never blocks; an explicit approved revision or retry evaluates
// again; a manual merge is observed separately from the gate; and every normal
// readiness, dispatch and authorized merge entry point consults the one gate.
func TestFactoryCriteriaGate(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("passing CI plus a required failure blocks readiness", func(t *testing.T) {
		i, obs := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "failed", "test_failed"))
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e != nil {
			t.Fatalf("derived %+v err=%v, want no step", e, err)
		}
		if got.Decision == nil || got.Decision.Kind != "verification_failed" || got.State != "needs_input" {
			t.Fatalf("state=%s decision=%+v", got.State, got.Decision)
		}
		reason := got.Decision.Reason
		for _, want := range []string{"expected passed", "actual failed (test_failed)", "retry verification", "revise the criteria through approval"} {
			if !strings.Contains(reason, want) {
				t.Fatalf("decision reason %q is missing %q", reason, want)
			}
		}
		if gate := factoryCriteriaGate(i); !gate.Blocked || len(gate.Failed) != 1 || gate.Failed[0] != "build" {
			t.Fatalf("gate = %+v, want the required build failed", gate)
		}
	})

	t.Run("a stale pass after a restack needs fresh evidence", func(t *testing.T) {
		i, obs := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "passed", "passed"))
		if next, stop := factoryCriteriaBeforeReady(&i, now); next != "set_ready" || stop {
			t.Fatalf("exact pass: next=%q stop=%v", next, stop)
		}
		// The restack moved the head the round stands on; the old pass is
		// stale history and never counts for the new candidate.
		restacked := factoryCopy(i)
		restacked.Rounds[0].HeadSHA, restacked.Rounds[0].TreeSHA = "head-2", "tree-2"
		restacked.PRs[0].HeadSHA = "head-2"
		// The restack carried the review of the older head across.
		restacked.Rounds[0].CarriedReviewFrom = "head"
		if gate := factoryCriteriaGate(restacked); !gate.Blocked || len(gate.Pending) != 1 || gate.Pending[0] != "build" {
			t.Fatalf("restacked gate = %+v, want the required build pending", gate)
		}
		next, stop := factoryCriteriaBeforeReady(&restacked, now.Add(time.Minute))
		if next != "verify_criteria" || stop {
			t.Fatalf("restacked derivation: next=%q stop=%v, want fresh verification", next, stop)
		}
		// The derivation entry point derives the fresh verification effect and
		// keeps the old pass as historical evidence.
		obs.PR = &FactoryPR{Number: 310, NodeID: "node", HeadRef: restacked.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head-2", BaseSHA: "main-tip"}
		obs.RemoteHead = "head-2"
		obs.CI = &FactoryCI{HeadSHA: "head-2", Complete: true}
		derived, e, err := AdvanceFactory(restacked, obs, now.Add(time.Minute))
		if err != nil || e == nil || e.Kind != "verify_criteria" {
			t.Fatalf("derived %+v err=%v, want verify_criteria (state=%s decision=%+v reviewed=%v ci=%q)", e, err,
				derived.State, derived.Decision, factoryRoundReviewed(restacked, restacked.Rounds[0]),
				factoryRoundCIState(restacked, restacked.Rounds[0]))
		}
		if derived.Decision != nil || len(derived.Verification) == 0 || derived.Verification[0].HeadSHA != "head" {
			t.Fatalf("derivation lost history or raised a decision: decision=%+v evidence=%+v", derived.Decision, derived.Verification)
		}
	})

	t.Run("an observe failure never blocks readiness", func(t *testing.T) {
		i, obs := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "passed", "passed"), criteriaReadyEvidence("lint", now, "failed", "test_failed"))
		if gate := factoryCriteriaGate(i); gate.Blocked {
			t.Fatalf("an observe failure blocked the gate: %+v", gate)
		}
		got, e, err := AdvanceFactory(i, obs, now)
		if err != nil || e == nil || e.Kind != "set_ready" {
			t.Fatalf("derived %+v err=%v, want set_ready", e, err)
		}
		if got.Decision != nil {
			t.Fatalf("an observe failure raised a decision: %+v", got.Decision)
		}
	})

	t.Run("an explicit approved revision or retry evaluates again", func(t *testing.T) {
		// A retry of the verification decision clears the decision through the
		// existing retry seam and journals the request, so the old evidence is
		// stale and the criteria run afresh.
		i, _ := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "failed", "test_failed"))
		i.State = "needs_input"
		i.Decision = &FactoryDecision{ID: "decision-item-1-1", Kind: "verification_failed", Reason: "the build failed", CreatedAt: now}
		if err := factoryApplyCommand(&i, FactoryCommand{Kind: "retry", DecisionID: i.Decision.ID, RequestID: "retry-verify", Reason: "run the acceptance verification again"}, now); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if i.Decision != nil || !factoryHistoryHas(i, "verification_retry") {
			t.Fatalf("retry did not clear the decision or journal the request: decision=%+v", i.Decision)
		}
		if gate := factoryCriteriaGate(i); !gate.Blocked || len(gate.Pending) != 1 {
			t.Fatalf("gate after the retry = %+v, want the old failure stale", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&i, now.Add(time.Minute)); next != "verify_criteria" || stop {
			t.Fatalf("after retry: next=%q stop=%v, want fresh verification", next, stop)
		}
		fresh := criteriaReadyEvidence("build", now.Add(2*time.Minute), "passed", "passed")
		i.Verification = append(i.Verification, fresh)
		if gate := factoryCriteriaGate(i); gate.Blocked {
			t.Fatalf("a pass observed after the retry was blocked: %+v", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&i, now.Add(3*time.Minute)); next != "set_ready" || stop {
			t.Fatalf("fresh pass: next=%q stop=%v", next, stop)
		}

		// A new approved revision at the same head invalidates the old pass,
		// and a pass under the new revision lets readiness go ahead.
		revised, obs := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "passed", "passed"))
		criteria := revised.Approvals[0].AcceptanceCriteria
		digest := factoryAcceptanceCriteriaDigest(criteria)
		revised.Approvals = append(revised.Approvals, FactoryApproval{
			Revision: 2, Plan: revised.Approvals[0].Plan, Spec: revised.Approvals[0].Spec,
			PlanHash:                 factoryApprovalHashWithCriteria(revised.Approvals[0].Plan, revised.Approvals[0].Spec, nil, digest),
			Config:                   revised.Approvals[0].Config,
			AcceptanceCriteria:       criteria,
			AcceptanceCriteriaDigest: digest,
			ApprovedAt:               now.Add(time.Minute),
		})
		revised.Rounds[0].ApprovalRevision = 2
		revised.History = append(revised.History, FactoryEvent{At: now.Add(time.Minute), Kind: "revision_activated"})
		if gate := factoryCriteriaGate(revised); !gate.Blocked || len(gate.Pending) != 1 {
			t.Fatalf("gate after the revision = %+v, want the old pass stale", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&revised, now.Add(2*time.Minute)); next != "verify_criteria" || stop {
			t.Fatalf("revised approval: next=%q stop=%v, want fresh verification", next, stop)
		}
		freshRevision := criteriaReadyEvidence("build", now.Add(3*time.Minute), "passed", "passed")
		freshRevision.ApprovalRevision = 2
		revised.Verification = append(revised.Verification, freshRevision)
		if gate := factoryCriteriaGate(revised); gate.Blocked {
			t.Fatalf("a pass under the new revision was blocked: %+v", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&revised, now.Add(4*time.Minute)); next != "set_ready" || stop {
			t.Fatalf("revised fresh pass: next=%q stop=%v", next, stop)
		}
		if got, e, err := AdvanceFactory(revised, obs, now.Add(4*time.Minute)); err != nil || e == nil || e.Kind != "set_ready" || got.Decision != nil {
			t.Fatalf("revised derivation derived %+v err=%v", e, err)
		}
	})

	t.Run("a manual merge is observed separately from the gate", func(t *testing.T) {
		s, item := batchJournal(t, now, 12)
		item = criteriaBatchItem(t, s, item, now)

		// Authorization refuses the batch while the required criterion failed.
		forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
		c := batchController(s, forge, forge, func() time.Time { return now })
		_, err := c.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "criteria-merge", Kind: "merge_and_complete", ExpectedVersion: item.Version,
			Completion: mergeCommand("merge_and_complete", "squash", "", 12),
		})
		if err == nil || !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "not verified") {
			t.Fatalf("merge authorization = %v, want a refusal naming the gate", err)
		}
		if saved := currentItem(t, s, item.ID); saved.Completion.Batch != nil {
			t.Fatalf("an unverified merge batch was authorized: %+v", saved.Completion.Batch)
		}
		if len(forge.merges) != 0 {
			t.Fatalf("authorization reached the forge: %v", forge.merges)
		}

		// The batch merge boundary refuses to send a merge while the item is
		// not verified.
		open := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
		seeded := seedBatch(t, s, item, FactoryMergeBatch{
			ID: "batch-" + item.ID + "-criteria", RequestID: "criteria", State: "active",
			Steps: []FactoryMergeStep{seedStep(12, "unattempted", "")},
		})
		boundary := batchController(s, open, open, func() time.Time { return now })
		advanceBatches(t, boundary)
		stopped := currentItem(t, s, seeded.ID)
		step := stopped.Completion.Batch.Steps[0]
		if step.State != "failed" || !strings.Contains(step.Result, "not verified") {
			t.Fatalf("merge boundary step = %+v, want a failure naming the gate", step)
		}
		if len(open.merges) != 0 {
			t.Fatalf("an unverified merge reached the forge: %v", open.merges)
		}

		// A manual merge already observed on the forge is confirmed with
		// external provenance, separately from the gate.
		merged := reviewedPR(12)
		merged.State = "merged"
		external := &batchForge{prs: map[int]FactoryPR{12: merged}}
		manual := seedBatch(t, s, currentItem(t, s, item.ID), FactoryMergeBatch{
			ID: "batch-" + item.ID + "-manual", RequestID: "manual", State: "active",
			Steps: []FactoryMergeStep{seedStep(12, "unattempted", "")},
		})
		manualController := batchController(s, external, external, func() time.Time { return now })
		advanceBatches(t, manualController)
		confirmed := currentItem(t, s, manual.ID)
		confirmedStep := confirmed.Completion.Batch.Steps[0]
		if confirmedStep.State != "confirmed" || confirmedStep.Result != "external merge" {
			t.Fatalf("manual merge step = %+v, want it confirmed as an external merge", confirmedStep)
		}
		if len(external.merges) != 0 {
			t.Fatalf("a manual merge sent a merge: %v", external.merges)
		}

		// An explicitly unrelated completion mode is preserved: completing the
		// item without relying on its verified candidate is not gated.
		completed := factoryCopy(item)
		if err := factoryApplyCompletion(&completed, FactoryCommand{Kind: "complete", RequestID: "complete-unverified"}, nil, now); err != nil {
			t.Fatalf("complete while unverified: %v", err)
		}
		if factoryCompletionStatus(completed) != "complete" {
			t.Fatalf("completion = %+v", completed.Completion)
		}
	})

	t.Run("all normal readiness entry points consult the gate", func(t *testing.T) {
		i, obs := criteriaReadyItem(now, criteriaReadyEvidence("build", now, "failed", "test_failed"))
		// Derivation entry point: no set_ready is derived.
		if got, e, err := AdvanceFactory(i, obs, now); err != nil || e != nil || got.Decision == nil || got.Decision.Kind != "verification_failed" {
			t.Fatalf("derivation = step %+v decision %+v err=%v", e, got.Decision, err)
		}
		// The ready step's effect boundary refuses to mark the pull request
		// ready without opening the forge.
		opened := false
		fx := &factoryEffects{openForge: func(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
			opened = true
			return Repo{}, nil, nil, Credential{}, errors.New("the forge must not be opened for an unverified item")
		}}
		out, err := fx.Execute(context.Background(), i, FactoryEffect{
			ID: "set-ready-1", Kind: "set_ready", ApprovalRevision: 1, ExpectedHead: "head", ExpectedBase: "main-tip",
		})
		if err != nil {
			t.Fatalf("set_ready boundary: %v", err)
		}
		if !out.Confirmed || !strings.Contains(out.Error, "not verified") {
			t.Fatalf("set_ready boundary outcome = %+v, want a refusal naming the gate", out)
		}
		if opened {
			t.Fatal("an unverified set_ready opened the forge")
		}
		// A merge authorization and the completion batch merge are gated
		// above; the gate is the same function everywhere.
		if factoryCriteriaBlockReason(i) == "" {
			t.Fatal("the shared gate did not block the failed required criterion")
		}
	})
}

// criteriaBatchItem appends an approved revision carrying the required build
// criterion and records its failed evidence on the reviewed pull request's head.
func criteriaBatchItem(t *testing.T, s *FactoryStore, item FactoryItem, now time.Time) FactoryItem {
	t.Helper()
	criteria := []FactoryResolvedAcceptanceCriterion{
		{ID: "build", Assertion: "the build passes its build check", Profile: "marshal-prepush", ProfileDigest: criteriaProfileDigest, CaseID: "prepublish-case", Mode: FactoryAcceptanceModeRequired},
	}
	digest := factoryAcceptanceCriteriaDigest(criteria)
	pr := item.Completion.Links[0].PR
	saved, err := s.Update(item.ID, "criteria-approval", item.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
		prev := dst.Approvals[len(dst.Approvals)-1]
		a := prev
		a.Revision = prev.Revision + 1
		a.PlanHash = factoryApprovalHashWithCriteria(a.Plan, a.Spec, a.EditSnapshot, digest)
		a.AcceptanceCriteria = criteria
		a.AcceptanceCriteriaDigest = digest
		dst.Approvals = append(dst.Approvals, a)
		dst.Rounds = []FactoryRound{{
			Number: 1, ApprovalRevision: a.Revision, BaseSHA: pr.BaseSHA,
			HeadSHA: pr.HeadSHA, TreeSHA: "tree-" + pr.HeadSHA, CI: passedCI(pr.HeadSHA),
		}}
		dst.Verification = []FactoryCriterionEvidence{{
			ID: "build", Assertion: "the build passes its build check", Profile: "marshal-prepush",
			ProfileDigest: criteriaProfileDigest, CaseID: "prepublish-case", Mode: FactoryAcceptanceModeRequired,
			ApprovalRevision: a.Revision, BaseSHA: pr.BaseSHA, HeadSHA: pr.HeadSHA,
			TreeSHA: "tree-" + pr.HeadSHA, Environment: criteriaVerifierID,
			Verdict: "failed", ExitReason: "test_failed", Diagnostic: "the build failed",
			EffectID: "verify-1", ObservedAt: now,
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatalf("criteria batch item: %v", err)
	}
	return saved
}
