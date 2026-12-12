package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// settledWorkerItem is the item the live box stranded after a daemon restart:
// the implement effect completed (its report was rejected, so the item asked
// for a decision), the implementer is recorded as running, and its host
// process is gone with the old daemon. The item says "recovering" because the
// restart's reconcile could not confirm the worker. runtimeLive keeps the
// worker's runtime in the fleet, for the refusal.
func settledWorkerItem(t *testing.T, runtimeLive bool) (*Fleet, *FactoryStore, FactoryItem, FactoryWorker, string) {
	t.Helper()
	work := json.RawMessage(`{}`)
	if runtimeLive {
		// A runtime that cannot say whether it has work left: unconfirmed.
		work = json.RawMessage(`{"unknown":true}`)
	}
	f, w, _, root := parkedFixture(t, work, nil)
	f.git = nil // the retained checkout is a fixture, not a repository
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !runtimeLive {
		f.mu.Lock()
		delete(f.runtimes, w.AgentID)
		delete(f.sessionAgent, w.SessionID)
		f.mu.Unlock()
		f.slots.release()
	}
	// The worker's process is gone with the old daemon and cannot be brought
	// back: a restart restores an idle host worker's saved session, but here
	// the runtime does not start, so the restore fails, keeps the checkout and
	// leaves the item on its recovery decision (factory_restart_reattach_test.go
	// covers the restore that succeeds). The tests that go on to a fresh resume
	// install a runtime that does start.
	f.newRuntime = func(Agent) (*Child, error) { return nil, errors.New("the host worker's runtime cannot be started") }
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.ws.Agent(w.AgentID)
	a.FactoryItemID = i.ID
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	i, err = s.Update(i.ID, "stranded", i.Version, json.RawMessage(`{"kind":"stranded"}`), func(dst *FactoryItem) error {
		dst.State = "recovering"
		dst.Approvals = loopItem().Approvals
		dst.Grants = loopItem().Grants
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl-1", BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base",
				Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, Report: &FactoryReport{OperationID: "impl-1", Outcome: "bogus"}}},
		}
		factoryDecision(dst, "recovery", "previous worker or detached work remains unconfirmed: "+w.AgentID, now)
		dst.State = "recovering"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return f, s, i, w, root
}

// TestFactoryAttestationReleasesAWorkerBetweenSteps drives the deadlock the
// live box hit: the last effect completed, so the attestation had nothing to
// settle and was ignored, while reattach cannot bring a host worker back and
// the worker stayed unconfirmed forever. The attestation must be honoured, keep
// the completed implement's real outcome, leave the checkout alone, and let the
// operator's retry reach a fresh session on it that continues into the publish
// the item was about to take.
func TestFactoryAttestationReleasesAWorkerBetweenSteps(t *testing.T) {
	ctx := context.Background()
	f, s, i, w, root := settledWorkerItem(t, false)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	// Check again settles nothing: the worker is unconfirmed.
	got, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "check", ExpectedVersion: i.Version})
	if err != nil || got.State != "recovering" || got.Decision == nil || got.Decision.Kind != "recovery" || !strings.Contains(got.Decision.Reason, "unconfirmed: "+w.AgentID) {
		t.Fatalf("check again: state=%s decision=%+v err=%v", got.State, got.Decision, err)
	}
	implement := got.Effects[0]

	got, err = c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: got.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + w.AgentID + " has stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || got.Decision.Reason != "Previous worker stopped; retry requires additional allowance" || got.State != "needs_input" {
		t.Fatalf("attestation ignored: state=%s decision=%+v", got.State, got.Decision)
	}
	if !factoryLastAttested(got) || len(got.Effects) != 2 {
		t.Fatalf("attestation not journalled as an effect after the completed one: %+v", got.Effects)
	}
	// The implement's real outcome is not rewritten as the attestation.
	if !bytes.Equal(mustJSON(t, got.Effects[0]), mustJSON(t, implement)) {
		t.Fatalf("the completed implement effect was rewritten: %s", mustJSON(t, got.Effects[0]))
	}
	if park := got.Effects[1]; park.Kind != "park" || park.Status != "completed" || park.ResumeTo != "publish" || park.Worker == nil || park.Worker.AgentID != w.AgentID {
		t.Fatalf("attestation effect: %+v", park)
	}
	if !got.Workers[0].Parked {
		t.Fatalf("the released worker is still recorded running: %+v", got.Workers[0])
	}

	// A restart before the retry must not undo the attestation.
	if err := c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(i.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || got.State != "needs_input" {
		t.Fatalf("a restart after the attestation re-opened the recovery: state=%s decision=%+v", got.State, got.Decision)
	}

	got, err = c.Command(ctx, i.ID, FactoryCommand{Kind: "retry", RequestID: "retry", ExpectedVersion: got.Version, DecisionID: got.Decision.ID, AdditionalRounds: 1, Reason: "continue on the retained checkout"})
	if err != nil {
		t.Fatal(err)
	}
	resume := got.Effects[len(got.Effects)-1]
	if resume.Kind != "resume" || resume.Status != "prepared" || !factoryFreshResume(got, resume) || resume.Worker == nil || resume.Worker.AgentID != w.AgentID {
		t.Fatalf("retry did not prepare a fresh resume: %+v", got.Effects)
	}

	tr := &captureTransport{results: map[string]json.RawMessage{"session/new": json.RawMessage(`{"sessionId":"s-fresh"}`)}}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := c.dispatch(ctx, got, resume); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(i.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.ID != resume.ID || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" {
		t.Fatalf("fresh resume did not complete: %+v", last)
	}
	if got.Workers[0].Parked || got.Workers[0].SessionID != "s-fresh" {
		t.Fatalf("worker after the fresh resume: %+v", got.Workers[0])
	}
	if _, err := f.runtimeForAgent(w.AgentID); err != nil {
		t.Fatalf("fresh resume left no runtime: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Fatalf("the worker's checkout did not survive: %v", err)
	}

	// The item moves on, and does not come back to "unconfirmed". The step it
	// continues into is the publish of the commits the worker kept.
	if got.Decision != nil || got.State == "recovering" {
		t.Fatalf("item after the fresh resume: state=%s decision=%+v", got.State, got.Decision)
	}
	next, e, err := AdvanceFactory(got, FactoryObservation{BaseSHA: "base"}, time.Now())
	if err != nil || e == nil || e.Kind != "publish" {
		t.Fatalf("next step after the fresh resume: %+v err=%v state=%s", e, err, next.State)
	}
}

// TestFactoryAttestationRefusedWhileASettledWorkerRuntimeIsLive keeps the
// safety the attestation always had: it stands in for evidence the bridge
// cannot read, so it is refused where the bridge holds evidence against it, and
// the decision says why.
func TestFactoryAttestationRefusedWhileASettledWorkerRuntimeIsLive(t *testing.T) {
	ctx := context.Background()
	f, s, i, w, _ := settledWorkerItem(t, true)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	got, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: i.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + w.AgentID + " has stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if factoryLastAttested(got) || len(got.Effects) != 1 || got.Workers[0].Parked {
		t.Fatalf("attestation accepted over a live runtime: effects=%+v workers=%+v", got.Effects, got.Workers)
	}
	want := "attestation refused: a runtime is still live for " + w.AgentID
	if got.Decision == nil || got.Decision.Kind != "recovery" || got.State != "recovering" || !strings.Contains(got.Decision.Reason, want) {
		t.Fatalf("decision does not say why the attestation was refused: state=%s decision=%+v", got.State, got.Decision)
	}
	if _, err := f.runtimeForAgent(w.AgentID); err != nil {
		t.Fatalf("a refused attestation touched the live runtime: %v", err)
	}
}

// TestFactoryAttestationMustNameTheSettledWorker keeps the operator honest: an
// attestation whose reason does not name the worker is rejected before it is
// journalled, and the item is exactly as it was.
func TestFactoryAttestationMustNameTheSettledWorker(t *testing.T) {
	ctx := context.Background()
	f, s, i, _, _ := settledWorkerItem(t, false)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	_, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: i.Version, ConfirmPreviousWorkerStopped: true, Reason: "the worker has stopped"})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("an attestation that does not name the worker: err=%v", err)
	}
	got, _ := s.Get(i.ID)
	if got.Version != i.Version || factoryLastAttested(got) || len(got.Effects) != 1 || got.Workers[0].Parked {
		t.Fatalf("a rejected attestation changed the item: %+v", got)
	}
}

// reviewInFlightItem journals a review that was dispatched to a reviewer whose
// process the daemon lost, with no report and nothing else outstanding.
func reviewInFlightItem(t *testing.T, s *FactoryStore, now time.Time) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "attest-review", "attest review"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	reviewer := FactoryWorker{AgentID: "rev-1", SessionID: "s2", Role: "reviewer", SpawnEffectID: "spawn-reviewer"}
	saved, err := s.Update(created.ID, "review-in-flight", created.Version, json.RawMessage(`{"review":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5, At: now}}
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{reviewer}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl-1", BaseSHA: "base", HeadSHA: "head"}}
		dst.Effects = []FactoryEffect{
			{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
				Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree", Report: &FactoryReport{OperationID: "impl-1", Outcome: "complete"}}},
			{ID: "rev-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
				Worker: &reviewer, ExpectedHead: "head", ExpectedBase: "base"},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved, reviewer
}

// TestAttestInFlightReviewParksReviewerAndRetryResumesReview covers an operator
// attesting that the worker behind an interrupted review stopped.
//
// The attestation is journalled as the park it stands for: the reviewer is
// parked, so the reconcile pass stops asking after a runtime the person has
// accounted for, and the interrupted review is the step the retry resumes.
func TestAttestInFlightReviewParksReviewerAndRetryResumesReview(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	req.RequestID = "attest-review-create"
	item, reviewer := reviewInFlightItem(t, s, now)
	_ = req
	f := &loopEffects{store: s, observation: FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, ObservedAt: now,
	}}
	c := NewFactoryController(s, f, func() time.Time { return now })
	c.admitAfterRecovery()

	reason := "worker " + reviewer.AgentID + " stopped: the operator stopped it"
	attested, err := c.reconcile(context.Background(), item, true, reason)
	if err != nil {
		t.Fatal(err)
	}
	last := attested.Effects[len(attested.Effects)-1]
	if last.Status != "completed" || last.ResumeTo != "review" {
		t.Fatalf("the attestation left %s (resumeTo %q), want the interrupted review resumed", last.Status, last.ResumeTo)
	}
	if last.Worker == nil || last.Worker.AgentID != reviewer.AgentID || last.Worker.Role != "reviewer" {
		t.Fatalf("the attestation named %+v, want the reviewer", last.Worker)
	}
	if len(attested.Workers) != 1 || !attested.Workers[0].Parked {
		t.Fatalf("the attested reviewer was left live: %+v", attested.Workers)
	}
	// The pass that follows asks nothing new of the parked reviewer.
	settled, err := c.reconcile(context.Background(), attested, true, reason)
	if err != nil {
		t.Fatal(err)
	}
	if settled.Decision == nil || settled.Decision.Kind != "worker_failed" {
		t.Fatalf("the decision after the attestation: %+v", settled.Decision)
	}
	if settled.Version != attested.Version {
		t.Fatalf("the parked reviewer was asked after again: version %d→%d", attested.Version, settled.Version)
	}

	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-1", ExpectedVersion: settled.Version, Kind: "retry",
		DecisionID: settled.Decision.ID, Reason: "the reviewer is gone; resume it", AdditionalRounds: 1,
	})
	if err != nil {
		t.Fatalf("retry of the attested review: %v", err)
	}
	resume := retried.Effects[len(retried.Effects)-1]
	if resume.Kind != "resume" || resume.WorkerRole != "reviewer" {
		t.Fatalf("the retry journalled %s/%s, want a resume of the reviewer", resume.Kind, resume.WorkerRole)
	}
	if resume.Worker == nil || resume.Worker.AgentID != reviewer.AgentID {
		t.Fatalf("the retry resumes %+v, want the attested reviewer", resume.Worker)
	}
	// Ticking: the resume runs on the kept session, and the step it hands on to
	// is the review the attestation interrupted.
	c.tick(context.Background())
	done := tickUntil(t, c, s, item.ID, func(i FactoryItem) bool { return len(i.Effects) > 2 })
	derived := done.Effects[len(done.Effects)-1]
	if derived.Kind != "review" || derived.WorkerRole != "reviewer" {
		t.Fatalf("the resumed reviewer continues into %s/%s, want the review", derived.Kind, derived.WorkerRole)
	}
}
