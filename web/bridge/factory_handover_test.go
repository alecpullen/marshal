package bridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryHandOverNeverWaitsOnAPerson walks a park that confirms and the
// resume that follows it: an item that parks one worker and resumes another
// never reads as waiting on a person in between.
func TestFactoryHandOverNeverWaitsOnAPerson(t *testing.T) {
	now := time.Date(2026, 12, 17, 14, 0, 42, 0, time.UTC)
	impl := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", Parked: true}
	stopped := FactoryWorker{AgentID: "stopped", SessionID: "s2", Role: "reviewer"}
	item := loopItem()
	item.State = "needs_input"
	item.Branch = "marshal/factory/" + item.ID
	item.Workers = []FactoryWorker{impl, stopped}
	item.Effects = []FactoryEffect{{
		ID: "park-1", Kind: "park", Status: "uncertain", WorkerRole: "reviewer",
		Worker: &stopped, ResumeTo: "implement", CreatedAt: now.Add(-time.Minute),
	}}
	factoryDecision(&item, "recovery", "park outcome or worker ownership unconfirmed; attestation refused: a runtime is still live for "+stopped.AgentID, now)

	obs := FactoryObservation{
		Workers:         []FactoryWorker{{AgentID: stopped.AgentID, SessionID: stopped.SessionID, Role: "reviewer", SpawnEffectID: stopped.SpawnEffectID, Parked: true}},
		RuntimeKnown:    true,
		TurnIdle:        true,
		ActiveWorkKnown: true,
		WorkIdle:        true,
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "hand-over", created.Version, json.RawMessage(`{"hand-over":true}`), func(dst *FactoryItem) error {
		src := factoryCopy(item)
		src.ID = created.ID
		for n := range src.Effects {
			src.Effects[n].Worker = &src.Workers[1]
		}
		src.Workers[0].AgentID = "impl-" + created.ID
		src.Workers[1].AgentID = "stopped-" + created.ID
		src.Effects[0].Worker = &src.Workers[1]
		obs.Workers[0].AgentID = "stopped-" + created.ID
		*dst = src
		dst.Version = created.Version
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	item = saved
	c := NewFactoryController(s, &recoveryEffects{observation: obs}, func() time.Time { return now })
	api := &factoryAPI{store: s, controller: c}

	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	parked, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if last := parked.Effects[len(parked.Effects)-1]; last.Kind != "park" || last.Status != "completed" {
		t.Fatalf("the park was not confirmed: %+v", parked.Effects)
	}
	if parked.Decision != nil {
		t.Fatalf("the confirmed park left the person's decision: %+v", parked.Decision)
	}
	if parked.State != "queued" {
		t.Fatalf("state = %q, want %q: the item waits on the factory for the whole hand-over", parked.State, "queued")
	}
	if on, _ := c.factoryWaitingOn(parked, now); on == contract.FactoryWaitingPerson {
		t.Fatalf("the item reads as waiting on a person while its park is confirmed: state=%q waitingOn=%q", parked.State, on)
	}
	if st, err := api.Status(context.Background(), item.ID); err == nil && st.WaitingOn == contract.FactoryWaitingPerson {
		t.Fatalf("the status reads waiting on a person between the park and the resume: %+v", st)
	}

	next, e, err := AdvanceFactory(parked, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" {
		t.Fatalf("the derivation = %+v (item state=%q decision=%+v effects=%+v), want the resume the parked implementer continues into", e, next.State, next.Decision, next.Effects)
	}
	if next.State != "implementing" || next.Decision != nil {
		t.Fatalf("the resumed item: state=%q decision=%+v, want the step's own state and no decision", next.State, next.Decision)
	}
	if next.Decision == nil && next.State == "needs_input" {
		t.Fatalf("the item reads as stopped with no decision while it resumes")
	}
	queued, err := s.Update(item.ID, "advance", parked.Version, json.RawMessage(`{"advance":true}`), func(dst *FactoryItem) error {
		*dst = next
		dst.Version = parked.Version
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if on, _ := c.factoryWaitingOn(queued, now); on == contract.FactoryWaitingPerson {
		t.Fatalf("the resumed item reads as waiting on a person: waitingOn=%q state=%q", on, queued.State)
	}
}
