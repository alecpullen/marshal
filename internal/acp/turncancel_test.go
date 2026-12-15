package acp

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestCancelFromAnotherConnectionStopsTheTurnAndRecordsCancelled covers the
// reattach case: a session/cancel that arrives on a connection which did not
// send the prompt reaches the turn through the host's ledger. It must do what a
// cancel on the turn's own connection does — stop the commands attached to it
// and mark it client-cancelled — so the finished turn, and the ledger's last
// entry the turn-end announcement is built from, carry "cancelled" rather than
// an empty reason (fast restart, R2 decision 3).
func TestCancelFromAnotherConnectionStopsTheTurnAndRecordsCancelled(t *testing.T) {
	ledger := newTurnLedger()
	origin := &TurnManager{turns: ledger}
	stopped := false
	slot := &activeTurn{}
	slot.cancel = func() { stopped = true }
	// The ledger records the same closure runTurn records for a real turn.
	origin.recordTurnBegin("s1", "turn-1", time.Now(), func() { origin.cancelTurn(slot) })

	other := &TurnManager{turns: ledger, activeTurns: map[string]*activeTurn{}}
	if _, err := other.Cancel(context.Background(), json.RawMessage(`{"sessionId":"s1"}`)); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if !stopped {
		t.Fatal("the cross-connection cancel never reached the turn")
	}
	if !slot.clientCancelled.Load() {
		t.Fatal("the cross-connection cancel did not mark the turn client-cancelled")
	}
	res, err := resultOrError(nil, slot)
	if err != nil {
		t.Fatalf("resultOrError: %v", err)
	}
	if reason := turnStopReason(res); reason != "cancelled" {
		t.Fatalf("stop reason = %q, want cancelled", reason)
	}
}
