package session

import (
	"context"
	"testing"
	"time"

	"marshal/internal/app/config"
)

func newAskState(t *testing.T) *State {
	t.Helper()
	return New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
}

func waitPending(t *testing.T, s *State, not *PendingToolCall) *PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := s.PendingApproval(); p != nil && p != not {
			return p
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no pending approval appeared")
	return nil
}

// An ordinary tool approval occupies the slot; the ask waits for it to clear
// and does not overwrite it.
func TestAskApprovalWaitsForAnOccupiedSlot(t *testing.T) {
	s := newAskState(t)
	ordinary := &PendingToolCall{ID: "call_1", Name: "shell.run", ResponseChan: make(chan UserApprovalDecision, 1)}
	key, err := s.RegisterApproval(context.Background(), ordinary)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		d  UserApprovalDecision
		ok bool
	}
	res := make(chan result, 1)
	go func() {
		d, ok := s.AskApproval(context.Background(), &PendingToolCall{ID: "ask_1", Name: "mcp.x.y"})
		res <- result{d, ok}
	}()
	time.Sleep(3 * askSlotRetry)
	if got := s.PendingApproval(); got != ordinary {
		t.Fatalf("the ask displaced the ordinary approval: pending is %+v", got)
	}
	select {
	case <-res:
		t.Fatal("the ask returned while the slot was held")
	default:
	}
	if _, err := s.ResolveApproval(key, UserApprovalDecision{Approved: true}, nil); err != nil {
		t.Fatal(err)
	}
	s.ClearPrompt(key)
	ask := waitPending(t, s, ordinary)
	if ask.ID != "ask_1" {
		t.Fatalf("pending = %q, want the ask", ask.ID)
	}
	if _, err := s.ResolveApproval(ask.Key, UserApprovalDecision{Approved: true}, nil); err != nil {
		t.Fatal(err)
	}
	if r := <-res; !r.ok || !r.d.Approved {
		t.Fatalf("result = %+v, want an approval", r)
	}
}

// Cancelling while the slot is held returns without an answer.
func TestAskApprovalCancelledWhileWaitingForTheSlot(t *testing.T) {
	s := newAskState(t)
	if _, err := s.RegisterApproval(context.Background(), &PendingToolCall{ID: "call_1", ResponseChan: make(chan UserApprovalDecision, 1)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan bool, 1)
	go func() {
		_, ok := s.AskApproval(ctx, &PendingToolCall{ID: "ask_1"})
		res <- ok
	}()
	time.Sleep(askSlotRetry)
	cancel()
	select {
	case ok := <-res:
		if ok {
			t.Fatal("a cancelled ask reported an answer")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the ask did not return after cancellation")
	}
}
