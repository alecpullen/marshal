package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// parkedResumeItem is a factory item whose implementer was parked and whose
// next effect resumes it, as a delivery-PR conflict derives: the worker row is
// parked, the agent record is parked and has no runtime, and the resume is
// prepared. The fleet's agent is re-owned by the stored item so Observe and the
// fresh resume both match it.
func parkedResumeItem(t *testing.T, signalErr error) (*Fleet, *FactoryStore, FactoryItem, FactoryWorker) {
	t.Helper()
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), signalErr)
	f.git = nil // the retained checkout is a fixture, not a repository
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatal(err)
	}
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
	parked := w
	parked.Parked = true
	i, err = s.Update(i.ID, "prepare-resume", i.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "repairing"
		dst.Approvals = loopItem().Approvals
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{parked}
		dst.Effects = []FactoryEffect{
			{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", Worker: &w, ResumeTo: "implement", Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
			{ID: "resume-1", Kind: "resume", Status: "prepared", WorkerRole: "implementer", Worker: &parked},
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return f, s, i, parked
}

// parkedResumeEffects is the production effects over the fleet, with the
// forge pinned to a fake that reports the item's draft PR so the observation
// carries no forge error a real repository would not have.
func parkedResumeEffects(f *Fleet, i FactoryItem) FactoryEffects {
	fx := NewFactoryEffects(f).(*factoryEffects)
	forge := newRacingFactoryForge(FactoryPR{Number: 1, NodeID: "node", HeadRef: i.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"})
	fx.openForge = openForgeWith(forge, forge)
	return fx
}

// errNoStop is a runtime stop the fleet cannot confirm.
var errNoStop = errors.New("stop failed")

// failingLoad answers session/load the way the live box did when the saved
// session was gone.
func failingLoad(signalErr error) func(Agent) (*Child, error) {
	return func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{errs: map[string]*rpcError{"session/load": {Code: -32603, Message: "internal error"}}, signalErr: signalErr}}, nil
	}
}

// TestFactoryAttestationReleasesAParkedWorkerWhoseResumeFailed drives the
// deadlock the live box hit end to end through the real fleet: a parked
// implementer, a resume whose saved session cannot be restored (so the effect
// goes uncertain and the runtime it started is stopped), a "check again" that
// cannot settle it, and then the operator's attestation. The attestation must
// be accepted — the worker is parked and no runtime is live, which the fully
// parked idle shortcut must not be mistaken for — and the retry it allows must
// reach the fresh resume on the retained checkout, leaving the worker live and
// unparked so the next implement prompt can own it.
func TestFactoryAttestationReleasesAParkedWorkerWhoseResumeFailed(t *testing.T) {
	ctx := context.Background()
	f, s, i, parked := parkedResumeItem(t, nil)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)

	f.newRuntime = failingLoad(nil)
	if err := c.dispatch(ctx, i, i.Effects[len(i.Effects)-1]); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(i.ID)
	if last := got.Effects[len(got.Effects)-1]; last.Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("failed resume was not left uncertain: effect=%+v decision=%+v", last, got.Decision)
	}
	if _, err := f.runtimeForAgent(parked.AgentID); err == nil {
		t.Fatal("the failed resume left its runtime live")
	}
	if a, _ := f.ws.Agent(parked.AgentID); !a.FactoryParked {
		t.Fatal("the failed resume unparked the worker")
	}

	// "Check again" has nothing that settles a resume it cannot see.
	got, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "check", ExpectedVersion: got.Version})
	if err != nil || got.State != "recovering" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("check again: state=%s decision=%+v err=%v", got.State, got.Decision, err)
	}

	got, err = c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: got.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + parked.AgentID + " has stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if !factoryLastAttested(got) {
		t.Fatalf("attestation ignored: effect=%+v decision=%+v", got.Effects[len(got.Effects)-1], got.Decision)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || got.Decision.Reason != "Previous worker stopped; retry requires additional allowance" || got.State != "needs_input" {
		t.Fatalf("attested item: state=%s decision=%+v", got.State, got.Decision)
	}

	got, err = c.Command(ctx, i.ID, FactoryCommand{Kind: "retry", RequestID: "retry", ExpectedVersion: got.Version, DecisionID: got.Decision.ID, AdditionalRounds: 1, Reason: "continue on the retained checkout"})
	if err != nil {
		t.Fatal(err)
	}
	resume := got.Effects[len(got.Effects)-1]
	if resume.Kind != "resume" || resume.Status != "prepared" || !factoryFreshResume(got, resume) {
		t.Fatalf("retry did not prepare a fresh resume: %+v", got.Effects)
	}
	// The resume a retry derives ends the wait its park began, and journals it
	// exactly as the resume a tick derives does (spec §3.3).
	resumed := false
	for _, ev := range got.History {
		if ev.Kind == "resumed_after_waiting" && ev.EffectID == resume.ID && ev.Message == "implement" {
			resumed = true
		}
	}
	if !resumed {
		t.Fatalf("the retry's resume was not journalled as resumed_after_waiting: %+v", got.History)
	}

	// Only ResumeFactoryWorkerFresh opens a new session: Fleet.Resume would load
	// the saved one, which this runtime refuses.
	tr := &captureTransport{errs: map[string]*rpcError{"session/load": {Code: -32603, Message: "internal error"}}, results: map[string]json.RawMessage{"session/new": json.RawMessage(`{"sessionId":"s-fresh"}`)}}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	if err := c.dispatch(ctx, got, resume); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	var methods []string
	for _, frame := range tr.seen {
		methods = append(methods, frame.method)
	}
	tr.mu.Unlock()
	if !strings.Contains(strings.Join(methods, ","), "session/new") || strings.Contains(strings.Join(methods, ","), "session/load") {
		t.Fatalf("the retry did not take the fresh resume: %v", methods)
	}
	got, _ = s.Get(i.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.ID != resume.ID || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" {
		t.Fatalf("fresh resume did not complete: %+v", last)
	}
	if w := got.Workers[0]; w.Parked || w.SessionID != "s-fresh" {
		t.Fatalf("item worker after fresh resume: %+v", w)
	}
	a, _ := f.ws.Agent(parked.AgentID)
	if a.FactoryParked || a.SessionID != "s-fresh" {
		t.Fatalf("agent after fresh resume is still parked or on the lost session: %+v", a)
	}
	if _, err := f.runtimeForAgent(parked.AgentID); err != nil {
		t.Fatalf("fresh resume left no live runtime: %v", err)
	}
	// The worker is now the item's live implementer, which is what the next
	// implement prompt and Observe both require.
	obs, err := newFactoryWorkers(f).Observe(ctx, got)
	if err != nil || len(obs.Workers) != 1 || obs.Workers[0].Parked || len(obs.LiveRuntimes) != 1 {
		t.Fatalf("observation after fresh resume: %+v %v", obs, err)
	}
}

// TestFactoryAttestationRefusedWhileAParkedWorkerRuntimeIsLive pins the other
// half: a resume whose runtime stop could not be confirmed leaves a runtime in
// the fleet while the worker is still recorded parked. The attestation must be
// refused there, and the decision must say why instead of repeating the
// recovery message unchanged.
func TestFactoryAttestationRefusedWhileAParkedWorkerRuntimeIsLive(t *testing.T) {
	ctx := context.Background()
	f, s, i, parked := parkedResumeItem(t, nil)
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
	f.newRuntime = failingLoad(errNoStop)
	if err := c.dispatch(ctx, i, i.Effects[len(i.Effects)-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runtimeForAgent(parked.AgentID); err != nil {
		t.Fatalf("fixture: the unconfirmed stop removed the runtime: %v", err)
	}
	got, _ := s.Get(i.ID)
	got, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: got.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + parked.AgentID + " has stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if factoryLastAttested(got) || got.Effects[len(got.Effects)-1].Status != "uncertain" {
		t.Fatalf("attestation accepted over a live runtime: %+v", got.Effects[len(got.Effects)-1])
	}
	want := "attestation refused: a runtime is still live for " + parked.AgentID
	if got.Decision == nil || got.Decision.Kind != "recovery" || !strings.Contains(got.Decision.Reason, want) {
		t.Fatalf("decision does not say why the attestation was refused: %+v", got.Decision)
	}
}
