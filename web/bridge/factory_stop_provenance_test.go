package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestStopRecordsActorAndReason proves the stop command journals who asked for
// the pause and why (factory pause and close D4): the entry names the
// principal's provenance and its message carries the person's reason. An MCP
// principal's stop requires a reason, as the other MCP commands do, while the
// Studio's own stop stays admissible without one.
func TestStopRecordsActorAndReason(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	item := runningItem(t, store, "stop-provenance")
	p := &factoryPrincipal{ClientID: "mcp-client", ProjectID: "project-1", Action: factoryCapabilityOperate, RequestID: "stop-1"}
	err := factoryApplyCommandFrom(&item, FactoryCommand{
		RequestID: "stop-1", Kind: "stop", Reason: "pausing to answer the review",
	}, p, true, nil, nil, nil, now)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if item.State != "stopping" {
		t.Fatalf("state = %q, want stopping", item.State)
	}
	var event *FactoryEvent
	for n := len(item.History) - 1; n >= 0; n-- {
		if item.History[n].Kind == "stop_requested" {
			event = &item.History[n]
			break
		}
	}
	if event == nil {
		t.Fatalf("the stop journaled no stop_requested event: %+v", item.History)
	}
	if event.Provenance == nil || event.Provenance.ClientID != "mcp-client" || event.Provenance.Action != factoryCapabilityOperate {
		t.Fatalf("the stop's provenance = %+v, want the MCP principal's", event.Provenance)
	}
	if !strings.Contains(event.Message, "pausing to answer the review") {
		t.Fatalf("the stop's message = %q, without the reason", event.Message)
	}

	// An MCP principal's stop with a blank reason is refused, as the other MCP
	// commands refuse one.
	blank := runningItem(t, store, "stop-blank")
	err = factoryApplyCommandFrom(&blank, FactoryCommand{RequestID: "stop-2", Kind: "stop", Reason: "   "}, p, true, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "needs the person's reason") {
		t.Fatalf("a blank MCP stop = %v, want a conflict naming the reason", err)
	}
	if blank.State != "implementing" {
		t.Fatalf("the refused stop moved the item to %q", blank.State)
	}

	// The Studio's own stop stays admissible without one, and journals that
	// the person paused it.
	studio := runningItem(t, store, "stop-studio")
	if err := factoryApplyCommand(&studio, FactoryCommand{RequestID: "stop-3", Kind: "stop"}, now); err != nil {
		t.Fatalf("a Studio stop without a reason: %v", err)
	}
	if studio.State != "stopping" {
		t.Fatalf("a Studio stop left the item %q, want stopping", studio.State)
	}
	if studio.History[len(studio.History)-1].Kind != "stop_requested" {
		t.Fatalf("a Studio stop journaled %+v, without its stop_requested event", studio.History[len(studio.History)-1])
	}
}

// TestStoppedEventOnSettle proves the settle that lands a stopping item on
// `stopped` journals a `stopped` event, and a `pr_closed` event when its
// delivery pull request was already merged or closed (factory pause and close D4).
func TestStoppedEventOnSettle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 11, 0, 0, 0, time.UTC)

	store := actionStore(t)
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	paused := statusItem(t, store, "stopped-settle", func(dst *FactoryItem) error {
		dst.State = "stopping"
		return nil
	})
	if err := c.scheduleItem(ctx, paused); err != nil {
		t.Fatalf("settle a paused item: %v", err)
	}
	saved, err := store.Get(paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "stopped" {
		t.Fatalf("state = %q, want stopped", saved.State)
	}
	if last := saved.History[len(saved.History)-1]; last.Kind != "stopped" {
		t.Fatalf("the settle journaled %q, want the stopped event", last.Kind)
	}

	closed := statusItem(t, store, "stopped-closed", func(dst *FactoryItem) error {
		dst.State = "stopping"
		dst.PRs = []FactoryPR{{Number: 9, NodeID: "node-9", HeadRef: dst.Branch, BaseRef: "main", State: "merged", HeadSHA: "head", BaseSHA: "base"}}
		return nil
	})
	if err := c.scheduleItem(ctx, closed); err != nil {
		t.Fatalf("settle a paused item whose pull request merged: %v", err)
	}
	saved, err = store.Get(closed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "closed" {
		t.Fatalf("state = %q, want closed", saved.State)
	}
	if last := saved.History[len(saved.History)-1]; last.Kind != "pr_closed" {
		t.Fatalf("the settle journaled %q, want the pr_closed event", last.Kind)
	}
}

// TestFactoryInitiatedStopRecordsCause proves a stop the factory starts with
// no command behind it journals a `stop_requested` entry whose actor is the
// factory and whose message names the cause (factory pause and close D4).
func TestFactoryInitiatedStopRecordsCause(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	item := runningItem(t, actionStore(t), "factory-stop")
	factorySettleClosedRun(&item, "finished before dispatch", now)
	if item.State != "stopping" {
		t.Fatalf("state = %q, want stopping", item.State)
	}
	var event *FactoryEvent
	for n := len(item.History) - 1; n >= 0; n-- {
		if item.History[n].Kind == "stop_requested" {
			event = &item.History[n]
			break
		}
	}
	if event == nil {
		t.Fatalf("the factory's stop journaled no stop_requested event: %+v", item.History)
	}
	if event.Provenance == nil || event.Provenance.Actor == nil || event.Provenance.Actor.Kind != ActorFactory {
		t.Fatalf("the factory's stop provenance = %+v, want actor factory", event.Provenance)
	}
	if !strings.Contains(event.Message, "finished before dispatch") {
		t.Fatalf("the factory's stop message = %q, without the cause", event.Message)
	}
}
