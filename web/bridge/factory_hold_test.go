package bridge

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// holdTestItem is an item with a delivery pull request and a parked worker, so a
// hold taken on it is in force and records the pull request's head.
func holdTestItem(t *testing.T) FactoryItem {
	t.Helper()
	s := actionStore(t)
	return statusItem(t, s, "hold-test", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.PRs = []FactoryPR{{Number: 7, NodeID: "node-7", HeadRef: dst.Branch, BaseRef: "main", HeadSHA: "aaaa", State: "open"}}
		dst.Workers = actionWorker(*dst)
		return nil
	})
}

func TestHoldRecordsOwnerReasonAndHead(t *testing.T) {
	item := holdTestItem(t)
	beforeState := item.State
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	cmd := FactoryCommand{Kind: "hold", Reason: "finishing the UI by hand"}
	if err := factoryApplyCommandFrom(&item, cmd, p, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	h := item.Hold
	if h == nil {
		t.Fatal("hold recorded no hold")
	}
	if h.Owner != p.Actor {
		t.Fatalf("hold owner = %+v, want %+v", h.Owner, p.Actor)
	}
	if h.Reason != cmd.Reason {
		t.Fatalf("hold reason = %q, want %q", h.Reason, cmd.Reason)
	}
	if !h.Since.Equal(now) {
		t.Fatalf("hold since = %v, want %v", h.Since, now)
	}
	if h.Head != "aaaa" {
		t.Fatalf("hold head = %q, want the pull request's head", h.Head)
	}
	if h.State != contract.FactoryHoldInForce {
		t.Fatalf("hold state = %q, want in_force for a parked worker", h.State)
	}
	if h.ID == "" {
		t.Fatal("hold recorded no id")
	}
	if item.State != beforeState {
		t.Fatalf("hold changed the item's state to %q", item.State)
	}
	if len(item.History) == 0 || item.History[len(item.History)-1].Kind != "held" {
		t.Fatalf("history = %+v, want a held entry", item.History)
	}
}

func TestHoldRefusedWhenHeld(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "first"}, p, true, nil, nil, nil, now); err != nil {
		t.Fatalf("first hold: %v", err)
	}
	first := *item.Hold
	err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "second"}, p, true, nil, nil, nil, now.Add(time.Minute))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a second hold = %v, want a conflict", err)
	}
	if item.Hold == nil || item.Hold.ID != first.ID || item.Hold.Reason != first.Reason {
		t.Fatalf("the refused second hold changed the hold: %+v", item.Hold)
	}
}

func TestHoldNeedsReason(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "   "}, p, true, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a hold with no reason = %v, want a conflict", err)
	}
	if item.Hold != nil {
		t.Fatalf("a hold with no reason was recorded: %+v", item.Hold)
	}
}

func TestAgentHoldGetsAnEndTime(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	p := &factoryPrincipal{
		Actor:    contract.Actor{Kind: contract.ActorAgent, Name: "session-1"},
		ActorFor: "sam",
	}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "working on it"}, p, true, nil, nil, nil, now); err != nil {
		t.Fatalf("agent hold: %v", err)
	}
	h := item.Hold
	if h == nil || h.Until == nil {
		t.Fatalf("agent hold = %+v, want an end time", h)
	}
	if want := now.Add(24 * time.Hour); !h.Until.Equal(want) {
		t.Fatalf("agent hold until = %v, want %v", h.Until, want)
	}
	if h.For != "sam" {
		t.Fatalf("agent hold for = %q, want sam", h.For)
	}
}

func TestTakeOverNamesBoth(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "fixing the UI"}, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	first := *item.Hold
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	cmd := FactoryCommand{Kind: "take_over", Reason: "taking the UI over", Hold: &FactoryHoldCommand{HoldID: first.ID}}
	if err := factoryApplyCommandFrom(&item, cmd, bob, true, nil, nil, nil, now.Add(time.Minute)); err != nil {
		t.Fatalf("take over: %v", err)
	}
	h := item.Hold
	if h == nil || h.Owner != bob.Actor {
		t.Fatalf("hold owner = %+v, want bob", h.Owner)
	}
	if h.Head != first.Head || !h.Since.Equal(first.Since) {
		t.Fatalf("take over changed head or since: %+v", h)
	}
	if len(item.History) == 0 {
		t.Fatal("take over wrote no history")
	}
	ev := item.History[len(item.History)-1]
	if ev.Kind != "hold_taken_over" || !strings.Contains(ev.Message, "alice") || !strings.Contains(ev.Message, "bob") || !strings.Contains(ev.Message, cmd.Reason) {
		t.Fatalf("history = %+v, want both owners and the reason", ev)
	}
}

func TestTakeOverStaleHoldRefused(t *testing.T) {
	item := holdTestItem(t)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	alice := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}}
	if err := factoryApplyCommandFrom(&item, FactoryCommand{Kind: "hold", Reason: "fixing the UI"}, alice, true, nil, nil, nil, now); err != nil {
		t.Fatalf("hold: %v", err)
	}
	bob := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "bob"}}
	cmd := FactoryCommand{Kind: "take_over", Reason: "taking over", Hold: &FactoryHoldCommand{HoldID: "hold-from-before"}}
	err := factoryApplyCommandFrom(&item, cmd, bob, true, nil, nil, nil, now.Add(time.Minute))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a stale take over = %v, want a conflict", err)
	}
	if item.Hold == nil || item.Hold.Owner != alice.Actor {
		t.Fatalf("the stale take over changed the hold owner: %+v", item.Hold)
	}
}

func TestHoldReplaysFromJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	store, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "hold-replay", func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Workers = actionWorker(*dst)
		return nil
	})
	controller := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	p := &factoryPrincipal{
		ClientID: "client-1", ProjectID: item.ProjectRoot, Action: "factory.operate",
		RequestID: "hold-command", Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"},
	}
	cmd := FactoryCommand{RequestID: "hold-command", Kind: "hold", ExpectedVersion: item.Version, Reason: "finishing the UI by hand"}
	first, err := controller.command(context.Background(), item.ID, cmd, p)
	if err != nil {
		t.Fatalf("hold: %v", err)
	}
	if first.Hold == nil {
		t.Fatal("the hold recorded no hold")
	}
	second, err := controller.command(context.Background(), item.ID, cmd, p)
	if err != nil {
		t.Fatalf("replayed hold: %v", err)
	}
	if second.Version != first.Version || second.Hold == nil || second.Hold.ID != first.Hold.ID {
		t.Fatalf("replay = version %d hold %+v, want version %d hold %+v", second.Version, second.Hold, first.Version, first.Hold)
	}
	if len(second.History) != len(first.History) {
		t.Fatalf("replay appended history: %d entries, want %d", len(second.History), len(first.History))
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Get(item.ID)
	if err != nil {
		t.Fatalf("reopen item: %v", err)
	}
	if got.Hold == nil || got.Hold.ID != first.Hold.ID || got.Hold.Reason != cmd.Reason {
		t.Fatalf("reopened hold = %+v, want %+v", got.Hold, first.Hold)
	}
}
