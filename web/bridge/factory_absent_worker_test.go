package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// absentObservation is what a restart leaves for an unparked worker: nothing
// is known idle because nothing runs, and the registry says the agent is
// interrupted with no runtime.
func absentObservation() FactoryObservation {
	return FactoryObservation{BaseSHA: "base", AbsentWorkers: []string{"implementer"}}
}

// A drain restart left Factory legibility 2 and Factory subagents 3 stopped for
// the person with an implementer recorded active, its agent interrupted, and no
// process or runtime. Retry was refused, and only a manual recover (whose
// reattach brought a runtime back for the controller to park) let it through.
// The controller parks that worker on its own pass.
func TestFactoryRestartedWorkerWithoutRuntimeIsParkedWithoutAPerson(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "restarted")
	f := &waitingParkEffects{store: s, observation: absentObservation()}
	c := NewFactoryController(s, f, time.Now)
	c.admitAfterRecovery()

	// Until the controller has parked it, the refusal says why.
	_, err = c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-early", ExpectedVersion: item.Version, Kind: "retry",
		DecisionID: "decision-1", Reason: "again", AdditionalRounds: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "runtime is gone") {
		t.Fatalf("an early retry = %v, want a refusal that names the lost runtime", err)
	}

	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := parked.Effects[len(parked.Effects)-1]
	if last.Kind != "park" || last.Status != "completed" {
		t.Fatalf("the interrupted worker was left %s/%s, want a completed park", last.Kind, last.Status)
	}
	if !parked.Workers[0].Parked {
		t.Fatalf("the worker is still recorded active: %+v", parked.Workers)
	}
	if parked.Decision == nil || parked.Decision.Kind != "worker_failed" {
		t.Fatalf("the person's decision was lost: %+v", parked.Decision)
	}
	retried, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "retry-1", ExpectedVersion: parked.Version, Kind: "retry",
		DecisionID: "decision-1", Reason: "again", AdditionalRounds: 1,
	})
	if err != nil || retried.Decision != nil {
		t.Fatalf("the retry after the park: %+v err=%v", retried.Decision, err)
	}
}

// A worker in the middle of an effect keeps the recovery handling: whether its
// turn finished is not known, so parking it would hide the question.
func TestFactoryUncertainEffectIsNotParkedOver(t *testing.T) {
	for _, status := range []string{"dispatched", "uncertain"} {
		t.Run(status, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := waitingItem(t, s, "uncertain-"+status)
			item, err = s.Update(item.ID, "uncertain-"+status+"-effect", item.Version, json.RawMessage(`{"effect":"`+status+`"}`), func(dst *FactoryItem) error {
				dst.Effects[len(dst.Effects)-1].Status = status
				dst.Effects[len(dst.Effects)-1].Outcome = nil
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			f := &waitingParkEffects{store: s, observation: absentObservation()}
			c := NewFactoryController(s, f, time.Now)
			c.admitAfterRecovery()
			if err := c.tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			got, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Workers[0].Parked || len(got.Effects) != len(item.Effects) || len(f.kinds()) != 0 {
				t.Fatalf("a %s effect was parked over: workers=%+v effects=%d ran=%v", status, got.Workers, len(got.Effects), f.kinds())
			}
		})
	}
}

// A restart's recover pass must not replace the person's decision with a
// recovery question for a worker that only has no runtime: the decision stands
// and the controller parks the worker.
func TestFactoryRecoverKeepsThePersonsDecisionForAnAbsentWorker(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "recover-absent")
	f := &waitingParkEffects{store: s, observation: absentObservation()}
	c := NewFactoryController(s, f, time.Now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" || got.State != "needs_input" {
		t.Fatalf("recover replaced the person's decision: state=%s decision=%+v", got.State, got.Decision)
	}
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(item.ID)
	if !got.Workers[0].Parked {
		t.Fatalf("the worker was not parked: %+v", got.Workers)
	}
}

// absentFleet is a fleet holding the agent of one unparked implementer and no
// runtime for it: what a daemon restart leaves behind.
func absentFleet(t *testing.T, interrupted bool) (*Fleet, FactoryWorker) {
	t.Helper()
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	delete(f.runtimes, w.AgentID)
	delete(f.sessionAgent, w.SessionID)
	f.slots.release()
	a, _ := f.ws.Agent(w.AgentID)
	a.Interrupted = interrupted
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: &captureTransport{}}, nil }
	return f, w
}

func TestFactoryObservesAnInterruptedWorkerWithoutRuntimeAsAbsent(t *testing.T) {
	f, w := absentFleet(t, true)
	obs, err := newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
	if err != nil {
		t.Fatal(err)
	}
	if len(obs.AbsentWorkers) != 1 || obs.AbsentWorkers[0] != w.AgentID || obs.RuntimeKnown {
		t.Fatalf("observation = %+v, want the worker absent and no runtime known", obs)
	}
	// An agent no restart interrupted that has lost its runtime is not an
	// absent worker: nothing says its process is gone.
	f, w = absentFleet(t, false)
	obs, err = newFactoryWorkers(f).Observe(context.Background(), FactoryItem{ID: "i1", Workers: []FactoryWorker{w}})
	if err != nil || len(obs.AbsentWorkers) != 0 {
		t.Fatalf("a worker that was not interrupted was observed absent: %+v, %v", obs, err)
	}
}

func TestFactoryParksAnInterruptedWorkerWithoutRuntime(t *testing.T) {
	f, w := absentFleet(t, true)
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("an interrupted worker with no runtime was not parked: %v", err)
	}
	a, _ := f.ws.Agent(w.AgentID)
	if !a.FactoryParked || a.SessionID != w.SessionID {
		t.Fatalf("the saved session was not kept parked: %+v", a)
	}
	if n, _ := f.slots.stats(); n != 0 {
		t.Fatalf("parking a worker that held no runtime changed the slots: %d", n)
	}
	// The parked worker resumes from its saved session, as any parked one does.
	f.newRuntime = func(Agent) (*Child, error) {
		return &Child{Transport: &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}}, nil
	}
	if err := f.Resume(context.Background(), w.AgentID); err != nil {
		t.Fatalf("resume of the parked worker: %v", err)
	}

	f, w = absentFleet(t, false)
	if err := f.ParkFactoryWorker(context.Background(), w); err == nil {
		t.Fatal("a worker no restart interrupted was parked with no runtime")
	}
}

// The rule that a worker is absent only when nothing is in flight, stated on
// its own: the scheduler and the tick also skip an item with an effect in
// flight, so the controller-level test above cannot tell which guard held.
func TestFactoryWorkerAbsentRefusesAnEffectInFlight(t *testing.T) {
	w := FactoryWorker{AgentID: "implementer"}
	obs := absentObservation()
	settled := FactoryItem{Workers: []FactoryWorker{w}, Effects: []FactoryEffect{{ID: "e1", Kind: "implement", Status: "completed"}}}
	if !factoryWorkerAbsent(settled, obs, w) {
		t.Fatal("a settled item with an interrupted worker and no runtime was not absent")
	}
	for _, status := range []string{"dispatched", "uncertain"} {
		busy := settled
		busy.Effects = []FactoryEffect{{ID: "e1", Kind: "implement", Status: status}}
		if factoryWorkerAbsent(busy, obs, w) {
			t.Fatalf("a worker was absent over a %s effect", status)
		}
	}
	if factoryWorkerAbsent(FactoryItem{Workers: []FactoryWorker{w}}, obs, w) {
		t.Fatal("a worker was absent on an item that has run nothing")
	}
	other := FactoryObservation{AbsentWorkers: []string{"someone-else"}}
	if factoryWorkerAbsent(settled, other, w) {
		t.Fatal("a worker the observation did not name was absent")
	}
}
