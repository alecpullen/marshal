package bridge

import (
	"errors"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func heldFact() *contract.FactoryItemHold {
	return &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "fixing the UI by hand", Since: time.Now().UTC(),
	}
}

func TestHoldRefusalNamesOwner(t *testing.T) {
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact()}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	err := factoryHoldAdmits(item, FactoryCommand{Kind: "close", Reason: "done"}, p)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("another person's close = %v, want a conflict", err)
	}
	if !strings.Contains(err.Error(), "alice holds this item: fixing the UI by hand. Take it over to act on it") {
		t.Fatalf("refusal = %q, want the owner and reason", err)
	}
	owner := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "close", Reason: "done"}, owner); err != nil {
		t.Fatalf("owner's close = %v, want it allowed", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "retry", Reason: "again"}, owner); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "Release the hold first") {
		t.Fatalf("owner's retry = %v, want the release refusal", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "take_over", Reason: "taking over"}, p); err != nil {
		t.Fatalf("take over = %v, want it open to anyone", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "close"}, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("no principal = %v, want a conflict", err)
	}
}

func TestNamelessOwnerMatchesNobody(t *testing.T) {
	nameless := contract.FactoryItemHold{Owner: contract.Actor{Kind: contract.ActorPerson}}
	if factoryHoldOwnedBy(nameless, contract.Actor{Kind: contract.ActorPerson}) {
		t.Fatal("a nameless owner matched a nameless caller")
	}
	unidentified := contract.FactoryItemHold{Owner: contract.Actor{Kind: contract.ActorUnidentified}}
	if factoryHoldOwnedBy(unidentified, contract.Actor{Kind: contract.ActorUnidentified}) {
		t.Fatal("an unidentified owner matched an unidentified caller")
	}
	machine := contract.FactoryItemHold{Owner: contract.Actor{Kind: contract.ActorOwner}}
	if !factoryHoldOwnedBy(machine, contract.Actor{Kind: contract.ActorOwner}) {
		t.Fatal("the machine's owner did not match itself")
	}
}

func TestStopWorkerRefusedWhenHeldByAnother(t *testing.T) {
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact()}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	err := factoryHoldAdmits(item, FactoryCommand{Kind: "stop_worker", Reason: "stuck"}, p)
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "alice holds this item") {
		t.Fatalf("stop_worker by another = %v, want the owner conflict", err)
	}
}

func TestHeldItemPushIsRecordedNotAdopted(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact(),
		PRs: []FactoryPR{{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "old", State: "open"}}}
	observed := FactoryObservation{PR: &FactoryPR{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "new", State: "open"}}
	next, e, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true })
	if err != nil || e != nil {
		t.Fatalf("derive = effect %+v err %v, want no effect", e, err)
	}
	if next.PRs[0].HeadSHA != "old" {
		t.Fatalf("held item adopted head %q", next.PRs[0].HeadSHA)
	}
	if next.Hold == nil || next.Hold.PushedAt == nil || !next.Hold.PushedAt.Equal(now) {
		t.Fatalf("hold pushed at = %+v, want %v", next.Hold, now)
	}
	if len(next.History) == 0 || next.History[len(next.History)-1].Kind != "hold_pushed" {
		t.Fatalf("history = %+v, want hold_pushed", next.History)
	}
}

func TestHeldItemRaisesNoDecision(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact(),
		PRs: []FactoryPR{{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "old", State: "open"}}}
	observed := FactoryObservation{PR: &FactoryPR{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "rewritten", State: "open"}}
	next, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true })
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if next.Decision != nil {
		t.Fatalf("held item raised decision %+v", next.Decision)
	}
}

func TestHeldReadyItemStaysPut(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "ready", Hold: heldFact(),
		PRs: []FactoryPR{{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "aaaa", State: "open"}}}
	observed := FactoryObservation{PR: &FactoryPR{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "aaaa", State: "open"}}
	next, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true })
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	if next.State != "ready" {
		t.Fatalf("held ready item moved to %q", next.State)
	}
}

func TestHoldWaitsForRunningStep(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing",
		Effects: []FactoryEffect{{ID: "e1", Kind: "implement", Status: "dispatched"}}}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "by hand"}, p, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	if item.Hold == nil || item.Hold.State != contract.FactoryHoldTaking {
		t.Fatalf("hold = %+v, want taking while a step runs", item.Hold)
	}
}

func TestNeedOnHeldItemWaits(t *testing.T) {
	need := FactoryItem{ID: "n", State: "ready", Hold: heldFact()}
	if got := factoryNeedStateOf(need, true); got != factoryNeedWaiting {
		t.Fatalf("held ready need = %v, want waiting", got)
	}
	if got := factoryNeedStateOf(FactoryItem{ID: "n", State: "stopped", Hold: heldFact()}, true); got != factoryNeedWaiting {
		t.Fatalf("held stopped need = %v, want waiting", got)
	}
}

func TestHeldReadyItemDoesNotSatisfyNeed(t *testing.T) {
	need := FactoryItem{ID: "n", State: "ready", Hold: heldFact(),
		Rounds: []FactoryRound{{Number: 1, HeadSHA: "h"}}}
	if factoryNeedStartSatisfied(need) {
		t.Fatal("a held ready need satisfied the early-start gate")
	}
}

func TestHeldStoppedNeedDoesNotFail(t *testing.T) {
	need := FactoryItem{ID: "n", State: "closed", Hold: heldFact()}
	if got := factoryNeedStateOf(need, true); got == factoryNeedFailed {
		t.Fatal("a held closed need failed its dependent")
	}
}
