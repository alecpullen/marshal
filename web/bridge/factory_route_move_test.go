package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

// movedRouteItem is an item whose implementer started under approval 1 and whose
// route approval 2 changed before its turn was sent: the provider limited that
// turn, and the worker was parked to run it again. Its steps carry revision 2,
// and its worker revision 1.
func movedRouteItem(latest string) FactoryItem {
	i := loopItem()
	i.State = "implementing"
	first := factoryCopy(i.Approvals[0])
	first.Revision = 1
	first.Config.ImplementerRouting = json.RawMessage(`{"model":"full/model"}`)
	second := factoryCopy(first)
	second.Revision = 2
	second.Config.ImplementerRouting = json.RawMessage(latest)
	i.Approvals = []FactoryApproval{first, second}
	w := FactoryWorker{AgentID: "old", SessionID: "s-old", Role: "implementer", SpawnEffectID: "spawn-old", ApprovalRevision: 1}
	parked := w
	parked.Parked = true
	i.Workers = []FactoryWorker{parked}
	i.Rounds = nil
	i.Effects = []FactoryEffect{
		{ID: "spawn-old", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1},
		{ID: "turn", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 2, Worker: &w,
			Outcome: &FactoryOutcome{Error: "provider \"full\" limited the implement turn"}},
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 2, Worker: &w, ResumeTo: "implement",
			Outcome: &FactoryOutcome{Confirmed: true}},
	}
	return i
}

const movedRoute = `{"model":"open/model"}`

func TestAParkedImplementerOnAChangedRouteIsReplaced(t *testing.T) {
	_, e, err := AdvanceFactory(movedRouteItem(movedRoute), FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "implementer" || e.ApprovalRevision != 2 {
		t.Fatalf("effect = %+v, want a new implementer under revision 2", e)
	}
}

func TestAParkedImplementerOnTheSameRouteIsResumed(t *testing.T) {
	_, e, err := AdvanceFactory(movedRouteItem(`{"model":"full/model"}`), FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" || e.WorkerRole != "implementer" {
		t.Fatalf("effect = %+v, want the same implementer resumed", e)
	}
}

// A worker started under the latest approval is on the new route already.
func TestAnImplementerStartedOnTheNewRouteIsResumed(t *testing.T) {
	i := movedRouteItem(movedRoute)
	i.Workers[0].ApprovalRevision = 2
	_, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "resume" {
		t.Fatalf("effect = %+v, want the implementer resumed", e)
	}
}

// A restack needs the checkout the parked worker holds, so it keeps it.
func TestAChangedRouteDoesNotReplaceAWorkerItsRestackNeeds(t *testing.T) {
	i := movedRouteItem(movedRoute)
	i.Effects[2].ResumeTo = "restack"
	_, e, err := AdvanceFactory(i, FactoryObservation{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if e != nil && e.Kind == "spawn" {
		t.Fatalf("effect = %+v, want no new implementer for a restack", e)
	}
}

func TestALimitedItemStopsWaitingWhenItsRouteChanges(t *testing.T) {
	now := time.Now().UTC()
	wait := func(i FactoryItem) bool {
		c := &FactoryController{now: func() time.Time { return now }}
		c.obs.providerItems = map[string]string{i.ID: "full"}
		c.obs.providers = map[string]*factoryProviderPause{"full": {until: now.Add(time.Hour)}}
		_, _, held := c.providerWait(i)
		return held
	}
	if wait(movedRouteItem(movedRoute)) {
		t.Error("the item still waits for the provider its new route does not use")
	}
	if !wait(movedRouteItem(`{"model":"full/model"}`)) {
		t.Error("the item stopped waiting although its route did not change")
	}

	review := func(route string) FactoryItem {
		i := movedRouteItem(`{"model":"full/model"}`)
		i.State = "reviewing"
		i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"full/model"}`)
		i.Approvals[1].Config.ReviewerRouting = json.RawMessage(route)
		w := FactoryWorker{AgentID: "rev", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-rev", ApprovalRevision: 1, Parked: true}
		i.Workers = append(i.Workers, w)
		i.Effects = append(i.Effects, FactoryEffect{ID: "park-rev", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &w, ResumeTo: "review"})
		return i
	}
	if wait(review(movedRoute)) {
		t.Error("the review still waits for the provider its new route does not use")
	}
	if !wait(review(`{"model":"full/model"}`)) {
		t.Error("the review stopped waiting although its route did not change")
	}
}

func TestAMovedRoundsUnfinishedWorkIsHandedOver(t *testing.T) {
	if from := factoryHandoverFrom(movedRouteItem(movedRoute), "spawn-new"); from == nil || from.AgentID != "old" {
		t.Fatalf("handover from %+v, want the replaced worker", from)
	}
	if from := factoryHandoverFrom(movedRouteItem(`{"model":"full/model"}`), "spawn-new"); from != nil {
		t.Fatalf("handover from %+v on an unchanged route, want none", from)
	}
	finished := movedRouteItem(movedRoute)
	finished.Effects[1].Outcome = &FactoryOutcome{Confirmed: true}
	if from := factoryHandoverFrom(finished, "spawn-new"); from != nil {
		t.Fatalf("handover from %+v after a finished turn, want none", from)
	}
}
