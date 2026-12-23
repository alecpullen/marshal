package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// parkBusyEffects is the factory's effects double for a park that is refused
// while its worker is busy, then allowed.
type parkBusyEffects struct {
	mu   sync.Mutex
	errs []error
	call int
}

func (f *parkBusyEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{BaseSHA: "base"}, nil
}

func (f *parkBusyEffects) Execute(_ context.Context, _ FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if e.Kind != "park" {
		return FactoryOutcome{}, ErrFactoryRefused
	}
	f.mu.Lock()
	n := f.call
	f.call++
	var err error
	if n < len(f.errs) {
		err = f.errs[n]
	}
	f.mu.Unlock()
	if err != nil {
		return FactoryOutcome{EffectID: e.ID}, fmt.Errorf("%w: park: %w", ErrFactoryUncertain, err)
	}
	return FactoryOutcome{EffectID: e.ID, Confirmed: true}, nil
}

// parkBusyItem journals one item whose newest effect is a dispatched park.
func parkBusyItem(t *testing.T, s *FactoryStore, e FactoryEffect, at time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = "park-busy", "park busy"
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, at)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Update(created.ID, "park-busy-shape", created.Version, json.RawMessage(`{"parkBusy":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: at}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}}
		dst.Effects = []FactoryEffect{e}
		return nil
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestBusyParkIsTriedAgain(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC)
	w := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}
	e := FactoryEffect{ID: "park-1", Kind: "park", Status: "dispatched", WorkerRole: "implementer", Worker: &w, ResumeTo: "review", CreatedAt: at}
	item := parkBusyItem(t, s, e, at)
	historyBefore := len(item.History)
	fx := &parkBusyEffects{errs: []error{errFactoryWorkerBusy, errFactoryWorkerBusy, nil}}
	c := NewFactoryController(s, fx, func() time.Time { return at })
	ctx := context.Background()
	for attempt := 0; attempt < 3; attempt++ {
		got, err := s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := got.Effects[len(got.Effects)-1]
		if attempt > 0 {
			got, err = s.Update(got.ID, fmt.Sprintf("redispatch-%d", attempt), got.Version, json.RawMessage(`{"redispatch":true}`), func(dst *FactoryItem) error {
				dst.Effects[len(dst.Effects)-1].Status = "dispatched"
				return nil
			}, at)
			if err != nil {
				t.Fatal(err)
			}
			last = got.Effects[len(got.Effects)-1]
		}
		if err := c.finishDispatch(ctx, got, last); err != nil {
			t.Fatalf("attempt %d: %v", attempt+1, err)
		}
		got, err = s.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Decision != nil {
			t.Fatalf("attempt %d raised a decision: %+v", attempt+1, got.Decision)
		}
		last = got.Effects[len(got.Effects)-1]
		if attempt < 2 {
			if last.Status != "prepared" {
				t.Fatalf("attempt %d left the park %q, want prepared", attempt+1, last.Status)
			}
			if len(got.History) != historyBefore {
				t.Fatalf("attempt %d wrote history for a refused park: %+v", attempt+1, got.History[historyBefore:])
			}
		} else if last.Status != "completed" {
			t.Fatalf("the allowed park left the step %q, want completed", last.Status)
		}
		for _, h := range got.History {
			if h.Kind == "recovery" {
				t.Fatalf("a busy park tried again raised a recovery event: %+v", h)
			}
		}
	}
}

func TestBusyParkAsksAfterTheLimit(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC)
	w := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}
	e := FactoryEffect{ID: "park-1", Kind: "park", Status: "dispatched", WorkerRole: "implementer", Worker: &w, ResumeTo: "review", CreatedAt: at}
	item := parkBusyItem(t, s, e, at)
	late := at.Add(factoryParkBusyLimit + time.Second)
	fx := &parkBusyEffects{errs: []error{errFactoryWorkerBusy}}
	c := NewFactoryController(s, fx, func() time.Time { return late })
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if err := c.finishDispatch(context.Background(), got, last); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last = got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("a park refused past the limit left the step %q, want uncertain", last.Status)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("a park refused past the limit raised decision %+v, want the recovery question", got.Decision)
	}
}

func TestOtherParkErrorsAreUnchanged(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC)
	w := FactoryWorker{AgentID: "impl", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn"}
	e := FactoryEffect{ID: "park-1", Kind: "park", Status: "dispatched", WorkerRole: "implementer", Worker: &w, ResumeTo: "review", CreatedAt: at}
	item := parkBusyItem(t, s, e, at)
	fx := &parkBusyEffects{errs: []error{errors.New("factory: worker ownership or saved session unconfirmed")}}
	c := NewFactoryController(s, fx, func() time.Time { return at })
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := got.Effects[len(got.Effects)-1]
	if err := c.finishDispatch(context.Background(), got, last); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	last = got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("an ownership refusal left the park %q, want uncertain", last.Status)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("an ownership refusal raised decision %+v, want the recovery question", got.Decision)
	}
}

func TestParkWithAPendingQuestionIsUnchanged(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	params := json.RawMessage(`{"sessionId":"` + sw.w.SessionID + `","questionId":"q-1","questions":[{"question":"Should the guard cover the batch path?","options":[{"label":"Cover it"},{"label":"Leave it"}]}]}`)
	parkWorkerQuestion(sw.f.runtimes[sw.w.AgentID].reg, sw.w.SessionID, "q-1", params)

	err := sw.f.ParkFactoryWorker(ctx, sw.w)
	if err == nil {
		t.Fatal("a worker waiting on a question was parked")
	}
	if !strings.Contains(err.Error(), "the worker is waiting on a question: Should the guard cover the batch path?") {
		t.Fatalf("the refusal does not name the question: %v", err)
	}
	if strings.Contains(err.Error(), "turn is not confirmed idle") {
		t.Fatalf("the refusal still says the turn is not confirmed idle: %v", err)
	}
	if errors.Is(err, errFactoryWorkerBusy) {
		t.Fatalf("the pending-question refusal is treated as a busy park: %v", err)
	}
}

const busyParkReason = "factory effect outcome uncertain: park: factory: turn is not confirmed idle"

func TestCheckAgainSettlesAnUncertainPark(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer"}, busyParkReason, nil)
	got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "prepared" {
		t.Fatalf("the uncertain park is %q, want prepared for the next pass", last.Status)
	}
	if got.Decision != nil {
		t.Fatalf("check again kept the recovery decision: %+v", got.Decision)
	}
	if got.State != "queued" {
		t.Fatalf("state = %q, want queued", got.State)
	}
	if event, ok := cancelHistoryEvent(got, "park_settled", "park-1"); !ok || !strings.Contains(event.Message, "tried again") {
		t.Fatalf("no park_settled entry saying it is tried again: %+v", got.History)
	}
}

func TestCheckAgainKeepsAnUncertainParkWhileBusy(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer"}, busyParkReason, nil)
	obs := cancelIdleObservation()
	obs.TurnIdle = false
	got, _ := cancelReconcileIn(t, s, item, obs)

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("a park of a running worker is %q, want uncertain", last.Status)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question to stand", got.Decision)
	}
	if _, ok := cancelHistoryEvent(got, "park_settled", "park-1"); ok {
		t.Fatalf("a park of a running worker was settled: %+v", got.History)
	}
}

func TestStoppingItemParkIsUnchanged(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := cancelReconcileItem(t, s, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer"}, busyParkReason, func(i *FactoryItem) {
		i.State = "stopping"
	})
	got, _ := cancelReconcileIn(t, s, item, cancelIdleObservation())

	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("a stopping item's park is %q, want uncertain", last.Status)
	}
	if got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("decision = %+v, want the recovery question to stand", got.Decision)
	}
	if _, ok := cancelHistoryEvent(got, "park_settled", "park-1"); ok {
		t.Fatalf("a stopping item's park was settled: %+v", got.History)
	}
	if got.State != "stopping" {
		t.Fatalf("state = %q, want stopping", got.State)
	}
}
