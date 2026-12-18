package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestFactoryStopClearsTheDecision is factory-polish R2: a stop sets `stopping`
// and clears the decision it was answering in the same apply, and an item that is
// stopping (or stopped, closed or discarded) takes no decision answer — so a
// stopping item cannot retry or answer a decision it no longer asks and undo its
// own stop.
func TestFactoryStopClearsTheDecision(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	item := questionItem(t, store, "stop-clears-the-decision")
	if before := factoryAdmittedActions(item, nil, nil, now); !factoryActionOffered(before, "retry") || !factoryActionOffered(before, "answer") {
		t.Fatalf("the fixture admits %v, without the decision answers it is about", before)
	}

	stopped, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "stop-it", Kind: "stop", ExpectedVersion: item.Version,
	})
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if stopped.State != "stopping" {
		t.Fatalf("state = %q, want stopping", stopped.State)
	}
	if stopped.Decision != nil {
		t.Fatalf("stop left decision %+v, want none", stopped.Decision)
	}
	actions := factoryAdmittedActions(stopped, nil, nil, now)
	for _, kind := range []string{"retry", "answer", "accept", "drop_need", "adopt_head"} {
		if factoryActionOffered(actions, kind) {
			t.Fatalf("a stopping item offers %s: %v", kind, actions)
		}
	}

	// A journal written before the stop cleared the decision: the state guard
	// still refuses the answer and names the state.
	probe := stopped
	probe.Decision = &FactoryDecision{ID: "decision-" + probe.ID, Kind: "question", Reason: "which approach?"}
	err = factoryApplyCommandFrom(&probe, FactoryCommand{
		RequestID: "retry-stopping", Kind: "retry", DecisionID: probe.Decision.ID, Reason: "retry", AdditionalRounds: 1,
	}, nil, true, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a retry on a stopping item = %v, want a conflict", err)
	}
	if !strings.Contains(err.Error(), "stopping") {
		t.Fatalf("the refusal is %q, which does not name the state", err)
	}
	if probe.State != "stopping" || probe.Decision == nil {
		t.Fatalf("the refused retry changed the item: state=%q decision=%+v", probe.State, probe.Decision)
	}
}
