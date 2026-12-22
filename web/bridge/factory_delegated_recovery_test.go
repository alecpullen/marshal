package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

// delegatedRecoveryEffects is a scripted adapter for one delegated turn's
// recovery, restart or stop: the observation the pass reads, the continuation
// proof the session's transcript carries, the children its projection reports,
// and the daemon boot it runs in.
type delegatedRecoveryEffects struct {
	*loopEffects
	boot        string
	proof       factoryContinuationEvidence
	proofErr    error
	projection  FactoryChildSession
	childrenErr error
	cancelErr   error
	cancelMu    sync.Mutex
	cancels     int
}

func (f *delegatedRecoveryEffects) FactoryBootID() string { return f.boot }

func (f *delegatedRecoveryEffects) ContinuationEvidence(context.Context, FactoryItem, FactoryEffect) (factoryContinuationEvidence, error) {
	return f.proof, f.proofErr
}

func (f *delegatedRecoveryEffects) ObserveChildren(context.Context, FactoryItem, FactoryDelegatedTurn) (FactoryChildSession, error) {
	return f.projection, f.childrenErr
}

func (f *delegatedRecoveryEffects) CancelChildren(context.Context, FactoryItem) error {
	f.cancelMu.Lock()
	f.cancels++
	f.cancelMu.Unlock()
	return f.cancelErr
}

func (f *delegatedRecoveryEffects) cancelCalls() int {
	f.cancelMu.Lock()
	defer f.cancelMu.Unlock()
	return f.cancels
}

// delegatedReviewItem journals f84a080e's shape: a review left uncertain after
// delegating three children, whose continuation was also uncertain, with the
// reviewer's worker named and its boot recorded.
func delegatedReviewItem(t *testing.T, s *FactoryStore, now time.Time, boot string) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "delegated-review", "delegated review"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	reviewer := FactoryWorker{AgentID: "6d18ed289956142e", SessionID: "review-session", Role: "reviewer", SpawnEffectID: "spawn-review"}
	implementer := FactoryWorker{AgentID: "implementer", SessionID: "impl-session", Role: "implementer", SpawnEffectID: "spawn-impl"}
	saved, err := s.Update(created.ID, "delegated-review-turn", created.Version, json.RawMessage(`{"delegatedReview":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.State = "recovering"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{implementer, reviewer}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl-1", BaseSHA: "base", HeadSHA: "head", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0], ExpectedBase: "base",
				Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree", Report: &FactoryReport{OperationID: "impl-1", Outcome: "complete"}}},
			{ID: "review-1", Kind: "review", Status: "uncertain", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
				Worker: &dst.Workers[1], ExpectedHead: "head", ExpectedBase: "base", BootID: boot, CreatedAt: now,
				Delegated: &FactoryDelegatedTurn{
					EffectID: "review-1", WorkerID: reviewer.AgentID, SessionID: reviewer.SessionID,
					ParentTurnID: "turn:1", ChildIDs: []int64{7, 8, 9}, ContinuationID: "cont-1",
					State: factoryDelegatedUncertain,
				}},
		}
		factoryDecision(dst, "recovery", "review outcome or worker ownership unconfirmed", now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved, reviewer
}

// delegatedImplementItem journals an implementer turn that handed back delegated
// work and is left uncertain: the shape D2 leaves to the person.
func delegatedImplementItem(t *testing.T, s *FactoryStore, now time.Time, boot string) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "delegated-implement", "delegated implement"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	implementer := FactoryWorker{AgentID: "implementer", SessionID: "impl-session", Role: "implementer", SpawnEffectID: "spawn-impl"}
	saved, err := s.Update(created.ID, "delegated-implement-turn", created.Version, json.RawMessage(`{"delegatedImplement":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.State = "recovering"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{implementer}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: "implement-1", Kind: "implement", Status: "uncertain", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
				Worker: &dst.Workers[0], ExpectedBase: "base", ExpectedHead: "head", BootID: boot, CreatedAt: now,
				Delegated: &FactoryDelegatedTurn{
					EffectID: "implement-1", WorkerID: implementer.AgentID, SessionID: implementer.SessionID,
					ParentTurnID: "turn:1", ChildIDs: []int64{7, 8, 9}, ContinuationID: "cont-1",
					State: factoryDelegatedUncertain,
				}},
		}
		factoryDecision(dst, "recovery", "implement outcome or worker ownership unconfirmed", now)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved, implementer
}

// TestDelegatedReviewAttestSettles: an operator attesting that the reviewer
// behind an uncertain delegated review stopped completes the effect, records the
// operator_attestation event, and lets a retry resume the review so it runs
// again.
func TestDelegatedReviewAttestSettles(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, reviewer := delegatedReviewItem(t, s, now, "boot-2")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", AbsentWorkers: []string{reviewer.AgentID}, ObservedAt: now,
		}},
		boot:       "boot-2",
		projection: FactoryChildSession{SessionID: reviewer.SessionID, Known: false},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	reason := "the worker " + reviewer.AgentID + " has stopped"
	got, err := c.reconcile(context.Background(), item, true, reason)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	want := "operator attested previous worker stopped: " + reviewer.AgentID + "; " + reason
	if last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != want || last.Outcome.Confirmed {
		t.Fatalf("the delegated review was not settled by the attestation: %+v", last)
	}
	if last.Delegated == nil || last.Delegated.State != factoryDelegatedAbandoned {
		t.Fatalf("the continuation was not made terminal: %+v", last.Delegated)
	}
	if !factoryLastAttested(got) {
		t.Fatalf("no operator_attestation was recorded: %+v", got.History)
	}
	if !got.Workers[1].Parked {
		t.Fatalf("the attested reviewer was left live: %+v", got.Workers)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the attestation's decision = %+v", got.Decision)
	}

	// A retry resumes the parked reviewer, and the normal derivation prepares
	// the review again for the same head.
	fx.observation = FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now}
	retried, err := c.Command(context.Background(), got.ID, FactoryCommand{
		Kind: "retry", RequestID: "retry-review", ExpectedVersion: got.Version,
		DecisionID: got.Decision.ID, Reason: "the review runs again", AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatalf("the retry after the attestation: %v", err)
	}
	resume := retried.Effects[len(retried.Effects)-1]
	if resume.Kind != "resume" || resume.WorkerRole != "reviewer" {
		t.Fatalf("the retry journalled %s/%s, want a resume of the reviewer", resume.Kind, resume.WorkerRole)
	}
	// The scheduling pass completes the resume on the parked reviewer, and
	// the normal derivation prepares the review again for the same head.
	resumed := factoryCopy(retried)
	resumed.Effects[len(resumed.Effects)-1].Status = "dispatched"
	done, err := CompleteFactoryEffect(resumed, resume.ID, FactoryOutcome{EffectID: resume.ID, Confirmed: true}, now)
	if err != nil {
		t.Fatalf("completing the resumed reviewer: %v", err)
	}
	derived, effect, err := AdvanceFactory(done, fx.observation, now)
	if err != nil {
		t.Fatalf("deriving after the resume: %v", err)
	}
	if effect == nil || effect.Kind != "review" || effect.WorkerRole != "reviewer" || effect.Status != "prepared" || effect.ExpectedHead != "head" {
		t.Fatalf("the delegated review was not prepared again: %+v", effect)
	}
	if derived.State != "reviewing" {
		t.Fatalf("state = %q, want reviewing", derived.State)
	}
	_ = s
}

// TestDelegatedAttestRefusedWithLiveRuntime: an attestation over a live
// reviewer runtime is refused with the existing reason, and the delegated
// effect stays uncertain.
func TestDelegatedAttestRefusedWithLiveRuntime(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, reviewer := delegatedReviewItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
			LiveRuntimes: []string{reviewer.AgentID}, ObservedAt: now,
		}},
		boot:       "boot-2",
		projection: FactoryChildSession{SessionID: reviewer.SessionID, Known: false},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	reason := "the worker " + reviewer.AgentID + " has stopped"
	got, err := c.reconcile(context.Background(), item, true, reason)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || last.Outcome != nil || last.Delegated == nil || last.Delegated.State != factoryDelegatedUncertain {
		t.Fatalf("an attestation over a live runtime settled the review: %+v", last)
	}
	want := "attestation refused: a runtime is still live for " + reviewer.AgentID
	if got.Decision == nil || got.Decision.Kind != "recovery" || got.Decision.Reason != want {
		t.Fatalf("decision = %+v, want reason %q", got.Decision, want)
	}
	for _, h := range got.History {
		if h.Kind == "operator_attestation" {
			t.Fatalf("a refused attestation was recorded: %+v", h)
		}
	}
	if got.Workers[1].Parked {
		t.Fatalf("a refused attestation parked the reviewer: %+v", got.Workers)
	}
}

// TestDelegatedAttestRefusedWithRunningChild: with the runtime present and a
// child not proven settled, the attestation is refused and says so.
func TestDelegatedAttestRefusedWithRunningChild(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, reviewer := delegatedReviewItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
		}},
		boot: "boot-2",
		projection: FactoryChildSession{SessionID: reviewer.SessionID, Known: true, Children: []FactoryChild{
			{SessionID: reviewer.SessionID, ID: 7, Status: "done", Terminal: true},
			{SessionID: reviewer.SessionID, ID: 8, Status: "running"},
			{SessionID: reviewer.SessionID, ID: 9, Status: "done", Terminal: true},
		}},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	reason := "the worker " + reviewer.AgentID + " has stopped"
	got, err := c.reconcile(context.Background(), item, true, reason)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || last.Outcome != nil || last.Delegated == nil || last.Delegated.State != factoryDelegatedUncertain {
		t.Fatalf("an attestation settled a running child: %+v", last)
	}
	want := "attestation refused: the turn's child work is not proven stopped"
	if got.Decision == nil || got.Decision.Kind != "recovery" || got.Decision.Reason != want {
		t.Fatalf("decision = %+v, want reason %q", got.Decision, want)
	}
}

// TestDelegatedUncertainExplainsOnce: a delegated turn left uncertain without
// attestation journals one continuation_uncertain event saying why and which
// worker to confirm, and a second pass changes nothing.
func TestDelegatedUncertainExplainsOnce(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, reviewer := delegatedReviewItem(t, s, now, "boot-2")
	// The fixture starts with a recovery decision whose reason differs from the
	// new explanation, so the first pass replaces it.
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", AbsentWorkers: []string{reviewer.AgentID}, ObservedAt: now,
		}},
		boot:       "boot-2",
		projection: FactoryChildSession{SessionID: reviewer.SessionID, Known: false},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	first, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	want := "worker runtime gone; confirm worker " + reviewer.AgentID + " stopped to settle"
	if first.Decision == nil || first.Decision.Kind != "recovery" || first.Decision.Reason != want {
		t.Fatalf("decision = %+v, want reason %q", first.Decision, want)
	}
	count := 0
	for _, h := range first.History {
		if h.Kind == "continuation_uncertain" && h.EffectID == "review-1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("continuation_uncertain events = %d, want 1: %+v", count, first.History)
	}

	second, err := c.reconcile(context.Background(), first, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if second.Version != first.Version {
		t.Fatalf("the second pass rewrote the item: version %d→%d", first.Version, second.Version)
	}
	count = 0
	for _, h := range second.History {
		if h.Kind == "continuation_uncertain" && h.EffectID == "review-1" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the second pass repeated the event: %d events", count)
	}
	if second.Decision == nil || second.Decision.Reason != want {
		t.Fatalf("decision after the second pass = %+v", second.Decision)
	}
}

// TestDelegatedReviewRestartCasualtyRepreparesItself: the same shape from an
// earlier boot, with the reviewer absent and no person involved, is re-prepared
// like any non-delegated review and clears the abandoned continuation.
func TestDelegatedReviewRestartCasualtyRepreparesItself(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, reviewer := delegatedReviewItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", AbsentWorkers: []string{reviewer.AgentID}, ObservedAt: now,
		}},
		boot:       "boot-2",
		projection: FactoryChildSession{SessionID: reviewer.SessionID, Known: false},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "review" || last.Status != "prepared" {
		t.Fatalf("the delegated review was not prepared again: %+v", last)
	}
	if last.Delegated != nil {
		t.Fatalf("the re-run review kept the abandoned continuation: %+v", last.Delegated)
	}
	if got.State != "reviewing" {
		t.Fatalf("state = %q, want reviewing", got.State)
	}
	if got.Decision != nil {
		t.Fatalf("a restart casualty still asks the person: %+v", got.Decision)
	}
	found := false
	for _, h := range got.History {
		if h.Kind == factoryRestartRecoveryKind && h.EffectID == last.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("no factoryRestartRecoveryKind event was recorded: %+v", got.History)
	}
}

// TestDelegatedImplementNotRestartRecovered: delegated implementer work still
// needs a person, because its children may have written files.
func TestDelegatedImplementNotRestartRecovered(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, implementer := delegatedImplementItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", AbsentWorkers: []string{implementer.AgentID}, ObservedAt: now,
		}},
		boot:       "boot-2",
		projection: FactoryChildSession{SessionID: implementer.SessionID, Known: false},
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	got, err := c.reconcile(context.Background(), item, false, "")
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status == "prepared" || last.Status == "completed" {
		t.Fatalf("a delegated implement was recovered by a restart: %+v", last)
	}
	if last.Delegated == nil || last.Delegated.State != factoryDelegatedUncertain {
		t.Fatalf("the continuation was disturbed: %+v", last.Delegated)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("the delegated implement no longer asks the person: %+v", got.Decision)
	}
	for _, h := range got.History {
		if h.Kind == factoryRestartRecoveryKind || h.Kind == factoryAttestationKind {
			t.Fatalf("the factory recovered a delegated implement: %+v", h)
		}
	}
}

// restartedStoppingDelegatedItem journals a stop over a delegated turn from an
// earlier boot, whose child projection still reports a child running.
func restartedStoppingDelegatedItem(t *testing.T, s *FactoryStore, now time.Time, boot string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "restart-stopping", "restart stopping"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "restart-stopping-turn", created.Version, json.RawMessage(`{"stopping":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "stopping"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{{AgentID: "agent-s1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{{
			ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Worker: &dst.Workers[0], ExpectedBase: "base", BootID: boot, CreatedAt: now,
			Delegated: &FactoryDelegatedTurn{
				EffectID: "op1", WorkerID: "agent-s1", SessionID: "s1", ParentTurnID: "turn:1",
				ChildIDs: []int64{7}, ContinuationID: "cont-1", State: factoryDelegatedDispatched,
			},
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func countEvents(item FactoryItem, kind string) int {
	n := 0
	for _, h := range item.History {
		if h.Kind == kind {
			n++
		}
	}
	return n
}

// TestStopDelegatedAfterRestartRuntimeAbsent: a stopping delegated turn whose
// runtime is gone settles as abandoned by the restart, parks the absent worker and
// reaches stopped, journalling at most one cancellation failure.
func TestStopDelegatedAfterRestartRuntimeAbsent(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := restartedStoppingDelegatedItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", AbsentWorkers: []string{"agent-s1"}, ObservedAt: now,
		}},
		boot: "boot-2",
		projection: FactoryChildSession{SessionID: "s1", Known: true,
			Children: []FactoryChild{{SessionID: "s1", ID: 7, Status: "running"}}},
		cancelErr: errors.New("unknown agent"),
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	var last FactoryItem
	for pass := 0; pass < 5; pass++ {
		runTick(t, c)
		last = currentItem(t, s, item.ID)
	}
	if last.State != "stopped" {
		t.Fatalf("the stopping item reached %q, want stopped: %+v", last.State, last.Effects)
	}
	if len(last.Workers) != 1 || !last.Workers[0].Parked {
		t.Fatalf("the absent worker was not parked: %+v", last.Workers)
	}
	if n := countEvents(last, "stop_cancel_children_uncertain"); n > 1 {
		t.Fatalf("cancellation failures = %d, want at most 1", n)
	}
	var effect *FactoryEffect
	for n := range last.Effects {
		if last.Effects[n].ID == "op1" {
			effect = &last.Effects[n]
		}
	}
	if effect == nil || effect.Status != "completed" || effect.Outcome == nil || effect.Outcome.Error != "children abandoned by a restart (boot boot-1)" {
		t.Fatalf("delegated effect = %+v, want the restart abandonment", effect)
	}
}

// TestStopDelegatedAfterRestartRuntimeIdle: the projection does not report the
// children terminal, but the worker's turn is idle, so the restart abandoned
// them and the item still stops.
func TestStopDelegatedAfterRestartRuntimeIdle(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := restartedStoppingDelegatedItem(t, s, now, "boot-1")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
		}},
		boot: "boot-2",
		projection: FactoryChildSession{SessionID: "s1", Known: true,
			Children: []FactoryChild{{SessionID: "s1", ID: 7, Status: "running"}}},
		cancelErr: errors.New("unknown agent"),
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	var last FactoryItem
	for pass := 0; pass < 5; pass++ {
		runTick(t, c)
		last = currentItem(t, s, item.ID)
	}
	if last.State != "stopped" {
		t.Fatalf("the stopping item reached %q, want stopped: %+v", last.State, last.Effects)
	}
	if n := countEvents(last, "stop_cancel_children_uncertain"); n > 1 {
		t.Fatalf("cancellation failures = %d, want at most 1", n)
	}
	if n := fx.cancelCalls(); n != 0 {
		t.Fatalf("the restart cancelled children %d times, want none", n)
	}
}

// TestStopDelegatedSameBootStillWaits: within one boot the stop still waits
// for the projection to report each child terminal, and repeated passes journal
// only one cancellation failure.
func TestStopDelegatedSameBootStillWaits(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := restartedStoppingDelegatedItem(t, s, now, "boot-2")
	fx := &delegatedRecoveryEffects{
		loopEffects: &loopEffects{store: s, observation: FactoryObservation{
			BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
		}},
		boot: "boot-2",
		projection: FactoryChildSession{SessionID: "s1", Known: true,
			Children: []FactoryChild{{SessionID: "s1", ID: 7, Status: "running"}}},
		cancelErr: errors.New("unknown agent"),
	}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.admitAfterRecovery()

	var last FactoryItem
	for pass := 0; pass < 5; pass++ {
		runTick(t, c)
		last = currentItem(t, s, item.ID)
	}
	if last.State != "stopping" {
		t.Fatalf("state = %q, want stopping within one boot", last.State)
	}
	effect := last.Effects[len(last.Effects)-1]
	if effect.Status != "dispatched" {
		t.Fatalf("the effect settled within one boot: %+v", effect)
	}
	if n := fx.cancelCalls(); n == 0 {
		t.Fatal("the children were not cancelled within the boot")
	}
	if n := countEvents(last, "stop_cancel_children_uncertain"); n != 1 {
		t.Fatalf("cancellation failures = %d, want 1 across the passes", n)
	}
}
