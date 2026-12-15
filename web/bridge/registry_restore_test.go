package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// restoreRegistry is a registry over an in-process transport whose session/turn
// result a test states, with no session tracked yet — the state a runtime is in
// the moment its agent's socket attaches, which is the reattach path (fast
// restart, R2).
func restoreRegistry(t *testing.T, results map[string]json.RawMessage) (*Registry, *captureTransport) {
	t.Helper()
	if results == nil {
		results = map[string]json.RawMessage{}
	}
	tr := &captureTransport{results: results}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	return r, tr
}

// TestRestoreParksAHeldAskBeforeTheSessionIsLoaded covers the deploy-time
// restart: a socket-served agent re-sends the approval it held the moment its
// connection attaches, which is before session/load has tracked the session the
// approval names. Parking it is what keeps the person's answer from being
// settled undisplayed (fast restart, R2 decision 1).
func TestRestoreParksAHeldAskBeforeTheSessionIsLoaded(t *testing.T) {
	r, _ := restoreRegistry(t, nil)
	r.beginRestore("s-restored")

	res := make(chan any, 1)
	go func() {
		out, _ := r.handleChildRequest(context.Background(), "session/request_permission",
			json.RawMessage(`{"sessionId":"s-restored","toolCallId":"tc-held","toolName":"shell"}`))
		res <- out
	}()

	// The ask is parked and reported, not denied.
	deadline := time.Now().Add(2 * time.Second)
	for r.Pending("s-restored") != "approval" {
		if time.Now().After(deadline) {
			t.Fatal("the held approval was denied instead of parked")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-res:
		t.Fatalf("the ask settled as %+v, want it parked until answered", got)
	default:
	}

	if err := r.ResolvePermission("", "tc-held", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case got := <-res:
		m, _ := got.(map[string]any)
		if m["approved"] != true {
			t.Fatalf("the parked ask answered %+v, want approved", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the parked ask was never settled")
	}
}

// TestRestorePicksUpTheTurnThatOutlivedTheDaemon is the same restart's other
// half: the runtime's session is loaded, the restore closes, and the turn the
// agent kept running is counted again so the fleet, the drain and the Studio
// see work in flight (fast restart, R2 decision 4).
func TestRestorePicksUpTheTurnThatOutlivedTheDaemon(t *testing.T) {
	r, _ := restoreRegistry(t, map[string]json.RawMessage{
		"session/turn": json.RawMessage(`{"running":{"turnId":"turn-9","startedAt":1700000000000}}`),
	})
	var events []map[string]any
	r.OnEvent = func(_ string, payload any) {
		if m, ok := payload.(map[string]any); ok && m["type"] == "turn_resumed" {
			events = append(events, m)
		}
	}
	r.beginRestore("s-1")
	r.track("s-1", AgentPath("/tmp/work"))
	r.finishRestore()

	info, ok := r.Sessions()["s-1"]
	if !ok || !info.Busy {
		t.Fatalf("session after restore = %+v, want busy for the turn the agent kept running", info)
	}
	if len(events) != 1 || events[0]["turnId"] != "turn-9" {
		t.Fatalf("turn_resumed events = %+v, want one naming turn-9", events)
	}
}

// TestRestoreDeniesAHeldAskWhoseSessionNeverCameBack: the restore failed to
// load the session, so nothing can answer the approval the agent re-sent.
// Leaving it parked would hide it for good; it is denied, as an ask for an
// untracked session always was.
func TestRestoreDeniesAHeldAskWhoseSessionNeverCameBack(t *testing.T) {
	r, _ := restoreRegistry(t, nil)
	r.beginRestore("s-gone")

	res := make(chan any, 1)
	go func() {
		out, _ := r.handleChildRequest(context.Background(), "session/request_permission",
			json.RawMessage(`{"sessionId":"s-gone","toolCallId":"tc-gone"}`))
		res <- out
	}()
	deadline := time.Now().Add(2 * time.Second)
	for r.Pending("s-gone") != "approval" {
		if time.Now().After(deadline) {
			t.Fatal("the ask was never parked")
		}
		time.Sleep(time.Millisecond)
	}
	r.finishRestore()
	select {
	case got := <-res:
		m, _ := got.(map[string]any)
		if m["approved"] != false {
			t.Fatalf("ask for a session that never came back answered %+v, want denied", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the ask parked for a session that never came back was left waiting")
	}
}

// TestTurnEndInsideThePickupIsNotCountedRunning: the turn can end between the
// read that finds it and the adoption that counts it, and its end update is
// then dropped as an end for a turn nothing counts. The confirming read leaves
// the session idle instead of busy until its next turn.
func TestTurnEndInsideThePickupIsNotCountedRunning(t *testing.T) {
	r, tr := restoreRegistry(t, map[string]json.RawMessage{
		"session/turn": json.RawMessage(`{"running":{"turnId":"turn-9"}}`),
	})
	calls := 0
	tr.onRequest = func(method string) error {
		if method != "session/turn" {
			return nil
		}
		calls++
		if calls == 2 {
			// The confirming read: the turn ended inside the pickup's window.
			tr.mu.Lock()
			tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-9","stopReason":"end_turn"}}`)
			tr.mu.Unlock()
		}
		return nil
	}
	r.track("s-1", AgentPath("/tmp/work"))
	r.resumeTurn(context.Background(), "s-1")

	if info, _ := r.Sessions()["s-1"]; info.Busy {
		t.Fatalf("session left busy for a turn that already ended: %+v", info)
	}
}

// TestResumeTurnRetriesTheConfirmingRead: a confirming read that fails proves
// nothing either way, so it is retried rather than leaving the adoption
// standing with no end update coming — the same stuck busy the read exists to
// prevent (fast restart, R2 decision 4).
func TestResumeTurnRetriesTheConfirmingRead(t *testing.T) {
	r, tr := restoreRegistry(t, map[string]json.RawMessage{
		"session/turn": json.RawMessage(`{"running":{"turnId":"turn-9"}}`),
	})
	calls := 0
	tr.onRequest = func(method string) error {
		if method != "session/turn" {
			return nil
		}
		calls++
		switch calls {
		case 2:
			// The first confirming read fails: a transient read, not an answer.
			return errors.New("transport closed")
		case 3:
			// The retry answers, and by then the turn had ended.
			tr.mu.Lock()
			tr.results["session/turn"] = json.RawMessage(`{"last":{"turnId":"turn-9","stopReason":"end_turn"}}`)
			tr.mu.Unlock()
		}
		return nil
	}
	r.track("s-1", AgentPath("/tmp/work"))
	r.resumeTurn(context.Background(), "s-1")

	if info, _ := r.Sessions()["s-1"]; info.Busy {
		t.Fatalf("session left busy after a failed confirming read and an idle retry: %+v", info)
	}
	if calls < 3 {
		t.Fatalf("session/turn was read %d times, want the confirming read retried", calls)
	}
}

// TestAnyRestoreWindowParksAnAskForAnUntrackedSession covers the project-child
// reattach: a child serves whichever client attaches, so it cannot name its
// sessions in advance, yet its agent re-sends a held ask before any of them is
// loaded. The window parks that ask instead of denying it, and closing the
// window restores the old refusal (fast restart, R2 decision 1).
func TestAnyRestoreWindowParksAnAskForAnUntrackedSession(t *testing.T) {
	r, _ := restoreRegistry(t, nil)
	r.beginAnyRestore()

	res := make(chan any, 1)
	go func() {
		out, _ := r.handleChildRequest(context.Background(), "session/request_permission",
			json.RawMessage(`{"sessionId":"s-project","toolCallId":"tc-project","toolName":"shell"}`))
		res <- out
	}()
	deadline := time.Now().Add(2 * time.Second)
	for r.Pending("s-project") != "approval" {
		if time.Now().After(deadline) {
			t.Fatal("the ask for a not-yet-loaded project-child session was denied instead of parked")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-res:
		t.Fatalf("the ask settled as %+v, want it parked until answered", got)
	default:
	}
	if err := r.ResolvePermission("", "tc-project", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case got := <-res:
		m, _ := got.(map[string]any)
		if m["approved"] != true {
			t.Fatalf("the parked ask answered %+v, want approved", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the parked ask was never settled")
	}

	// Window closed: an ask for a session this registry does not follow is
	// refused again, as it was before the project-child path had a window.
	r.endAnyRestore()
	out, err := r.handleChildRequest(context.Background(), "session/request_permission",
		json.RawMessage(`{"sessionId":"s-other","toolCallId":"tc-other"}`))
	if err != nil {
		t.Fatalf("handleChildRequest after the window closed: %v", err)
	}
	if m, _ := out.(map[string]any); m["approved"] == true {
		t.Fatalf("ask for an untracked session answered %+v after the window closed, want denied", out)
	}
}
