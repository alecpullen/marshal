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
	err := factoryHoldAdmits(item, FactoryCommand{Kind: "close", Reason: "done"}, p, time.Now())
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("another person's close = %v, want a conflict", err)
	}
	if !strings.Contains(err.Error(), "alice holds this item: fixing the UI by hand. Take it over to act on it") {
		t.Fatalf("refusal = %q, want the owner and reason", err)
	}
	owner := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "close", Reason: "done"}, owner, time.Now()); err != nil {
		t.Fatalf("owner's close = %v, want it allowed", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "retry", Reason: "again"}, owner, time.Now()); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "Release the hold first") {
		t.Fatalf("owner's retry = %v, want the release refusal", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "take_over", Reason: "taking over"}, p, time.Now()); err != nil {
		t.Fatalf("take over = %v, want it open to anyone", err)
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "close"}, nil, time.Now()); !errors.Is(err, ErrFactoryConflict) {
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
	err := factoryHoldAdmits(item, FactoryCommand{Kind: "stop_worker", Reason: "stuck"}, p, time.Now())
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
	need := FactoryItem{ID: "n", State: "stopped", Hold: heldFact()}
	if got := factoryNeedStateOf(need, true); got != factoryNeedWaiting {
		t.Fatalf("a held paused need = %v, want waiting", got)
	}
}

func TestTakeOverOfExpiredHoldAllowed(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	item.Hold = &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
		Reason: "fixing the UI by hand", Since: now.Add(-2 * time.Hour), Until: &past,
	}
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	cmd := FactoryCommand{Kind: "take_over", Reason: "taking the UI over", Hold: &FactoryHoldCommand{HoldID: "hold-1"}}
	if err := factoryApplyCommandFrom(&item, cmd, bob, true, nil, nil, nil, now); err != nil {
		t.Fatalf("take over of an expired hold: %v", err)
	}
	if item.Hold == nil || item.Hold.Owner != bob.Actor {
		t.Fatalf("hold owner = %+v, want bob", item.Hold)
	}
	if item.Hold.Until != nil {
		t.Fatalf("take over kept the expired end time %v", item.Hold.Until)
	}
}

func TestAgentHoldCapAndPastUntilRefused(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	agent := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorAgent, Name: "session-1"}}
	past := now.Add(-time.Minute)
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "working", Hold: &FactoryHoldCommand{Until: &past}}, agent, true, nil, nil, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a hold ending in the past = %v, want a conflict", err)
	}
	tooFar := now.Add(25 * time.Hour)
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "working", Hold: &FactoryHoldCommand{Until: &tooFar}}, agent, true, nil, nil, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a 25-hour agent hold = %v, want a conflict", err)
	}
	item = holdTestItem(t)
	ok := now.Add(12 * time.Hour)
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "working", Hold: &FactoryHoldCommand{Until: &ok}}, agent, true, nil, nil, nil, now); err != nil {
		t.Fatalf("a 12-hour agent hold: %v", err)
	}
	if item.Hold == nil || item.Hold.Until == nil || !item.Hold.Until.Equal(ok) {
		t.Fatalf("agent hold until = %+v, want %v", item.Hold, ok)
	}
}

func TestExtendHoldOwnerOnly(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "fixing the UI"}, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	id := item.Hold.ID
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	until := now.Add(2 * time.Hour)
	cmd := FactoryCommand{Kind: "extend_hold", Reason: "more time", Hold: &FactoryHoldCommand{HoldID: id, Until: &until}}
	if err := factoryApplyCommandFrom(&item, cmd, bob, true, nil, nil, nil, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("extend by another = %v, want a conflict", err)
	}
	if err := factoryApplyCommandFrom(&item, cmd, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("extend by owner: %v", err)
	}
	if item.Hold == nil || item.Hold.Until == nil || !item.Hold.Until.Equal(until) || item.Hold.AskedAt != nil {
		t.Fatalf("extended hold = %+v, want until %v and no asked time", item.Hold, until)
	}
}

func TestCloseAndDiscardEndHold(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	item := holdTestItem(t)
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "by hand"}, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	item.State = "ready"
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "close", Reason: "done"}, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	if item.State != "closed" || item.Hold != nil {
		t.Fatalf("closed item = state %q hold %+v, want closed and no hold", item.State, item.Hold)
	}

	s := actionStore(t)
	draft := statusItem(t, s, "held-draft", func(dst *FactoryItem) error {
		dst.Hold = heldFact()
		return nil
	})
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	req := FactoryDiscardRequest{RequestID: "discard-held", Items: []FactoryDiscardItem{{ID: draft.ID, ExpectedVersion: draft.Version}}}
	if _, err := s.Discard(req, bob, now); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "alice holds this item") {
		t.Fatalf("discard by another = %v, want the owner conflict", err)
	}
	discarded, err := s.Discard(req, alice, now)
	if err != nil {
		t.Fatalf("discard by owner: %v", err)
	}
	if len(discarded) != 1 || discarded[0].State != "discarded" || discarded[0].Hold != nil {
		t.Fatalf("discarded = %+v, want discarded with no hold", discarded)
	}
}

func TestHeldWaitingOn(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	q := &factoryQueueContext{}
	for _, state := range []string{"draft", "queued", "needs_input", "stopped", "ready", "implementing"} {
		item := FactoryItem{ID: "i", State: state, Hold: heldFact(), UpdatedAt: now}
		got, _ := q.waitingOn(item, now)
		if got != contract.FactoryWaitingHeld {
			t.Fatalf("held %s waitingOn = %q, want held", state, got)
		}
	}
	closed := FactoryItem{ID: "i", State: "closed", Hold: heldFact()}
	if got, _ := q.waitingOn(closed, now); got == contract.FactoryWaitingHeld {
		t.Fatal("a closed item with a stale hold reported held")
	}
}

func TestHeldActionsGateEveryKind(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact()}
	owner := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	other := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	agent := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorAgent, Name: "agent-1"}}
	nameless := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson}}
	open := map[string]bool{"set_priority": true, "rank": true, "take_over": true, "link_pr": true, "refresh_pr_evidence": true, "assess_completion": true}
	starts := map[string]bool{"retry": true, "recover": true, "approve": true, "accept": true, "soft_start": true}
	for _, kind := range factoryActionKinds {
		cmd := FactoryCommand{Kind: kind}
		if open[kind] {
			for name, p := range map[string]*factoryPrincipal{"nil": nil, "owner": owner, "other": other, "agent": agent, "nameless": nameless} {
				if err := factoryHoldAdmits(item, cmd, p, now); err != nil {
					t.Errorf("%s by %s = %v, want it open to all", kind, name, err)
				}
			}
			continue
		}
		if starts[kind] {
			if err := factoryHoldAdmits(item, cmd, owner, now); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "Release the hold first") {
				t.Errorf("owner %s = %v, want the release refusal", kind, err)
			}
		} else if err := factoryHoldAdmits(item, cmd, owner, now); err != nil {
			t.Errorf("owner %s = %v, want it allowed", kind, err)
		}
		if err := factoryHoldAdmits(item, cmd, nil, now); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "authenticated principal required") {
			t.Errorf("%s with no principal = %v, want the authenticated principal refusal", kind, err)
		}
		for name, p := range map[string]*factoryPrincipal{"other": other, "agent": agent, "nameless": nameless} {
			if err := factoryHoldAdmits(item, cmd, p, now); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "alice holds this item") {
				t.Errorf("%s by %s = %v, want the owner conflict", kind, name, err)
			}
		}
	}
}

func TestUnnamedStudioHoldIsUnidentified(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "by hand"}, nil, true, nil, nil, nil, now); err != nil {
		t.Fatalf("unnamed hold: %v", err)
	}
	if item.Hold == nil || item.Hold.Owner.Kind != contract.ActorUnidentified {
		t.Fatalf("unnamed hold owner = %+v, want unidentified", item.Hold)
	}
}

func TestHeldPushRecordedOncePerHead(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact(),
		PRs: []FactoryPR{{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "old", State: "open"}}}
	observed := FactoryObservation{PR: &FactoryPR{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "new", State: "open"}}
	first, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true })
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	second, _, err := deriveFactoryEffect(nil, first, observed, now.Add(15*time.Second), func(string, string) bool { return true })
	if err != nil {
		t.Fatalf("second derive: %v", err)
	}
	if len(second.History) != len(first.History) {
		t.Fatalf("the same moved head was journalled twice: %+v", second.History)
	}
}

func TestMCPTakeOverFromPersonNeedsReceipt(t *testing.T) {
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact()}
	commands := []FactoryCommand{{Kind: "take_over"}}
	if !factoryActTakeOverNeedsReceipt([]FactoryItem{item}, commands) {
		t.Fatal("take over from a person did not require a receipt")
	}
	if factoryActTakeOverNeedsReceipt([]FactoryItem{item}, []FactoryCommand{{Kind: "set_priority"}}) {
		t.Fatal("set_priority was mistaken for taking over a person's hold")
	}
	other := item
	other.Hold = &contract.FactoryItemHold{ID: "hold-2", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorAgent, Name: "agent-1"}, Reason: "working"}
	if factoryActTakeOverNeedsReceipt([]FactoryItem{other}, commands) {
		t.Fatal("take over from an agent required a receipt")
	}
}

func TestHeldItemMergedOnForgeClearsHold(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact(),
		PRs: []FactoryPR{{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "aaaa", State: "open"}}}
	factoryBeginClosure(&item, FactoryPR{Number: 7, NodeID: "n7", HeadRef: "b", BaseRef: "main", HeadSHA: "aaaa", State: "merged"}, now)
	if item.Hold != nil {
		t.Fatalf("a merge on the forge left the hold %+v", item.Hold)
	}
}
