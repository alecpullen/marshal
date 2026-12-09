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
