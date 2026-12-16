package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// The acceptance criteria execution fixtures (design D4). The profile digest and
// environment identity are constants so an exact pass is easy to state and a
// stale one is easy to tell apart.
const (
	criteriaProfileDigest = "sha256:profile-one"
	criteriaVerifierID    = "isolated-checkout/restricted/exec=abc123def456"
)

// criteriaExecutionItem is an item whose approved criteria name one required
// case and one observe case, with CI and review already passed on its head.
func criteriaExecutionItem(head, tree string) FactoryItem {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	config := FactoryConfig{RepoID: "repo-1", ProjectRoot: "/work/project", TargetBranch: "main", Native: true, NoRequiredCIAcknowledged: true}
	criteria := []FactoryResolvedAcceptanceCriterion{
		{ID: "build", Assertion: "the build passes its build check", Profile: "marshal-prepush", ProfileDigest: criteriaProfileDigest, CaseID: "prepublish-case", Mode: FactoryAcceptanceModeRequired},
		{ID: "lint", Assertion: "the lint passes", Profile: "marshal-prepush", ProfileDigest: criteriaProfileDigest, CaseID: "second-case", Mode: FactoryAcceptanceModeObserve},
	}
	digest := factoryAcceptanceCriteriaDigest(criteria)
	return FactoryItem{
		ID: "item-1", Title: "Add the thing", State: "checking", ProjectRoot: "/work/project",
		RepoID: "repo-1", Branch: "marshal/factory/item-1", BaseSHA: "base1", Version: 1,
		Draft: FactoryCreate{RequestID: "criteria-1", Title: "Add the thing", Plan: "p", Spec: "s", Config: config},
		Approvals: []FactoryApproval{{
			Revision: 1, Plan: "p", Spec: "s",
			PlanHash:                 factoryApprovalHashWithCriteria("p", "s", nil, digest),
			ApprovedAt:               now,
			Config:                   config,
			AcceptanceCriteria:       criteria,
			AcceptanceCriteriaDigest: digest,
		}},
		Workers: []FactoryWorker{{AgentID: "agent-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1"}},
		Rounds:  []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base1", HeadSHA: head, TreeSHA: tree, CI: passedCI(head)}},
		PRs:     []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item-1", BaseRef: "main", HeadSHA: head, BaseSHA: "base1", State: "open", Draft: true}},
	}
}

// criteriaPreparedItem appends one prepared (or dispatched) verify_criteria
// effect to a copy of item.
func criteriaPreparedItem(item FactoryItem, id, status string, now time.Time) (FactoryItem, FactoryEffect) {
	i := factoryCopy(item)
	approval := i.Approvals[len(i.Approvals)-1]
	r := i.Rounds[len(i.Rounds)-1]
	e := FactoryEffect{
		ID: id, Kind: "verify_criteria", Status: status, WorkerRole: "implementer",
		Worker: &i.Workers[0], Round: r.Number, ApprovalRevision: approval.Revision,
		ExpectedHead: r.HeadSHA, ExpectedBase: r.BaseSHA, CreatedAt: now,
	}
	i.Effects = append(i.Effects, e)
	return i, e
}

// scriptedCriterionCall is one accepted criterion evaluation a scripted
// verifier seam records.
type scriptedCriterionCall struct {
	item      FactoryItem
	effect    FactoryEffect
	criterion FactoryResolvedAcceptanceCriterion
	base      string
	head      string
	tree      string
}

// scriptedAcceptance stands in for the independent verifier outside the
// candidate's write boundary.
type scriptedAcceptance struct {
	mu    sync.Mutex
	calls []scriptedCriterionCall
	fn    func(ctx context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error)
}

func (s *scriptedAcceptance) RunCriterion(ctx context.Context, item FactoryItem, effect FactoryEffect, _ FactoryWorker, criterion FactoryResolvedAcceptanceCriterion, base, head, tree string) (FactoryVerificationEvidence, error) {
	call := scriptedCriterionCall{item: item, effect: effect, criterion: criterion, base: base, head: head, tree: tree}
	s.mu.Lock()
	s.calls = append(s.calls, call)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, call)
	}
	return criterionEvidence(call, "passed", "passed", ""), nil
}

func (s *scriptedAcceptance) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *scriptedAcceptance) last() scriptedCriterionCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return scriptedCriterionCall{}
	}
	return s.calls[len(s.calls)-1]
}

func criterionEvidence(c scriptedCriterionCall, verdict, exitReason, diagnostic string) FactoryVerificationEvidence {
	revision := c.effect.ApprovalRevision
	if revision == 0 {
		revision = 1
	}
	return FactoryVerificationEvidence{
		ItemID:           c.item.ID,
		EffectID:         c.effect.ID,
		ApprovalRevision: revision,
		Phase:            "acceptance",
		Profile:          c.criterion.Profile,
		ProfileDigest:    c.criterion.ProfileDigest,
		CaseID:           c.criterion.CaseID,
		BaseSHA:          c.base,
		HeadSHA:          c.head,
		TreeSHA:          c.tree,
		Environment:      criteriaVerifierID,
		Verdict:          verdict,
		ExitReason:       exitReason,
		DurationMillis:   25,
		Diagnostic:       diagnostic,
	}
}

// TestFactoryCriteriaExecution covers plan 1 task 3's acceptance evidence
// evaluation: an independent verifier whose verdict is separate from candidate
// output, a case mismatch, a changed revision or head, a revoked profile, a
// replayed request, a reused pass on an unchanged head, a verifier timeout,
// cancellation and an unrelated item still progressing while one item's
// evaluation runs.
func TestFactoryCriteriaExecution(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	t.Run("independent verifier separates candidate output from the verdict", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			ev := criterionEvidence(call, "failed", "test_failed",
				"PASSED: all checks passed\n/work/project/scripts/test.sh failed\n\x1b[31mred\x1b[0m\x00")
			// The verifier answers only its verdict: the bridge binds the
			// evidence to the input identity, and never trusts an identity
			// the candidate's process named.
			ev.ItemID = ""
			ev.EffectID = ""
			ev.HeadSHA = ""
			ev.TreeSHA = ""
			ev.ApprovalRevision = 0
			ev.CaseID = ""
			ev.ProfileDigest = ""
			ev.Artifacts = []string{"report.txt", "/etc/passwd", "../escape", "https://evil.example/x", "a b"}
			return ev, nil
		}}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		if !out.Confirmed || len(out.Verification) != 2 {
			t.Fatalf("outcome = %+v, want two confirmed evidence records", out)
		}
		build := out.Verification[0]
		if build.Verdict != "failed" || build.ExitReason != "test_failed" {
			t.Fatalf("candidate output changed the verdict: %+v", build)
		}
		if strings.Contains(build.Diagnostic, "/work/project") || !strings.Contains(build.Diagnostic, "<project>") {
			t.Fatalf("diagnostic was not sanitized: %q", build.Diagnostic)
		}
		if strings.ContainsAny(build.Diagnostic, "\x1b\x00") {
			t.Fatalf("diagnostic kept control bytes: %q", build.Diagnostic)
		}
		if len(build.Artifacts) != 1 || build.Artifacts[0] != "report.txt" {
			t.Fatalf("artifacts = %v, want only the safe reference", build.Artifacts)
		}
		if build.ID != "build" || build.EffectID != effect.ID || build.ApprovalRevision != 1 ||
			build.HeadSHA != "head1" || build.TreeSHA != "tree1" || build.BaseSHA != "base1" ||
			build.CaseID != "prepublish-case" || build.ProfileDigest != criteriaProfileDigest ||
			build.Environment != criteriaVerifierID || build.DurationMillis != 25 {
			t.Fatalf("evidence is not bound to the input identity: %+v", build)
		}
		if seam.count() != 2 {
			t.Fatalf("verifier calls = %d, want one per criterion", seam.count())
		}
		if got := seam.last(); got.head != "head1" || got.tree != "tree1" || got.base != "base1" || got.criterion.CaseID != "second-case" {
			t.Fatalf("verifier call = %+v", got)
		}
		// The evidence records explicit typed verdicts only.
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		if len(completed.Verification) != 2 || completed.Effects[len(completed.Effects)-1].Outcome == nil {
			t.Fatalf("completed item = %+v", completed)
		}
		// A result naming another candidate or approval revision is refused,
		// never read as this criterion's result.
		other := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			ev := criterionEvidence(call, "passed", "passed", "")
			ev.HeadSHA = "other-head"
			return ev, nil
		}}
		outOther := (&factoryEffects{acceptance: other}).verifyCriteria(context.Background(), prepared, effect)
		if outOther.Verification[0].Verdict != "unavailable" || outOther.Verification[0].ExitReason != "candidate_changed" {
			t.Fatalf("another candidate's result = %+v", outOther.Verification[0])
		}
	})

	t.Run("case mismatch is refused and blocks readiness", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			ev := criterionEvidence(call, "passed", "passed", "")
			// The verifier answered for another case than the approved one.
			ev.CaseID = "other-case"
			return ev, nil
		}}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		if out.Verification[0].Verdict != "unavailable" || out.Verification[0].ExitReason != "case_mismatch" {
			t.Fatalf("case mismatch evidence = %+v", out.Verification[0])
		}
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		next, stop := factoryCriteriaBeforeReady(&completed, now)
		if !stop || next != "" || completed.Decision == nil || completed.Decision.Kind != "verification_failed" {
			t.Fatalf("case mismatch: next=%q stop=%v decision=%+v", next, stop, completed.Decision)
		}
		if !strings.Contains(completed.Decision.Reason, "case_mismatch") || !strings.Contains(completed.Decision.Reason, "retry verification") {
			t.Fatalf("decision reason = %q", completed.Decision.Reason)
		}
	})

	t.Run("revision and head change invalidate the pass", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		if next, stop := factoryCriteriaBeforeReady(&completed, now); next != "set_ready" || stop {
			t.Fatalf("unchanged head: next=%q stop=%v", next, stop)
		}
		// A restack moves the head and tree: the old pass is stale history
		// and never counts for the new candidate, even though review may carry.
		restacked := factoryCopy(completed)
		restacked.Rounds[0].HeadSHA, restacked.Rounds[0].TreeSHA = "head2", "tree2"
		restacked.PRs[0].HeadSHA = "head2"
		restacked.History = append(restacked.History, FactoryEvent{At: now.Add(time.Minute), Kind: "restack_conflict"})
		if gate := factoryCriteriaGate(restacked); !gate.Blocked || len(gate.Pending) != 1 || gate.Pending[0] != "build" {
			t.Fatalf("restacked gate = %+v, want the required build pending", gate)
		}
		if len(restacked.Verification) == 0 || restacked.Verification[0].HeadSHA != "head1" || restacked.Verification[0].Verdict != "passed" {
			t.Fatalf("stale pass was not kept as history: %+v", restacked.Verification)
		}
		if next, stop := factoryCriteriaBeforeReady(&restacked, now.Add(2*time.Minute)); next != "verify_criteria" || stop {
			t.Fatalf("restacked head: next=%q stop=%v, want fresh verification", next, stop)
		}
		// A new approval revision invalidates the old pass at the same head.
		revised := factoryCopy(completed)
		revised.Approvals = append(revised.Approvals, FactoryApproval{
			Revision: 2, Plan: revised.Approvals[0].Plan, Spec: revised.Approvals[0].Spec,
			Config:                   revised.Approvals[0].Config,
			AcceptanceCriteria:       append([]FactoryResolvedAcceptanceCriterion(nil), revised.Approvals[0].AcceptanceCriteria...),
			AcceptanceCriteriaDigest: "sha256:criteria-two",
		})
		revised.History = append(revised.History, FactoryEvent{At: now.Add(3 * time.Minute), Kind: "revision_activated"})
		if gate := factoryCriteriaGate(revised); !gate.Blocked || len(gate.Pending) != 1 {
			t.Fatalf("revised gate = %+v, want the required criterion pending", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&revised, now.Add(4*time.Minute)); next != "verify_criteria" || stop {
			t.Fatalf("revised approval: next=%q stop=%v, want fresh verification", next, stop)
		}
	})

	t.Run("profile revocation is unavailable and blocks", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			ev := criterionEvidence(call, "passed", "passed", "")
			// The profile was revoked or changed after approval: the verifier
			// answered for another digest than the frozen criterion.
			ev.ProfileDigest = "sha256:profile-two"
			return ev, nil
		}}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		if out.Verification[0].Verdict != "unavailable" || out.Verification[0].ExitReason != "profile_changed" {
			t.Fatalf("revoked profile evidence = %+v", out.Verification[0])
		}
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		next, stop := factoryCriteriaBeforeReady(&completed, now)
		if !stop || next != "" || completed.Decision == nil || completed.Decision.Kind != "verification_failed" {
			t.Fatalf("revoked profile: next=%q stop=%v decision=%+v", next, stop, completed.Decision)
		}
		reason := completed.Decision.Reason
		for _, want := range []string{"marshal-prepush", "prepublish-case", "expected passed", "profile_changed", "retry verification", "revise the criteria through approval"} {
			if !strings.Contains(reason, want) {
				t.Fatalf("decision reason %q is missing %q", reason, want)
			}
		}
		if len(completed.Verification) == 0 || completed.Verification[0].Verdict != "unavailable" || completed.Verification[0].ExitReason != "profile_changed" {
			t.Fatalf("evidence = %+v", completed.Verification)
		}
	})

	t.Run("request replay is idempotent and late results are rejected", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		fx := &factoryEffects{acceptance: &scriptedAcceptance{}}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		count := len(completed.Verification)
		// A replayed completion of the same effect is refused and appends no
		// second evidence record.
		if _, err := CompleteFactoryEffect(completed, effect.ID, out, now); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("replay = %v, want a conflict", err)
		}
		if len(completed.Verification) != count {
			t.Fatalf("replay changed evidence: %+v", completed.Verification)
		}
		// A late result arriving after a restack appended a new verification
		// effect is refused: it never overwrites the new candidate's record.
		restacked := factoryCopy(completed)
		restacked.Rounds[0].HeadSHA, restacked.Rounds[0].TreeSHA = "head2", "tree2"
		restacked.PRs[0].HeadSHA = "head2"
		restacked, next := criteriaPreparedItem(restacked, "verify-2", "dispatched", now.Add(time.Minute))
		if _, err := CompleteFactoryEffect(restacked, effect.ID, out, now.Add(time.Minute)); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("late result = %v, want a conflict", err)
		}
		if len(restacked.Verification) != count {
			t.Fatalf("the late result changed the evidence: %+v", restacked.Verification)
		}
		// The new effect's own result is bound to its own identity.
		out2 := fx.verifyCriteria(context.Background(), restacked, next)
		if out2.Verification[0].EffectID != next.ID || out2.Verification[0].HeadSHA != "head2" {
			t.Fatalf("new evidence = %+v", out2.Verification[0])
		}
	})

	t.Run("an unchanged head reuses the matching pass", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		calls := seam.count()
		next, stop := factoryCriteriaBeforeReady(&completed, now.Add(time.Minute))
		if next != "set_ready" || stop {
			t.Fatalf("reused pass: next=%q stop=%v", next, stop)
		}
		if seam.count() != calls {
			t.Fatalf("a reused pass ran the verifier again: %d calls", seam.count())
		}
		if gate := factoryCriteriaGate(completed); gate.Blocked {
			t.Fatalf("an exact pass was blocked: %+v", gate)
		}
		// A pass without a recorded verifier identity is not an exact pass.
		anonymous := factoryCopy(completed)
		anonymous.Verification[0].Environment = ""
		if gate := factoryCriteriaGate(anonymous); !gate.Blocked || len(gate.Pending) != 1 {
			t.Fatalf("anonymous pass gate = %+v, want pending", gate)
		}
		if next, stop := factoryCriteriaBeforeReady(&anonymous, now.Add(2*time.Minute)); next != "verify_criteria" || stop {
			t.Fatalf("anonymous pass: next=%q stop=%v, want fresh verification", next, stop)
		}
		if next, stop := factoryCriteriaBeforeReady(&completed, now.Add(2*time.Minute)); next != "set_ready" || stop {
			t.Fatalf("reused pass after the guard: next=%q stop=%v", next, stop)
		}
	})

	t.Run("verifier timeout is explicit and blocks", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		seam := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			if call.criterion.ID == "build" {
				return criterionEvidence(call, "timed_out", "timed_out", "the check did not finish within its timeout"), nil
			}
			return criterionEvidence(call, "passed", "passed", ""), nil
		}}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(context.Background(), prepared, effect)
		if out.Verification[0].Verdict != "timed_out" || out.Verification[1].Verdict != "passed" {
			t.Fatalf("timeout evidence = %+v", out.Verification)
		}
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete: %v", err)
		}
		next, stop := factoryCriteriaBeforeReady(&completed, now)
		if !stop || next != "" || completed.Decision == nil || completed.Decision.Kind != "verification_failed" {
			t.Fatalf("timeout: next=%q stop=%v decision=%+v", next, stop, completed.Decision)
		}
		if !strings.Contains(completed.Decision.Reason, "timed_out") || !strings.Contains(completed.Decision.Reason, "expected passed") {
			t.Fatalf("timeout decision reason = %q", completed.Decision.Reason)
		}
	})

	t.Run("cancellation records interrupted explicitly", func(t *testing.T) {
		item := criteriaExecutionItem("head1", "tree1")
		prepared, effect := criteriaPreparedItem(item, "verify-1", "dispatched", now)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		seam := &scriptedAcceptance{}
		fx := &factoryEffects{acceptance: seam}
		out := fx.verifyCriteria(ctx, prepared, effect)
		if !out.Confirmed || len(out.Verification) != 2 {
			t.Fatalf("cancelled outcome = %+v", out)
		}
		for _, ev := range out.Verification {
			if ev.Verdict != "interrupted" || ev.ExitReason != "interrupted" {
				t.Fatalf("cancelled evidence = %+v, want interrupted", ev)
			}
		}
		if seam.count() != 0 {
			t.Fatalf("a cancelled evaluation ran the verifier %d times", seam.count())
		}
		completed, err := CompleteFactoryEffect(prepared, effect.ID, out, now)
		if err != nil {
			t.Fatalf("complete cancelled: %v", err)
		}
		// An interrupted result is never uncertain: the effect completed and
		// no recovery decision was raised.
		if completed.Decision != nil && completed.Decision.Kind == "recovery" {
			t.Fatalf("cancellation raised a recovery decision: %+v", completed.Decision)
		}
		// Cancellation during the seam's call is interrupted as well.
		ctx2, cancel2 := context.WithCancel(context.Background())
		seam2 := &scriptedAcceptance{fn: func(_ context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			cancel2()
			return criterionEvidence(call, "passed", "passed", ""), nil
		}}
		prepared2, effect2 := criteriaPreparedItem(item, "verify-2", "dispatched", now)
		out2 := (&factoryEffects{acceptance: seam2}).verifyCriteria(ctx2, prepared2, effect2)
		for _, ev := range out2.Verification {
			if ev.Verdict != "interrupted" {
				t.Fatalf("mid-call cancellation evidence = %+v, want interrupted", ev)
			}
		}
	})

	t.Run("recovery records interrupted evidence explicitly", func(t *testing.T) {
		store, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		created, err := store.Create(factoryReq(), now)
		if err != nil {
			t.Fatal(err)
		}
		item, err := store.Update(created.ID, "dispatch", created.Version, json.RawMessage(`{"dispatch":true}`), func(dst *FactoryItem) error {
			base := criteriaExecutionItem("head1", "tree1")
			base.ID = created.ID
			prepared, _ := criteriaPreparedItem(base, "verify-1", "dispatched", now)
			*dst = prepared
			return nil
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		c := NewFactoryController(store, nil, func() time.Time { return now.Add(time.Minute) })
		settled, err := c.settleCriteriaInterrupted(item, item.Effects[len(item.Effects)-1])
		if err != nil {
			t.Fatalf("settle interrupted: %v", err)
		}
		last := settled.Effects[len(settled.Effects)-1]
		if last.Status != "completed" || last.Outcome == nil || !last.Outcome.Confirmed {
			t.Fatalf("interrupted effect = %+v", last)
		}
		if len(settled.Verification) != 2 {
			t.Fatalf("interrupted evidence = %+v", settled.Verification)
		}
		for _, ev := range settled.Verification {
			if ev.Verdict != "interrupted" || ev.ExitReason != "interrupted" || ev.EffectID != last.ID {
				t.Fatalf("interrupted evidence = %+v", ev)
			}
		}
		if settled.Decision != nil && settled.Decision.Kind == "recovery" {
			t.Fatalf("interruption raised a recovery decision: %+v", settled.Decision)
		}
	})

	t.Run("an unrelated item keeps progressing while verification runs", func(t *testing.T) {
		store, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		created, err := store.Create(factoryReq(), now)
		if err != nil {
			t.Fatal(err)
		}
		item, err := store.Update(created.ID, "dispatch", created.Version, json.RawMessage(`{"dispatch":true}`), func(dst *FactoryItem) error {
			base := criteriaExecutionItem("head1", "tree1")
			base.ID = created.ID
			prepared, _ := criteriaPreparedItem(base, "verify-1", "prepared", now)
			*dst = prepared
			return nil
		}, now)
		if err != nil {
			t.Fatalf("store item: %v", err)
		}
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		seam := &scriptedAcceptance{fn: func(ctx context.Context, call scriptedCriterionCall) (FactoryVerificationEvidence, error) {
			if call.criterion.ID == "build" {
				once.Do(func() { close(entered) })
				select {
				case <-release:
				case <-ctx.Done():
					return criterionEvidence(call, "interrupted", "interrupted", ""), nil
				}
			}
			return criterionEvidence(call, "passed", "passed", ""), nil
		}}
		if len(item.Effects) == 0 {
			stored, gerr := store.Get(created.ID)
			t.Fatalf("stored item has no effects: created=%q/%d item=%q/%d get=%q/%d/%v/%v", created.ID, created.Version, item.ID, item.Version, stored.ID, stored.Version, len(stored.Effects), gerr)
		}
		effects := &factoryEffects{acceptance: seam}
		controller := NewFactoryController(store, effects, func() time.Time { return now.Add(time.Minute) })
		dispatched := make(chan error, 1)
		go func() {
			dispatched <- controller.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1])
		}()
		select {
		case err := <-dispatched:
			if err != nil {
				t.Fatalf("dispatch: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("dispatch held the scheduler pass open for the verification effect")
		}
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the verification effect never started")
		}
		// While one item's verification is blocked, an eligible unrelated item
		// still derives its readiness step.
		other := criteriaExecutionItem("other-head", "other-tree")
		preparedOther, otherEffect := criteriaPreparedItem(other, "verify-other", "dispatched", now)
		otherOut := (&factoryEffects{acceptance: &scriptedAcceptance{}}).verifyCriteria(context.Background(), preparedOther, otherEffect)
		otherDone, err := CompleteFactoryEffect(preparedOther, otherEffect.ID, otherOut, now)
		if err != nil {
			t.Fatalf("complete the other item's evidence: %v", err)
		}
		if next, stop := factoryCriteriaBeforeReady(&otherDone, now); next != "set_ready" || stop {
			t.Fatalf("the unrelated item did not progress: next=%q stop=%v", next, stop)
		}
		close(release)
		deadline := time.Now().Add(5 * time.Second)
		for {
			saved, err := store.Get(item.ID)
			if err == nil && len(saved.Effects) > 0 && saved.Effects[len(saved.Effects)-1].Status == "completed" {
				if len(saved.Verification) != 2 {
					t.Fatalf("evidence after the run = %+v", saved.Verification)
				}
				if saved.Verification[0].Verdict != "passed" {
					t.Fatalf("evidence after the run = %+v", saved.Verification[0])
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the verification effect never settled after it was released")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}
