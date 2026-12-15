package acp

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpwire"
)

// turnTestManager builds a TurnManager over a ledger the test owns, so the
// session/turn reads can be driven without a runtime.
func turnTestManager(t *testing.T) (*TurnManager, *turnLedger, *[]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var sent []map[string]any
	tm := NewTurnManager(TurnManagerConfig{
		Lookup: func(string) (*TurnRuntime, bool) { return nil, false },
		Notify: func(method string, params any) error {
			if method != "session/update" {
				return nil
			}
			update, ok := params.(SessionUpdateParams)
			if !ok {
				return nil
			}
			mu.Lock()
			sent = append(sent, update.Update)
			mu.Unlock()
			return nil
		},
	})
	return tm, tm.turns, &sent
}

// TestSessionTurnReportsARunningTurn pins that session/turn names the turn a
// session is running, under the identity it keeps for its whole life.
func TestSessionTurnReportsARunningTurn(t *testing.T) {
	tm, ledger, _ := turnTestManager(t)
	ledger.begin("s1", "turn-7", time.Now(), func() {})

	res, err := tm.Turn(context.Background(), json.RawMessage(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatalf("session/turn: %v", err)
	}
	read, ok := res.(acpwire.TurnReadResult)
	if !ok {
		t.Fatalf("session/turn result = %T, want acpwire.TurnReadResult", res)
	}
	if read.Running == nil {
		t.Fatal("session/turn reported no running turn")
	}
	if read.Running.TurnID != "turn-7" {
		t.Fatalf("running turn id = %q, want turn-7", read.Running.TurnID)
	}
	if read.Running.StartedAt == 0 {
		t.Fatal("running turn has no start time")
	}
	if read.Last != nil {
		t.Fatalf("no turn has finished, yet last = %+v", read.Last)
	}
}

// TestSessionTurnReportsTheLastFinishedTurn pins the second half of the read:
// the last turn to finish, with how it stopped and the position it holds.
func TestSessionTurnReportsTheLastFinishedTurn(t *testing.T) {
	tm, ledger, _ := turnTestManager(t)
	ledger.begin("s1", "turn-8", time.Now(), func() {})
	ledger.end("s1", "turn-8", "end_turn", "all done", 3)

	res, err := tm.Turn(context.Background(), json.RawMessage(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatalf("session/turn: %v", err)
	}
	read := res.(acpwire.TurnReadResult)
	if read.Running != nil {
		t.Fatalf("the turn finished, yet running = %+v", read.Running)
	}
	if read.Last == nil {
		t.Fatal("session/turn reported no finished turn")
	}
	if read.Last.TurnID != "turn-8" {
		t.Fatalf("last turn id = %q, want turn-8", read.Last.TurnID)
	}
	if read.Last.StopReason != "end_turn" {
		t.Fatalf("last stop reason = %q, want end_turn", read.Last.StopReason)
	}
	if read.Last.FinalMessage != "all done" {
		t.Fatalf("last final message = %q, want %q", read.Last.FinalMessage, "all done")
	}
	if read.Last.StackIndex != 3 {
		t.Fatalf("last stack index = %d, want 3", read.Last.StackIndex)
	}
}

// TestTurnEndReachesAConnectionThatDidNotSendThePrompt pins Decision 3: a turn
// that ends after the connection that sent its prompt closed announces its end
// to whichever connection the host serves now, carrying the turn id and stop
// reason.
func TestTurnEndReachesAConnectionThatDidNotSendThePrompt(t *testing.T) {
	promptConn := &Server{}
	otherConn := &Server{}
	var mu sync.Mutex
	var sent []map[string]any
	tm := NewTurnManager(TurnManagerConfig{
		Lookup: func(string) (*TurnRuntime, bool) { return nil, false },
		Notify: func(method string, params any) error {
			if update, ok := params.(SessionUpdateParams); ok && method == "session/update" {
				mu.Lock()
				sent = append(sent, update.Update)
				mu.Unlock()
			}
			return nil
		},
		Origin:    promptConn,
		ConnOwner: func() *Server { return otherConn },
	})

	tm.recordTurnEnd("s1", "turn-9", "end_turn", nil)

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 {
		t.Fatalf("turn-end announcements = %d, want 1: %v", len(sent), sent)
	}
	if got, _ := sent[0]["kind"].(string); got != acpwire.UpdateTurnEnd {
		t.Fatalf("announcement kind = %q, want %q", got, acpwire.UpdateTurnEnd)
	}
	if got, _ := sent[0]["turnId"].(string); got != "turn-9" {
		t.Fatalf("announcement turn id = %q, want turn-9", got)
	}
	if got, _ := sent[0]["stopReason"].(string); got != "end_turn" {
		t.Fatalf("announcement stop reason = %q, want end_turn", got)
	}
}

// TestTurnEndIsQuietOnThePromptsOwnConnection pins the other side of Decision
// 3: the connection that sent the prompt learns the turn ended from the
// session/prompt response it already has, so nothing is announced twice.
func TestTurnEndIsQuietOnThePromptsOwnConnection(t *testing.T) {
	conn := &Server{}
	var mu sync.Mutex
	announcements := 0
	tm := NewTurnManager(TurnManagerConfig{
		Lookup: func(string) (*TurnRuntime, bool) { return nil, false },
		Notify: func(method string, params any) error {
			if update, ok := params.(SessionUpdateParams); ok && method == "session/update" {
				if kind, _ := update.Update["kind"].(string); kind == acpwire.UpdateTurnEnd {
					mu.Lock()
					announcements++
					mu.Unlock()
				}
			}
			return nil
		},
		Origin:    conn,
		ConnOwner: func() *Server { return conn },
	})

	tm.recordTurnEnd("s1", "turn-10", "end_turn", nil)

	mu.Lock()
	defer mu.Unlock()
	if announcements != 0 {
		t.Fatalf("turn-end announcements on the prompt's own connection = %d, want 0", announcements)
	}
}
