package bridge

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

// turnTestRegistry is a registry over an in-process transport whose
// session/turn result a test states.
func turnTestRegistry(t *testing.T, turn json.RawMessage, onRequest func(string) error) (*Registry, *Child) {
	t.Helper()
	tr := &captureTransport{results: map[string]json.RawMessage{}}
	if turn != nil {
		tr.results["session/turn"] = turn
	}
	tr.onRequest = onRequest
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r.track("s-1", AgentPath("/tmp/work"))
	return r, c
}

func TestRegistryCountsATurnRunningAtReattach(t *testing.T) {
	r, _ := turnTestRegistry(t, json.RawMessage(`{"running":{"turnId":"turn-7","startedAt":1700000000000}}`), nil)
	var mu sync.Mutex
	var events []map[string]any
	r.OnEvent = func(_ string, payload any) {
		if m, ok := payload.(map[string]any); ok && m["type"] == "turn_resumed" {
			mu.Lock()
			events = append(events, m)
			mu.Unlock()
		}
	}
	r.resumeAll()

	info, ok := r.Sessions()["s-1"]
	if !ok || !info.Busy {
		t.Fatalf("session after reattach = %+v, want busy for the turn the agent kept running", info)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 || events[0]["turnId"] != "turn-7" {
		t.Fatalf("turn_resumed events = %+v, want one naming turn-7", events)
	}
}

func TestRegistryEndsTheTurnOnItsTurnEndUpdate(t *testing.T) {
	r, c := turnTestRegistry(t, nil, nil)
	var mu sync.Mutex
	var ended []map[string]any
	r.OnEvent = func(_ string, payload any) {
		if m, ok := payload.(map[string]any); ok && m["type"] == "turn_end" {
			mu.Lock()
			ended = append(ended, m)
			mu.Unlock()
		}
	}
	r.adoptTurn("s-1")
	if !r.Sessions()["s-1"].Busy {
		t.Fatal("session not busy after adoptTurn")
	}
	c.OnNotification("session/update", json.RawMessage(`{"sessionId":"s-1","update":{"kind":"turn_end","turnId":"turn-7","stopReason":"end_turn"}}`))

	info, _ := r.Sessions()["s-1"]
	if info.Busy {
		t.Fatalf("session still busy after its turn-end update: %+v", info)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ended) != 1 || ended[0]["stopReason"] != "end_turn" {
		t.Fatalf("turn_end events = %+v, want one end_turn", ended)
	}
}

func TestRegistryIgnoresTurnEndForItsOwnPrompt(t *testing.T) {
	r, c := turnTestRegistry(t, nil, nil)
	r.beginTurn("s-1")
	// A turn the bridge prompted ends through the prompt's response, not an
	// update: one arriving here must not clear the session early.
	c.OnNotification("session/update", json.RawMessage(`{"sessionId":"s-1","update":{"kind":"turn_end","turnId":"turn-7","stopReason":"end_turn"}}`))
	if info, _ := r.Sessions()["s-1"]; !info.Busy {
		t.Fatalf("session cleared by an end update for its own prompt: %+v", info)
	}
}

func TestApprovalPendingAtRestartIsShownAgainAndCanBeAnswered(t *testing.T) {
	release := make(chan struct{})
	r, _ := turnTestRegistry(t, json.RawMessage(`{"running":{"turnId":"turn-7"}}`), func(method string) error {
		if method == "session/resume" {
			<-release
		}
		return nil
	})
	var mu sync.Mutex
	var asked []map[string]any
	r.OnEvent = func(_ string, payload any) {
		if m, ok := payload.(map[string]any); ok && m["type"] == "permission_request" {
			mu.Lock()
			asked = append(asked, m)
			mu.Unlock()
		}
	}
	done := make(chan struct{})
	go func() { r.resumeAll(); close(done) }()

	// Wait until the reattach window is open, which is when the agent re-sends
	// the ask it held across the hangup.
	deadline := time.Now().Add(2 * time.Second)
	for !r.sessionReattaching("s-1") {
		if time.Now().After(deadline) {
			t.Fatal("registry never entered its reattach window")
		}
		time.Sleep(time.Millisecond)
	}

	resCh := make(chan any, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := r.handleChildRequest(context.Background(), "session/request_permission", json.RawMessage(`{"sessionId":"s-1","toolCallId":"tc-held","toolName":"shell"}`))
		resCh <- res
		errCh <- err
	}()

	deadline = time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		shown := len(asked) > 0
		mu.Unlock()
		if shown {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the re-raised approval was never shown")
		}
		time.Sleep(time.Millisecond)
	}
	if got := r.Pending("s-1"); got != "approval" {
		t.Fatalf("Pending = %q, want approval while the re-raised ask waits", got)
	}
	if err := r.ResolvePermission("", "tc-held", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case res := <-resCh:
		m, _ := res.(map[string]any)
		if m["approved"] != true {
			t.Fatalf("re-raised approval result = %+v, want approved", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the re-raised ask was never settled")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("handleChildRequest: %v", err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("resumeAll did not finish")
	}
}
