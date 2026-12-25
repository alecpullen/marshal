package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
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
	next, e, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true }, nil)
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
	next, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true }, nil)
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
	next, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true }, nil)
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

func TestUnnamedHoldAdmitsReleaseAndExtend(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorUnidentified}, Reason: "fixing the UI by hand",
	}}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorUnidentified}}
	open := map[string]bool{"set_priority": true, "rank": true, "take_over": true, "link_pr": true, "refresh_pr_evidence": true, "assess_completion": true}
	unnamed := map[string]bool{"release_hold": true, "extend_hold": true}
	for _, kind := range factoryActionKinds {
		err := factoryHoldAdmits(item, FactoryCommand{Kind: kind}, p, now)
		if open[kind] || unnamed[kind] {
			if err != nil {
				t.Errorf("unidentified %s = %v, want it allowed", kind, err)
			}
			continue
		}
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "unidentified holds this item") {
			t.Errorf("unidentified %s = %v, want the owner conflict", kind, err)
		}
	}
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "release_hold"}, nil, now); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "authenticated principal required") {
		t.Errorf("release with no principal = %v, want the authenticated principal refusal", err)
	}
}

func TestUnnamedHoldRefusesNamedCallers(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: &contract.FactoryItemHold{
		ID: "hold-1", State: contract.FactoryHoldInForce,
		Owner: contract.Actor{Kind: contract.ActorUnidentified}, Reason: "fixing the UI by hand",
	}}
	callers := map[string]*factoryPrincipal{
		"agent":  {Actor: contract.Actor{Kind: contract.ActorAgent, Name: "agent-1"}},
		"client": {Actor: contract.Actor{Kind: contract.ActorClient, Name: "laptop"}},
		"person": {Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}},
	}
	for name, p := range callers {
		for _, kind := range []string{"release_hold", "extend_hold"} {
			err := factoryHoldAdmits(item, FactoryCommand{Kind: kind}, p, now)
			if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "unidentified holds this item") {
				t.Errorf("%s %s = %v, want the owner conflict", name, kind, err)
			}
		}
	}
}

func TestUnnamedHoldOwnerKinds(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorUnidentified}}
	cases := []struct {
		name  string
		owner contract.Actor
		want  bool
	}{
		{"unidentified", contract.Actor{Kind: contract.ActorUnidentified}, true},
		{"nameless person", contract.Actor{Kind: contract.ActorPerson}, true},
		{"blank client name", contract.Actor{Kind: contract.ActorClient, Name: "  "}, true},
		{"owner", contract.Actor{Kind: contract.ActorOwner}, false},
		{"factory", contract.Actor{Kind: contract.ActorFactory}, false},
		{"named person", contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, false},
	}
	for _, tc := range cases {
		for _, kind := range []string{"release_hold", "extend_hold"} {
			item := FactoryItem{ID: "i1", State: "implementing", Hold: &contract.FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce, Owner: tc.owner, Reason: "fixing the UI by hand",
			}}
			err := factoryHoldAdmits(item, FactoryCommand{Kind: kind}, p, now)
			if tc.want && err != nil {
				t.Errorf("%s owner %s = %v, want it allowed", tc.name, kind, err)
			}
			if !tc.want && !errors.Is(err, ErrFactoryConflict) {
				t.Errorf("%s owner %s = %v, want the owner conflict", tc.name, kind, err)
			}
		}
	}
}

func TestNamelessOwnerStatusListsReleaseAndExtend(t *testing.T) {
	ctx := context.Background()
	store := actionStore(t)
	item := statusItem(t, store, "hold-nameless-status", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Hold = &contract.FactoryItemHold{
			ID: "hold-1", State: contract.FactoryHoldInForce,
			Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "  "},
			Reason: "fixing the UI by hand", Since: time.Now().UTC(),
		}
		return nil
	})
	api := &factoryAPI{store: store}
	st, ok := api.Statuses(ctx).Statuses[item.ID]
	if !ok {
		t.Fatal("the status route serves no status for the held item")
	}
	listed := map[string]bool{}
	for _, kind := range st.OwnerActions {
		listed[kind] = true
	}
	for _, kind := range []string{"release_hold", "extend_hold"} {
		if !listed[kind] {
			t.Errorf("owner actions = %v, want %s listed", st.OwnerActions, kind)
		}
	}
	for _, kind := range st.Actions {
		if kind == "release_hold" || kind == "extend_hold" {
			t.Errorf("anonymous actions = %v, want neither %s listed", st.Actions, kind)
		}
	}
}

func TestHeldStatusListsWhatAStrangerMayDo(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	asked := now.Add(-25 * time.Hour)
	cases := []struct {
		name   string
		hold   contract.FactoryItemHold
		has    []string
		hasNot []string
	}{
		{
			name: "owned by a person named alice",
			hold: contract.FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce,
				Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
				Reason: "fixing the UI by hand", Since: now,
			},
			has:    []string{"take_over"},
			hasNot: []string{"release_hold", "extend_hold", "stop", "close"},
		},
		{
			name: "owned by a client named laptop",
			hold: contract.FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce,
				Owner:  contract.Actor{Kind: contract.ActorClient, Name: "laptop"},
				Reason: "fixing the UI by hand", Since: now,
			},
			has:    []string{"take_over"},
			hasNot: []string{"release_hold", "extend_hold", "stop", "close"},
		},
		{
			name: "no name",
			hold: contract.FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce,
				Owner:  contract.Actor{Kind: contract.ActorUnidentified},
				Reason: "fixing the UI by hand", Since: now,
			},
			has:    []string{"take_over"},
			hasNot: []string{"release_hold", "extend_hold", "stop", "close"},
		},
		{
			name: "alice's, its owner asked 25 hours ago",
			hold: contract.FactoryItemHold{
				ID: "hold-1", State: contract.FactoryHoldInForce,
				Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
				Reason: "fixing the UI by hand", Since: now, AskedAt: &asked,
			},
			has:    []string{"release_hold", "take_over"},
			hasNot: []string{"extend_hold", "stop", "close"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := actionStore(t)
			item := statusItem(t, store, "hold-status-"+strings.ReplaceAll(tc.name, " ", "-"), func(dst *FactoryItem) error {
				dst.State = "implementing"
				h := tc.hold
				dst.Hold = &h
				return nil
			})
			api := &factoryAPI{store: store, controller: nil}
			// The status route derives at the wall clock when there is no
			// controller, so pin the asked time relative to this test's now.
			st, ok := api.Statuses(ctx).Statuses[item.ID]
			if !ok {
				t.Fatal("the status route serves no status for the held item")
			}
			listed := map[string]bool{}
			for _, kind := range st.Actions {
				listed[kind] = true
			}
			for _, kind := range tc.has {
				if !listed[kind] {
					t.Errorf("actions = %v, want %s listed", st.Actions, kind)
				}
			}
			for _, kind := range tc.hasNot {
				if listed[kind] {
					t.Errorf("actions = %v, want %s not listed", st.Actions, kind)
				}
			}
		})
	}
}

func TestNamedHoldRefusesUnidentifiedCaller(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "i1", State: "implementing", Hold: heldFact()}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorUnidentified}}
	for _, kind := range []string{"release_hold", "extend_hold"} {
		err := factoryHoldAdmits(item, FactoryCommand{Kind: kind}, p, now)
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "alice holds this item") {
			t.Errorf("unidentified %s = %v, want the owner conflict", kind, err)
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
	first, _, err := deriveFactoryEffect(nil, item, observed, now, func(string, string) bool { return true }, nil)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}
	second, _, err := deriveFactoryEffect(nil, first, observed, now.Add(15*time.Second), func(string, string) bool { return true }, nil)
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

// TestHeldQueuedItemNeverStarts is the core dispatch-gate property: a held
// queued item whose need is met stays queued with nothing dispatched over
// several scheduler passes and across a store reopen.
func TestHeldQueuedItemNeverStarts(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	clock := &scheduleClock{at: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	f := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, f, clock.now)
	c.admitAfterRecovery()
	need := queueItem(t, c, s, "need", clock.advance(time.Minute))
	need = shapeNeed(t, s, need, "closed", "merged", clock.now())
	dependent := needsDependent(t, c, s, "held", need.ID, clock.advance(time.Minute))
	held, err := c.Command(context.Background(), dependent.ID, FactoryCommand{
		RequestID: "hold-dependent", Kind: "hold", ExpectedVersion: dependent.Version, Reason: "by hand",
	})
	if err != nil {
		t.Fatalf("hold: %v", err)
	}
	if held.Hold == nil || held.Hold.State != contract.FactoryHoldInForce {
		t.Fatalf("hold = %+v, want in force on a queued item", held.Hold)
	}
	queuedOnly := func(store *FactoryStore, what string) {
		t.Helper()
		got, err := store.Get(dependent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "queued" {
			t.Fatalf("%s: held queued item moved to %q", what, got.State)
		}
		if len(got.Effects) != 0 || len(got.Workers) != 0 {
			t.Fatalf("%s: held queued item started work: effects=%+v workers=%+v", what, got.Effects, got.Workers)
		}
		if got.Hold == nil {
			t.Fatalf("%s: held queued item lost its hold", what)
		}
	}
	for pass := 0; pass < 3; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatalf("pass %d: %v", pass, err)
		}
		queuedOnly(s, "in memory")
		clock.advance(time.Minute)
	}
	if err := c.Quiesce(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	replayed, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopen the store: %v", err)
	}
	defer replayed.Close()
	f2 := &loopEffects{store: replayed, observation: FactoryObservation{BaseSHA: "base"}}
	c2 := NewFactoryController(replayed, f2, clock.now)
	defer c2.Quiesce()
	c2.admitAfterRecovery()
	for pass := 0; pass < 3; pass++ {
		if err := c2.tick(context.Background()); err != nil {
			t.Fatalf("reopened pass %d: %v", pass, err)
		}
		queuedOnly(replayed, "after a store reopen")
		clock.advance(time.Minute)
	}
	if kinds := f2.kinds(); len(kinds) != 0 {
		t.Fatalf("a held queued item ran effects after a reopen: %v", kinds)
	}
}

// cancelRecordingEffects is the controller's effects double for a hold that
// stops the running step: it records the cancellation the way the fleet does
// and otherwise behaves as loopEffects.
type cancelRecordingEffects struct {
	*loopEffects
	mu       sync.Mutex
	canceled []string
}

func (f *cancelRecordingEffects) Cancel(_ context.Context, item FactoryItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, item.ID)
	return nil
}

func (f *cancelRecordingEffects) cancels() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.canceled...)
}

// TestHoldStopStepParks proves the hold command with StopStep cancels the
// running turn as a stop does, and that the scheduler then parks the worker and
// makes the hold in force without touching the item's state.
func TestHoldStopStepParks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	store := actionStore(t)
	w := FactoryWorker{AgentID: "implementer-1", SessionID: "session-1", Role: "implementer"}
	item := statusItem(t, store, "hold-stop-step", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Worker: &w}}
		return nil
	})
	f := &cancelRecordingEffects{loopEffects: &loopEffects{store: store, observation: FactoryObservation{
		BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
	}}}
	clock := &scheduleClock{at: now}
	c := NewFactoryController(store, f, clock.now)
	defer c.Quiesce()

	held, err := c.Command(ctx, item.ID, FactoryCommand{
		RequestID: "hold-stop", Kind: "hold", ExpectedVersion: item.Version,
		Reason: "by hand", Hold: &contract.FactoryHoldCommand{StopStep: true},
	})
	if err != nil {
		t.Fatalf("hold with stopStep: %v", err)
	}
	if got := f.cancels(); len(got) != 1 || got[0] != item.ID {
		t.Fatalf("cancel = %v, want the running turn cancelled once", got)
	}
	if held.Hold == nil || held.Hold.State != contract.FactoryHoldTaking {
		t.Fatalf("hold = %+v, want taking while the step settles", held.Hold)
	}
	if held.State != "implementing" {
		t.Fatalf("hold moved the item to %q", held.State)
	}

	// The cancelled step settles: the next pass parks the worker, and the pass
	// after makes the hold in force.
	settled, err := store.Update(item.ID, "op1-settled", held.Version, json.RawMessage(`{"settle":"op1"}`), func(dst *FactoryItem) error {
		dst.Effects[0].Status = "completed"
		dst.Effects[0].Outcome = &FactoryOutcome{EffectID: "op1", Confirmed: true}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatalf("settle the cancelled step: %v", err)
	}
	if err := c.scheduleItem(ctx, settled); err != nil {
		t.Fatalf("schedule after the cancel: %v", err)
	}
	parked, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(parked.Workers) != 1 || !parked.Workers[0].Parked {
		t.Fatalf("hold with stopStep did not park the worker: %+v", parked.Workers)
	}
	if parked.State != "implementing" {
		t.Fatalf("the hold parking pass moved the item to %q", parked.State)
	}
	for pass := 0; pass < 3 && parked.Hold != nil && parked.Hold.State == contract.FactoryHoldTaking; pass++ {
		clock.advance(time.Minute)
		if err := c.scheduleItem(ctx, parked); err != nil {
			t.Fatalf("settle hold taking, pass %d: %v", pass, err)
		}
		parked, err = store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if parked.Hold == nil || parked.Hold.State != contract.FactoryHoldInForce {
		t.Fatalf("hold never became in force: %+v", parked.Hold)
	}
}

// TestHoldOnStoppingItemClearedOnSettle proves a hold taken while a stop is
// settling does not outlive the item: the settle's closed branches clear it.
func TestHoldOnStoppingItemClearedOnSettle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	store := actionStore(t)
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	item := statusItem(t, store, "stopping-held", func(dst *FactoryItem) error {
		dst.State = "stopping"
		dst.PRs = []FactoryPR{{Number: 9, NodeID: "node-9", HeadRef: dst.Branch, BaseRef: "main", State: "merged", HeadSHA: "head", BaseSHA: "base"}}
		dst.Hold = &contract.FactoryItemHold{
			ID: "hold-1", State: contract.FactoryHoldInForce,
			Owner:  contract.Actor{Kind: contract.ActorPerson, Name: "alice"},
			Reason: "by hand", Since: now,
		}
		return nil
	})
	if err := c.scheduleItem(ctx, item); err != nil {
		t.Fatalf("settle a held stopping item: %v", err)
	}
	saved, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "closed" {
		t.Fatalf("state = %q, want closed", saved.State)
	}
	if saved.Hold != nil {
		t.Fatalf("a terminal item kept the hold %+v", saved.Hold)
	}
}

// TestHeldDraftEditGate proves the replacement path a draft edit takes refuses
// everyone but the owner while the draft is held, and lets the owner edit on.
func TestHeldDraftEditGate(t *testing.T) {
	s := submissionStore(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	draft := joinableDraft(t, s, "held-draft", now)
	c := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	owner := factoryPrincipal{
		Actor:    contract.Actor{Kind: contract.ActorPerson, Name: "sam"},
		ClientID: "client-sam", ProjectID: "project-1", Action: factoryCapabilityEditDraft,
	}
	held, err := c.CommandAuthorized(context.Background(), draft.ID, FactoryCommand{
		RequestID: "hold-draft", Kind: "hold", ExpectedVersion: draft.Version, Reason: "by hand",
	}, owner)
	if err != nil {
		t.Fatalf("hold the draft: %v", err)
	}
	if held.Hold == nil || held.Hold.Owner.Name != "sam" {
		t.Fatalf("hold = %+v, want sam's hold", held.Hold)
	}

	edit := func(id, requestID, title string, p factoryPrincipal) (FactoryItem, error) {
		req := held.Draft
		req.RequestID = requestID
		req.SubmissionID = ""
		req.Title = title
		return s.ReplaceDraft(draft.ID, requestID, held.Version, req, req, nil, p, now)
	}
	other := factoryPrincipal{
		Actor:    contract.Actor{Kind: contract.ActorPerson, Name: "bob"},
		ClientID: "client-bob", ProjectID: "project-1", Action: factoryCapabilityEditDraft,
	}
	if _, err := edit(draft.ID, "edit-other", "rewritten", other); !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "sam holds this item") {
		t.Fatalf("another's edit of a held draft = %v, want the owner-naming conflict", err)
	}
	owner.RequestID = "edit-own"
	edited, err := edit(draft.ID, "edit-own", "renamed", owner)
	if err != nil {
		t.Fatalf("the owner's edit of a held draft = %v, want it allowed", err)
	}
	if edited.Title != "renamed" {
		t.Fatalf("owner's edit left the title %q", edited.Title)
	}
}
