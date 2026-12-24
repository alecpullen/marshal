package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestRegistry starts a fake child in "registry" mode and returns
// the wired Registry.
func newTestRegistry(t *testing.T, mode string) (*Registry, *Child) {
	t.Helper()
	c := newTestChild(t, mode)
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r := NewRegistry(c)
	return r, c
}

func TestRegistryPendingReportsParkedKind(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s1", AgentPath("/home/u/repo"))
	if got := r.Pending("s1"); got != "" {
		t.Fatalf("Pending on idle session = %q, want empty", got)
	}
	r.permMu.Lock()
	r.permissions[requestKey{"s1", "tc1"}] = make(chan Decision, 1)
	r.permMu.Unlock()
	if got := r.Pending("s1"); got != "approval" {
		t.Fatalf("Pending with pending permission = %q", got)
	}
	r.permMu.Lock()
	delete(r.permissions, pk(r.permissions, "tc1"))
	r.permMu.Unlock()
	r.quesMu.Lock()
	r.questions[requestKey{"s1", "q1"}] = make(chan Answers, 1)
	r.quesMu.Unlock()
	if got := r.Pending("s1"); got != "question" {
		t.Fatalf("Pending with pending question = %q", got)
	}
	if got := r.Pending("other"); got != "" {
		t.Fatalf("Pending for unrelated session = %q", got)
	}
}

func TestRegistryNew(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	id, err := r.New(ctx, AgentPath("/tmp/work"), "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if id != "s-1" {
		t.Fatalf("New returned %q, want s-1", id)
	}
	info, ok := r.Sessions()[id]
	if !ok || info.Cwd != "/tmp/work" {
		t.Fatalf("session not tracked: %+v", r.Sessions())
	}
}

const testStackResult = `{"sessionId":"s-1","rev":7,"roots":["turn:1"],"nodes":[{"id":"turn:1","kind":"turn"}]}`

func newStackTestRegistry(t *testing.T, tr *captureTransport) *Registry {
	t.Helper()
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r.track("s-1", AgentPath("/tmp/work"))
	return r
}

func TestRegistryStackProxiesResult(t *testing.T) {
	tr := &captureTransport{stackResult: json.RawMessage(testStackResult)}
	r := newStackTestRegistry(t, tr)
	ctx, cancel := testContext(t)
	defer cancel()
	got, err := r.Stack(ctx, "s-1", 0)
	if err != nil || string(got) != testStackResult {
		t.Fatalf("Stack = %s, %v; want %s", got, err, testStackResult)
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.seen) != 1 || tr.seen[0].method != "session/stack" || tr.seen[0].params != `{"sessionId":"s-1"}` {
		t.Fatalf("requests = %+v", tr.seen)
	}
}

func TestRegistryStackUnsupported(t *testing.T) {
	r := newStackTestRegistry(t, &captureTransport{stackError: &rpcError{Code: -32601, Message: "method not found"}})
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.Stack(ctx, "s-1", 0); !errors.Is(err, ErrUnsupported{Feature: "stack"}) {
		t.Fatalf("Stack error = %v, want ErrUnsupported{stack}", err)
	}
}

func TestRegistryStackOtherErrors(t *testing.T) {
	r := newStackTestRegistry(t, &captureTransport{stackError: &rpcError{Code: -32000, Message: "failure"}})
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.Stack(ctx, "nope", 0); !errors.Is(err, ErrUnknownSession) {
		t.Fatalf("unknown Stack error = %v", err)
	}
	_, err := r.Stack(ctx, "s-1", 0)
	var rpc *rpcError
	if !errors.As(err, &rpc) || rpc.Code != -32000 {
		t.Fatalf("Stack error = %v, want original RPC error", err)
	}
}

func TestRegistryWrappers(t *testing.T) {
	r, c := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := r.Load(ctx, AgentPath("/tmp/work"), "s-2"); err != nil {
		t.Fatalf("Load: %v", err)
	}
	// session/prompt blocks until the turn completes (the fake child
	// holds its response for 200ms), so run it on a goroutine and
	// observe Busy mid-turn, then cleared once the turn ends.
	promptErr := make(chan error, 1)
	go func() { promptErr <- r.Prompt(ctx, "s-1", "hello") }()
	waitFor(t, 2*time.Second, "session busy during turn", func() bool {
		return r.Sessions()["s-1"].Busy
	})
	if err := <-promptErr; err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if r.Sessions()["s-1"].Busy {
		t.Fatal("session still busy after turn ended")
	}
	if err := r.Steer(ctx, "s-1", "actually"); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if err := r.SetMode(ctx, "s-1", "auto"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if err := r.Delete(ctx, "s-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := r.Sessions()["s-1"]; ok {
		t.Fatal("Delete did not untrack session")
	}

	// The fake child logs every request to stderr; confirm the wrapper
	// methods reached it with the right ACP method strings.
	//
	// Poll rather than reading once: the child writes each line to stderr
	// before it responds, but the parent drains stderr on a separate
	// goroutine, so a received response does NOT imply the matching line
	// has been drained yet. Reading once made this test fail whenever the
	// package ran enough concurrent children to delay the drain.
	want := []string{"session/new", "session/load", "session/prompt", "session/steer", "session/set_mode", "session/delete"}
	waitFor(t, 2*time.Second, "every wrapper method in the child's stderr log", func() bool {
		log := c.StderrLog()
		for _, m := range want {
			if !strings.Contains(log, "helper saw request "+m) {
				return false
			}
		}
		return true
	})
}

func TestRegistryUnknownSession(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	for _, fn := range map[string]func() error{
		"Prompt":  func() error { return r.Prompt(ctx, "nope", "x") },
		"Cancel":  func() error { return r.Cancel(ctx, "nope") },
		"Steer":   func() error { return r.Steer(ctx, "nope", "x") },
		"SetMode": func() error { return r.SetMode(ctx, "nope", "auto") },
		"Delete":  func() error { return r.Delete(ctx, "nope") },
	} {
		if err := fn(); !errors.Is(err, ErrUnknownSession) {
			t.Errorf("want ErrUnknownSession, got %v", err)
		}
	}
}

func TestRegistryPermissionRoundTrip(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Trigger the fake child to emit session/request_permission. Use a
	// long context for the trigger because the helper now forwards the
	// bridge's response back as the trigger result.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	if err := r.Steer(ctx, "s-1", "x"); err != nil { // any request primes the loop
		t.Fatalf("prime: %v", err)
	}
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	// The registry should now have a pending permission for tc-1.
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	// The trigger request should complete successfully once resolved.
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after resolve")
	}
	// Duplicate resolve must report ErrGone.
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("duplicate resolve: want ErrGone, got %v", err)
	}
}

func TestRegistryPermissionWaitsForDecision(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})
	// The pending permission must survive short sleeps; there is no
	// wall-clock bound, the wait ends on a decision or session
	// cancellation.
	time.Sleep(200 * time.Millisecond)
	r.permMu.Lock()
	_, stillPending := r.permissions[pk(r.permissions, "tc-1")]
	r.permMu.Unlock()
	if !stillPending {
		t.Fatal("pending permission was dropped without a decision")
	}
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after resolve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after resolve")
	}
	// A late resolve now reports ErrGone.
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("late resolve: want ErrGone, got %v", err)
	}
}

func TestRegistryPermissionWaitsForeverWhenAbandoned(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trigger the permission on a goroutine with a long context so the
	// test can observe that the bridge waits forever (no wall-clock
	// timeout denial) until the session is cancelled.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer triggerCancel()
	respResult := make(chan json.RawMessage, 1)
	respErr := make(chan error, 1)
	go func() {
		res, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		if err != nil {
			respErr <- err
			return
		}
		respResult <- res
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})

	// Abandon the request: do not resolve it and do not cancel the
	// session. With no wall-clock bound, the pending entry must still be
	// present after a short sleep.
	time.Sleep(300 * time.Millisecond)
	r.permMu.Lock()
	_, stillPending := r.permissions[pk(r.permissions, "tc-1")]
	r.permMu.Unlock()
	if !stillPending {
		t.Fatal("pending permission was dropped without a decision")
	}

	// Cancelling the issuing session must drain the pending permission.
	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "permission drained on cancel", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})
	// The child should have received the denied result and returned from
	// its trigger request (the helper echoes the bridge's response).
	select {
	case <-respResult:
		// The trigger's own result is empty; the bridge's denial is sent
		// to the child-initiated request id=9000. The important
		// regression check is that the pending entry was removed and the
		// child request completed.
	case err := <-respErr:
		t.Fatalf("trigger request returned error instead of denied result: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("child did not receive denied result after cancel")
	}
}

func TestRegistryQuestionRoundTrip(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Use a long context for the trigger because the helper now forwards
	// the bridge's response back as the trigger result.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_question", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})
	ans := Answers{Answers: []Answer{{Question: "proceed?", Answer: "yes"}}}
	if err := r.ResolveQuestion("", "q-1", ans); err != nil {
		t.Fatalf("ResolveQuestion: %v", err)
	}
	// The trigger request should complete successfully once resolved.
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after resolve")
	}
	if err := r.ResolveQuestion("", "q-1", ans); !errors.Is(err, ErrGone) {
		t.Fatalf("duplicate resolve: want ErrGone, got %v", err)
	}
}

func TestRegistryQuestionWaitsForAnswer(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_question", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})
	// The pending question must survive short sleeps; there is no
	// wall-clock bound, the wait ends on an answer or session
	// cancellation.
	time.Sleep(200 * time.Millisecond)
	r.quesMu.Lock()
	_, stillPending := r.questions[pk(r.questions, "q-1")]
	r.quesMu.Unlock()
	if !stillPending {
		t.Fatal("pending question was dropped without an answer")
	}
	ans := Answers{Answers: []Answer{{Question: "proceed?", Answer: "yes"}}}
	if err := r.ResolveQuestion("", "q-1", ans); err != nil {
		t.Fatalf("ResolveQuestion: %v", err)
	}
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after resolve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after resolve")
	}
	if err := r.ResolveQuestion("", "q-1", ans); !errors.Is(err, ErrGone) {
		t.Fatalf("late resolve: want ErrGone, got %v", err)
	}
}

func TestRegistryQuestionWaitsForeverWhenAbandoned(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	// Trigger the question on a goroutine with a long context so the
	// test can observe that the bridge waits forever (no wall-clock
	// timeout decline) until the session is cancelled.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer triggerCancel()
	respResult := make(chan json.RawMessage, 1)
	respErr := make(chan error, 1)
	go func() {
		res, err := r.child.Request(triggerCtx, "test/ask_question", nil)
		if err != nil {
			respErr <- err
			return
		}
		respResult <- res
	}()
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})

	// Abandon the request: do not answer it and do not cancel the
	// session. With no wall-clock bound, the pending entry must still be
	// present after a short sleep.
	time.Sleep(300 * time.Millisecond)
	r.quesMu.Lock()
	_, stillPending := r.questions[pk(r.questions, "q-1")]
	r.quesMu.Unlock()
	if !stillPending {
		t.Fatal("pending question was dropped without an answer")
	}

	// Cancelling the issuing session must drain the pending question.
	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "question drained on cancel", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return !ok
	})
	// The child should have received the declined result and returned from
	// its trigger request (the helper echoes the bridge's response).
	select {
	case <-respResult:
		// The trigger's own result is empty; the bridge's decline is sent
		// to the child-initiated request id=9000. The important
		// regression check is that the pending entry was removed and the
		// child request completed.
	case err := <-respErr:
		t.Fatalf("trigger request returned error instead of declined result: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("child did not receive declined result after cancel")
	}
}

func TestRegistryCancelDrainsPendingPermission(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})

	// Cancelling the issuing session must drain the pending permission.
	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "permission drained on cancel", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve after cancel: want ErrGone, got %v", err)
	}
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after cancel")
	}
}

func TestRegistryCancelDrainsPendingQuestion(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_question", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})

	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "question drained on cancel", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return !ok
	})
	if err := r.ResolveQuestion("", "q-1", Answers{Declined: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve after cancel: want ErrGone, got %v", err)
	}
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after cancel")
	}
}

func TestRegistryCancelDoesNotPoisonFutureRequests(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Trigger a permission, then cancel the session: the pending wait is
	// drained with a deny.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})
	if err := r.Cancel(ctx, "s-1"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "permission drained on cancel", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})

	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after cancel: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after cancel")
	}

	// A request arriving after cancellation but before the next prompt
	// belongs to the cancelled turn and must be rejected.
	if _, err := r.child.Request(ctx, "test/ask_permission", nil); err != nil {
		t.Fatalf("trigger after cancel: %v", err)
	}
	waitFor(t, 2*time.Second, "permission rejected after cancel", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})

	// Starting a new prompt opens a new generation; requests from that
	// turn are allowed to wait for the HTTP response.
	r.beginTurn("s-1")
	triggerCtx2, triggerCancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel2()
	triggerErr2 := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx2, "test/ask_permission", nil)
		triggerErr2 <- err
	}()
	waitFor(t, 2*time.Second, "pending permission in next turn", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission after next turn: %v", err)
	}
	select {
	case err := <-triggerErr2:
		if err != nil {
			t.Fatalf("trigger in next turn returned error after resolve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger in next turn did not return after resolve")
	}
}

func TestRegistryLateRequestFromCancelledTurnIsRejected(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Force a cancel in the window between a request's generation capture
	// and its registration, so the request belongs to the cancelled turn
	// but registers after the drain has already run.
	// The hook stays set for the lifetime of this test's registry (each
	// test gets a fresh Registry), so there is no concurrent write while
	// the child goroutine reads it.
	r.testHookBeforeRegister = func() {
		r.cancelSession("s-1")
	}

	// The late permission must be denied immediately, not parked forever
	// on the fresh (post-cancel) context.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "late permission drained", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve late permission: want ErrGone, got %v", err)
	}
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("late permission trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("late permission trigger did not return")
	}

	// Same for a late question.
	triggerCtx2, triggerCancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel2()
	triggerErr2 := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx2, "test/ask_question", nil)
		triggerErr2 <- err
	}()
	waitFor(t, 2*time.Second, "late question drained", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return !ok
	})
	if err := r.ResolveQuestion("", "q-1", Answers{Declined: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve late question: want ErrGone, got %v", err)
	}
	select {
	case err := <-triggerErr2:
		if err != nil {
			t.Fatalf("late question trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("late question trigger did not return")
	}
}

func TestRegistryUntrackedSessionRequestIsRejected(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	_, cancel := testContext(t)
	defer cancel()

	// A permission keyed to an untracked session must be denied
	// immediately rather than waiting forever with no drain path.
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "untracked permission drained", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return !ok
	})
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("untracked permission trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("untracked permission trigger did not return")
	}

	// Same for a question.
	triggerCtx2, triggerCancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel2()
	triggerErr2 := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx2, "test/ask_question", nil)
		triggerErr2 <- err
	}()
	waitFor(t, 2*time.Second, "untracked question drained", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return !ok
	})
	select {
	case err := <-triggerErr2:
		if err != nil {
			t.Fatalf("untracked question trigger returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("untracked question trigger did not return")
	}
}

func TestRegistryDrainSessionUnblocksWaiters(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErrPerm := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErrPerm <- err
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})

	triggerCtx2, triggerCancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel2()
	triggerErrQues := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx2, "test/ask_question", nil)
		triggerErrQues <- err
	}()
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})

	// DrainSession (as wired to the SSE OnUnsubscribe hook) must unblock
	// both waiters and remove the entries.
	r.DrainSession("s-1")
	r.permMu.Lock()
	_, permOK := r.permissions[pk(r.permissions, "tc-1")]
	r.permMu.Unlock()
	r.quesMu.Lock()
	_, quesOK := r.questions[pk(r.questions, "q-1")]
	r.quesMu.Unlock()
	if permOK || quesOK {
		t.Fatal("DrainSession left stale pending entries")
	}
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve permission after drain: want ErrGone, got %v", err)
	}
	if err := r.ResolveQuestion("", "q-1", Answers{Declined: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve question after drain: want ErrGone, got %v", err)
	}
	select {
	case err := <-triggerErrPerm:
		if err != nil {
			t.Fatalf("permission trigger returned error after drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("permission trigger did not return after drain")
	}
	select {
	case err := <-triggerErrQues:
		if err != nil {
			t.Fatalf("question trigger returned error after drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("question trigger did not return after drain")
	}
}

func TestRegistryRestartResumesSessions(t *testing.T) {
	r, c := newTestRegistry(t, "registry-die")
	ctx, cancel := testContext(t)
	defer cancel()

	var mu sync.Mutex
	var events []string
	r.OnEvent = func(sessionId string, payload any) {
		mu.Lock()
		defer mu.Unlock()
		if m, ok := payload.(map[string]any); ok {
			if typ, _ := m["type"].(string); typ == "bridge_restarted" {
				events = append(events, sessionId)
			}
		}
	}

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// registry-die mode exits after the first request (the session/new
	// above), so the child has already died; the supervisor respawns it
	// and the OnRestart hook must resume the tracked session.
	waitFor(t, 3*time.Second, "session/resume after restart", func() bool {
		return strings.Contains(c.StderrLog(), "helper saw request session/resume")
	})
	waitFor(t, 2*time.Second, "bridge_restarted event", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 1 && events[0] == "s-1"
	})
	if r.Sessions()["s-1"].Busy {
		t.Fatal("restart should mark in-flight turn interrupted")
	}
}

func TestRegistryRestartClearsPending(t *testing.T) {
	r, _ := newTestRegistry(t, "registry-die")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Wait for the restart (triggered by registry-die exiting after
	// session/new), then trigger a permission request on generation 2.
	waitFor(t, 3*time.Second, "restart", func() bool {
		return strings.Contains(c0Stderr(r), "session/resume")
	})
	triggerCtx, triggerCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer triggerCancel()
	triggerErr := make(chan error, 1)
	go func() {
		_, err := r.child.Request(triggerCtx, "test/ask_permission", nil)
		triggerErr <- err
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})

	// Simulate a second restart: clearPending must drain the map and a
	// late resolve must report ErrGone.
	r.clearPending()
	select {
	case err := <-triggerErr:
		if err != nil {
			t.Fatalf("trigger returned error after clear: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("trigger did not return after clear")
	}
	r.permMu.Lock()
	_, ok := r.permissions[pk(r.permissions, "tc-1")]
	r.permMu.Unlock()
	if ok {
		t.Fatal("clearPending left stale permission entry")
	}
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve after clear: want ErrGone, got %v", err)
	}
}

// c0Stderr reaches the child through the registry for stderr asserts.
func c0Stderr(r *Registry) string { return r.child.StderrLog() }

func TestAnswersWireFormatIsStable(t *testing.T) {
	a := Answers{Answers: []Answer{
		{Question: "Which branch?", Answer: "main"},
	}}
	got, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"answers":[{"question":"Which branch?","answer":"main"}]}`
	if string(got) != want {
		t.Fatalf("wire format changed\n got: %s\nwant: %s", got, want)
	}
}

func TestAnswersDeclinedOmitsAnswers(t *testing.T) {
	got, err := json.Marshal(Answers{Declined: true})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"declined":true}`
	if string(got) != want {
		t.Fatalf("wire format changed\n got: %s\nwant: %s", got, want)
	}
}

func TestAnswersRoundTrip(t *testing.T) {
	in := `{"answers":[{"question":"q1","answer":"a1"},{"question":"q2","answer":"a2"}]}`
	var a Answers
	if err := json.Unmarshal([]byte(in), &a); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(a.Answers) != 2 || a.Answers[1].Answer != "a2" {
		t.Fatalf("decoded %+v, want two answers ending a2", a.Answers)
	}
}

func TestSessionParamsCarryTheAgentsView(t *testing.T) {
	reg := NewRegistry(&Child{})
	reg.track("s-1", AgentPath("/work"))
	info, ok := reg.lookup("s-1")
	if !ok {
		t.Fatal("session not tracked")
	}
	if info.Cwd != AgentPath("/work") {
		t.Fatalf("Cwd = %q, want /work", info.Cwd)
	}
}

func TestRegistryLookupKeepsSessionStateSnapshot(t *testing.T) {
	reg := NewRegistry(&Child{})
	reg.track("s-1", AgentPath("/work"))
	before, ok := reg.lookup("s-1")
	if !ok {
		t.Fatal("session not tracked")
	}
	reg.beginTurn("s-1")
	if before.Busy {
		t.Fatal("starting a turn mutated an already returned session snapshot")
	}
	during, ok := reg.lookup("s-1")
	if !ok || !during.Busy {
		t.Fatal("new lookup did not observe the active turn")
	}
	reg.endTurn("s-1")
	if !during.Busy {
		t.Fatal("ending a turn mutated an already returned session snapshot")
	}
}

func TestSessionParamsSerialiseAsPlainStrings(t *testing.T) {
	blob, err := json.Marshal(sessionParams{Cwd: AgentPath("/work"), SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != `{"cwd":"/work","sessionId":"s1"}` {
		t.Fatalf("wire format changed: %s", blob)
	}
}

// captureTransport is a fake agentTransport that records the method and
// raw JSON params of every lifecycle request it receives, so tests can
// assert on the exact wire payload the bridge sends to the agent.
type captureTransport struct {
	mu          sync.Mutex
	seen        []capturedFrame
	stackResult json.RawMessage
	stackError  *rpcError
	// results and errs answer other methods by name, for tests of the
	// session proxy routes.
	results map[string]json.RawMessage
	errs    map[string]*rpcError
	// rawErrs answers a method with this JSON as its error object, data and all:
	// the way an owner's typed refusal (daemon_draining) reaches the bridge.
	rawErrs   map[string]json.RawMessage
	onRequest func(string) error
	signalErr error
	// progressValues emits one $/progress value for a method before its
	// result; afterProgress runs after the frame is written, before the
	// result is written.
	progressValues map[string]json.RawMessage
	afterProgress  func(string)
}

type capturedFrame struct {
	method string
	params string
}

func (t *captureTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	go t.serve(stdinR, stdoutW)
	return stdinW, stdoutR, io.NopCloser(strings.NewReader("")), nil
}

func (t *captureTransport) serve(r io.Reader, w io.WriteCloser) {
	defer w.Close()
	sc := bufio.NewScanner(r)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		t.mu.Lock()
		t.seen = append(t.seen, capturedFrame{method: req.Method, params: string(req.Params)})
		t.mu.Unlock()
		if t.onRequest != nil {
			if err := t.onRequest(req.Method); err != nil {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": err.Error()}})
				continue
			}
		}
		var result any
		t.mu.Lock()
		raw := t.rawErrs[req.Method]
		t.mu.Unlock()
		if raw != nil {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": raw})
			continue
		}
		if e := t.errs[req.Method]; e != nil {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": e})
			continue
		}
		if raw, ok := t.results[req.Method]; ok {
			t.mu.Lock()
			value, progress := t.progressValues[req.Method]
			after := t.afterProgress
			t.mu.Unlock()
			if progress {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0", "method": "$/progress",
					"params": map[string]any{"id": req.ID, "value": value},
				})
				if after != nil {
					after(req.Method)
				}
			}
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": raw})
			continue
		}
		switch req.Method {
		case "session/new":
			result = map[string]any{"sessionId": "s-1"}
		case "session/stack":
			if t.stackError != nil {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": t.stackError})
				continue
			}
			result = t.stackResult
		default:
			result = map[string]any{}
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
}

func (t *captureTransport) Wait() error                { return nil }
func (t *captureTransport) Signal(sig os.Signal) error { return t.signalErr }
func (t *captureTransport) Kill() error                { return nil }
func (t *captureTransport) Detach() error              { return nil }

// TestLifecycleRequestsCarryMCPServers asserts that the wire payload of
// session/new, session/load and session/resume includes an explicit
// empty "mcpServers" array, which the agent's lifecycle validation
// requires. session/delete must keep its natural payload (no
// mcpServers), since the agent's delete validation does not require it.
func TestLifecycleRequestsCarryMCPServers(t *testing.T) {
	tr := &captureTransport{}
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r := NewRegistry(c)
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := r.Load(ctx, AgentPath("/tmp/work"), "s-2"); err != nil {
		t.Fatalf("Load: %v", err)
	}
	// resumeAll is what the child-restart hook runs; invoke it directly
	// so the test does not depend on a real process respawn.
	r.resumeAll()
	if err := r.Delete(ctx, "s-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()

	// session/new, session/load and session/resume must carry an
	// explicit empty mcpServers array; session/delete must not.
	require := func(method, want string) {
		t.Helper()
		for _, f := range tr.seen {
			if f.method == method {
				if !strings.Contains(f.params, want) {
					t.Fatalf("%s payload %s missing %s", method, f.params, want)
				}
				return
			}
		}
		t.Fatalf("no %s frame captured; got %v", method, tr.seen)
	}
	require("session/new", `"mcpServers":[]`)
	require("session/load", `"mcpServers":[]`)
	require("session/resume", `"mcpServers":[]`)
	require("session/delete", `"cwd":"/tmp/work"`)
	for _, f := range tr.seen {
		if f.method == "session/delete" && strings.Contains(f.params, `"mcpServers"`) {
			t.Fatalf("session/delete payload unexpectedly carries mcpServers: %s", f.params)
		}
	}
}

func TestRegistryStackParamsAndProxies(t *testing.T) {
	tr := &captureTransport{
		stackResult: json.RawMessage(testStackResult),
		results: map[string]json.RawMessage{
			"session/stack_node":   json.RawMessage(`{"node":{}}`),
			"session/last_request": json.RawMessage(`{"request":null}`),
			"session/step_diffs":   json.RawMessage(`{"steps":[]}`),
		},
	}
	r := newStackTestRegistry(t, tr)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.Stack(ctx, "s-1", 9); err != nil {
		t.Fatal(err)
	}
	if _, err := r.StackNode(ctx, "s-1", "tool:4:c1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.LastRequest(ctx, "s-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.StepDiffs(ctx, "s-1"); err != nil {
		t.Fatal(err)
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	want := []capturedFrame{
		{"session/stack", `{"sessionId":"s-1","subagentId":9}`},
		{"session/stack_node", `{"nodeId":"tool:4:c1","sessionId":"s-1"}`},
		{"session/last_request", `{"sessionId":"s-1"}`},
		{"session/step_diffs", `{"sessionId":"s-1"}`},
	}
	// session/new is also recorded by track; compare the tail.
	got := tr.seen[len(tr.seen)-len(want):]
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("frame %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestSetAccessForwardsOptionalFalseAndReturnsCommittedState pins the two
// halves of the access transport: an explicit false is a real patch value and
// must reach the agent (not be dropped as an omission), and the caller gets
// back the full committed tuple the agent reported.
func TestSetAccessForwardsOptionalFalseAndReturnsCommittedState(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/set_mode": json.RawMessage(`{"mode":"act","auto":false,"system_access":false,"access_revision":4}`),
	}}
	r := newStackTestRegistry(t, tr)
	ctx, cancel := testContext(t)
	defer cancel()

	off := false
	st, err := r.SetAccess(ctx, "s-1", AccessPatch{Auto: &off, System: &off})
	if err != nil {
		t.Fatalf("SetAccess: %v", err)
	}
	if want := (AccessState{Mode: "act", Auto: false, System: false, Revision: 4}); st != want {
		t.Fatalf("committed state = %+v, want %+v", st, want)
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()
	var frame capturedFrame
	for _, f := range tr.seen {
		if f.method == "session/set_mode" {
			frame = f
		}
	}
	if frame.method == "" {
		t.Fatalf("no session/set_mode frame; got %+v", tr.seen)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
		t.Fatalf("decode set_mode params %s: %v", frame.params, err)
	}
	for _, key := range []string{"auto", "system_access"} {
		v, ok := params[key]
		if !ok {
			t.Fatalf("%s dropped from %s; an explicit false must be forwarded", key, frame.params)
		}
		if v != false {
			t.Fatalf("%s = %#v, want false", key, v)
		}
	}
	if _, ok := params["mode"]; ok {
		t.Fatalf("omitted mode was forwarded: %s", frame.params)
	}
}

// TestPermissionDecisionPreservesModeAccess pins the typed capability
// round trip: the request's modeAccess payload and ordinary metadata reach the
// client exactly as the agent sent them, the typed choice comes back in the
// decision result, and an ordinary edited command still works unchanged.
func TestPermissionDecisionPreservesModeAccess(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s-1", AgentPath("/tmp/work"))

	events := make(chan map[string]any, 1)
	r.OnEvent = func(id string, payload any) {
		if m, ok := payload.(map[string]any); ok {
			select {
			case events <- m:
			default:
			}
		}
	}

	params := json.RawMessage(`{"sessionId":"s-1","toolCallId":"tc-9","toolName":"mode.request","risk":"read_only","reason":"need act","modeAccess":{"requestId":"r-1","sessionId":"s-1","reason":"need act","current":{"mode":"ask","auto":false,"system_access":false,"access_revision":2},"missingEditing":true,"missingSystem":false}}`)
	resCh := make(chan any, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := r.awaitPermission(context.Background(), params)
		if err != nil {
			errCh <- err
			return
		}
		resCh <- res
	}()
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-9")]
		return ok
	})

	// The typed request and the ordinary metadata reach the client verbatim.
	select {
	case ev := <-events:
		raw, ok := ev["params"].(json.RawMessage)
		if !ok {
			t.Fatalf("event params = %#v, want the raw request", ev["params"])
		}
		var req struct {
			ToolName   string             `json:"toolName"`
			Risk       string             `json:"risk"`
			Reason     string             `json:"reason"`
			ModeAccess *ModeAccessRequest `json:"modeAccess"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatalf("decode forwarded request %s: %v", raw, err)
		}
		if req.ToolName != "mode.request" || req.Risk != "read_only" || req.Reason != "need act" {
			t.Fatalf("ordinary metadata changed: %+v", req)
		}
		if req.ModeAccess == nil {
			t.Fatalf("modeAccess request dropped: %s", raw)
		}
		if req.ModeAccess.RequestID != "r-1" || req.ModeAccess.SessionID != "s-1" ||
			!req.ModeAccess.MissingEditing || req.ModeAccess.MissingSystem {
			t.Fatalf("modeAccess request = %+v", req.ModeAccess)
		}
		if want := (AccessState{Mode: "ask", Revision: 2}); req.ModeAccess.Current != want {
			t.Fatalf("modeAccess current = %+v, want %+v", req.ModeAccess.Current, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("permission_request event not emitted")
	}

	choice := &ModeAccessChoice{
		RequestID: "r-1", SessionID: "s-1",
		Current: AccessState{Mode: "ask", Revision: 2},
		Mode:    "act",
	}
	if err := r.ResolvePermission("", "tc-9", Decision{Approved: true, ModeAccess: choice}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case res := <-resCh:
		m, ok := res.(map[string]any)
		if !ok {
			t.Fatalf("result = %#v, want a map", res)
		}
		if m["approved"] != true {
			t.Fatalf("approved = %#v, want true", m["approved"])
		}
		got, ok := m["modeAccess"].(*ModeAccessChoice)
		if !ok {
			t.Fatalf("modeAccess choice dropped from result: %#v", m)
		}
		if *got != *choice {
			t.Fatalf("modeAccess choice = %+v, want %+v", *got, *choice)
		}
	case err := <-errCh:
		t.Fatalf("awaitPermission: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("awaitPermission did not return after resolve")
	}

	// An ordinary decision keeps its exact shape: the edited command is
	// forwarded and no modeAccess field is invented.
	plain := json.RawMessage(`{"sessionId":"s-1","toolCallId":"tc-10","toolName":"shell.run","command":"rm -rf /","reason":"destructive"}`)
	plainCh := make(chan any, 1)
	go func() {
		res, _ := r.awaitPermission(context.Background(), plain)
		plainCh <- res
	}()
	waitFor(t, 2*time.Second, "pending ordinary permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-10")]
		return ok
	})
	if err := r.ResolvePermission("", "tc-10", Decision{Approved: true, Edited: "rm -rf ./build"}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	select {
	case res := <-plainCh:
		m, ok := res.(map[string]any)
		if !ok {
			t.Fatalf("result = %#v, want a map", res)
		}
		if m["edited"] != "rm -rf ./build" {
			t.Fatalf("edited = %#v, want the edited command", m["edited"])
		}
		if _, ok := m["modeAccess"]; ok {
			t.Fatalf("ordinary decision grew a modeAccess field: %#v", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("awaitPermission did not return after resolve")
	}
}

// TestACancelledPermissionStopsBeingPending: a permission the child cancels
// through the pipe stops being pending, and a later decision finds nothing
// to resolve.
func TestACancelledPermissionStopsBeingPending(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// The fake child emits session/request_permission under the string id
	// "marshal-out-1"; the registry parks on it.
	if _, err := r.child.Request(ctx, "test/ask_permission_string", nil); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})
	if got := r.Pending("s-1"); got != "approval" {
		t.Fatalf("Pending before the cancel = %q, want approval", got)
	}
	// The child cancels its own request, through the real pipe.
	if _, err := r.child.Request(ctx, "test/cancel_request", nil); err != nil {
		t.Fatalf("cancel trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "the cancel to stop the permission being pending", func() bool {
		return r.Pending("s-1") == ""
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve after the cancel: want ErrGone, got %v", err)
	}
}

// TestACancelledQuestionStopsBeingPending: the same for a question. The
// child issued this one under the integer id 9000, and cancels that id.
func TestACancelledQuestionStopsBeingPending(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := r.child.Request(ctx, "test/ask_question", nil); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})
	if got := r.Pending("s-1"); got != "question" {
		t.Fatalf("Pending before the cancel = %q, want question", got)
	}
	// Cancel the request the child issued for this question.
	if _, err := r.child.Request(ctx, "test/cancel_request", map[string]any{"id": 9000}); err != nil {
		t.Fatalf("cancel trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "the cancel to stop the question being pending", func() bool {
		return r.Pending("s-1") == ""
	})
	ans := Answers{Answers: []Answer{{Question: "proceed?", Answer: "yes"}}}
	if err := r.ResolveQuestion("", "q-1", ans); !errors.Is(err, ErrGone) {
		t.Fatalf("resolve after the cancel: want ErrGone, got %v", err)
	}
}

// TestAFollowedRunMarksTheSessionBusy: the run a follower reports marks the
// session busy for everything that reads Sessions(), and its end clears it
// (P5 4c).
func TestAFollowedRunMarksTheSessionBusy(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "started", "runId": "run-1"}); err != nil {
		t.Fatalf("followed_run started: %v", err)
	}
	waitFor(t, 2*time.Second, "the followed run marking the session busy", func() bool {
		info := r.Sessions()["s-1"]
		return info.Busy && info.followedRun == "run-1"
	})
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "ended", "runId": "run-1", "outcome": "done"}); err != nil {
		t.Fatalf("followed_run ended: %v", err)
	}
	waitFor(t, 2*time.Second, "the followed run's end clearing the session", func() bool {
		info := r.Sessions()["s-1"]
		return !info.Busy && info.followedRun == ""
	})
}

// TestAStartedRunWithoutAnIdIsIgnored: a followed_run start carries the id its
// end will match. One without an id can never be cleared, so it leaves the
// session's state as it was instead of wedging the row running (P5 4c).
func TestAStartedRunWithoutAnIdIsIgnored(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "started", "runId": "run-1"}); err != nil {
		t.Fatalf("followed_run started: %v", err)
	}
	waitFor(t, 2*time.Second, "the followed run marking the session busy", func() bool {
		return r.Sessions()["s-1"].followedRun == "run-1"
	})
	// An id-less start, then the real run's end. The notifications are applied
	// in the order they arrive, so an id-less start that had replaced the run
	// in flight would leave the end unmatched and the session busy for good.
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "started"}); err != nil {
		t.Fatalf("followed_run started without a runId: %v", err)
	}
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "ended", "runId": "run-1", "outcome": "done"}); err != nil {
		t.Fatalf("followed_run ended: %v", err)
	}
	waitFor(t, 2*time.Second, "the id-less start leaving the run in flight alone", func() bool {
		return !r.Sessions()["s-1"].Busy && !r.sessionAccepting("s-1")
	})
}

// TestAFollowedRunsApprovalIsBrokered: a run reported from another connection
// is in flight on this session, so its permission request waits for a
// decision instead of being denied. Without one, the same request is denied
// as it always was.
func TestAFollowedRunsApprovalIsBrokered(t *testing.T) {
	r, c := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// The bridge's own turn ends, so the session stops accepting: an approval
	// after it belongs to no run this bridge knows is in flight.
	if err := r.Prompt(ctx, "s-1", "hello"); err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	if r.sessionAccepting("s-1") {
		t.Fatal("the session still accepts after its own turn ended")
	}
	if _, err := r.child.Request(ctx, "test/ask_permission", nil); err != nil {
		t.Fatalf("permission trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "the runless approval denied", func() bool {
		return strings.Contains(c.StderrLog(), `"approved":false`)
	})
	if got := r.Pending("s-1"); got != "" {
		t.Fatalf("a runless approval parked as %q, want it denied", got)
	}

	// A followed run's start makes the session accepting again: the same
	// request now waits in Pending for a decision.
	if _, err := r.child.Request(ctx, "test/followed_run", map[string]any{"state": "started", "runId": "run-1"}); err != nil {
		t.Fatalf("followed_run started: %v", err)
	}
	waitFor(t, 2*time.Second, "the followed run accepting the session", func() bool {
		return r.sessionAccepting("s-1")
	})
	if _, err := r.child.Request(ctx, "test/ask_permission", nil); err != nil {
		t.Fatalf("permission trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "the followed run's approval parked", func() bool {
		return r.Pending("s-1") == "approval"
	})
	if err := r.ResolvePermission("", "tc-1", Decision{Approved: true}); err != nil {
		t.Fatalf("ResolvePermission: %v", err)
	}
	// The decision the bridge sends back is the one the child receives: the
	// waiter is unblocked with approval, not denied as a stale request.
	waitFor(t, 2*time.Second, "the followed run's approval reaching the child", func() bool {
		return strings.Contains(c.StderrLog(), `"approved":true`)
	})
}

// TestAFollowedRunsEndIsATurnEnd: a followed run's end becomes the
// bridge-side turn_end its clients already understand (decision 9), and a
// failed run's message rides as the event's error.
func TestAFollowedRunsEndIsATurnEnd(t *testing.T) {
	r, _ := newTestRegistry(t, "registry")
	ctx, cancel := testContext(t)
	defer cancel()

	var mu sync.Mutex
	var ends []map[string]any
	r.OnEvent = func(sessionId string, payload any) {
		m, ok := payload.(map[string]any)
		if !ok || m["type"] != "turn_end" {
			return
		}
		mu.Lock()
		ends = append(ends, m)
		mu.Unlock()
	}

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, p := range []map[string]any{
		{"state": "started", "runId": "run-1"},
		{"state": "ended", "runId": "run-1", "outcome": "cancelled"},
	} {
		if _, err := r.child.Request(ctx, "test/followed_run", p); err != nil {
			t.Fatalf("followed_run %v: %v", p, err)
		}
	}
	waitFor(t, 2*time.Second, "the cancelled run's turn_end", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ends) == 1
	})
	mu.Lock()
	if got := ends[0]["stopReason"]; got != "cancelled" {
		mu.Unlock()
		t.Fatalf("stopReason = %v, want cancelled", got)
	}
	if _, ok := ends[0]["error"]; ok {
		mu.Unlock()
		t.Fatalf("a cancelled run's turn_end carried an error: %v", ends[0])
	}
	mu.Unlock()

	for _, p := range []map[string]any{
		{"state": "started", "runId": "run-2"},
		{"state": "ended", "runId": "run-2", "outcome": "failed", "error": "the run blew up"},
	} {
		if _, err := r.child.Request(ctx, "test/followed_run", p); err != nil {
			t.Fatalf("followed_run %v: %v", p, err)
		}
	}
	waitFor(t, 2*time.Second, "the failed run's turn_end", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(ends) == 2
	})
	mu.Lock()
	defer mu.Unlock()
	if got := ends[1]["error"]; got != "the run blew up" {
		t.Fatalf("error = %v, want the run's own message", got)
	}
	if _, ok := ends[1]["stopReason"]; ok {
		t.Fatalf("a failed run's turn_end carried a stop reason: %v", ends[1])
	}
}

// TestALateEndDoesNotHideTheBridgesTurn: an ended for an earlier run clears
// that run without clearing the bridge's own prompt, which is still in
// flight.
//
// The prompt is held by the fake's own handler, and the earlier run's end is
// injected straight onto the pipe: the helper child's script answers requests
// one at a time, so it cannot report a run end while a prompt is in flight.
func TestALateEndDoesNotHideTheBridgesTurn(t *testing.T) {
	fake := newFakeAgent()
	release := make(chan struct{})
	fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "session/prompt" {
			<-release
			return map[string]any{"stopReason": "end_turn"}, nil, true
		}
		return nil, nil, false
	}
	c := &Child{Transport: fake}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r := NewRegistry(c)
	ctx, cancel := testContext(t)
	defer cancel()

	id, err := r.New(ctx, AgentPath("/tmp/work"), "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// An earlier run is in flight on another connection...
	fake.notify("session/update", map[string]any{
		"sessionId": id,
		"update":    map[string]any{"kind": "followed_run", "state": "started", "runId": "run-1"},
	})
	waitFor(t, 2*time.Second, "the followed run marking the session busy", func() bool {
		return r.Sessions()[id].Busy && r.Sessions()[id].followedRun == "run-1"
	})
	// ...and the bridge's own prompt starts on top of it.
	promptErr := make(chan error, 1)
	go func() { promptErr <- r.Prompt(ctx, id, "hello") }()
	waitFor(t, 2*time.Second, "the bridge's own turn starting", func() bool {
		return r.Sessions()[id].ownTurn
	})
	fake.notify("session/update", map[string]any{
		"sessionId": id,
		"update":    map[string]any{"kind": "followed_run", "state": "ended", "runId": "run-1", "outcome": "done"},
	})
	waitFor(t, 2*time.Second, "the earlier run cleared", func() bool {
		return r.Sessions()[id].followedRun == ""
	})
	if !r.Sessions()[id].Busy {
		t.Fatal("a late end cleared the session while the bridge's own prompt was in flight")
	}
	close(release)
	if err := <-promptErr; err != nil {
		t.Fatalf("Prompt: %v", err)
	}
	waitFor(t, 2*time.Second, "the bridge's own prompt ending the session", func() bool {
		return !r.Sessions()[id].Busy && r.Sessions()[id].ownTurn == false
	})
}

// TestAFleetAgentsSessionIsFollowed: a spawn follows the session it created,
// and a restart's resume follows it again — the follow lived in the process
// that died (P5 4c).
func TestAFleetAgentsSessionIsFollowed(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	ctx := ctlContext(t)

	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "one"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	fake := agentOf(id)
	if fake == nil {
		t.Fatal("the spawn built no agent child")
	}
	waitFor(t, 5*time.Second, "the spawn following its session", func() bool {
		return len(fake.calls("session/follow")) == 1
	})
	if got := fake.calls("session/follow")[0]; !strings.Contains(got, `"sessionId":"s-1"`) {
		t.Fatalf("session/follow params = %s, want the new session's id", got)
	}

	fake.die()
	waitFor(t, 10*time.Second, "the restart following the session again", func() bool {
		return len(fake.calls("session/follow")) == 2
	})
}

// TestAnAgentWithoutFollowIsLeftAsItWas: an agent that answers
// method-not-found still spawns and keeps behaving as it did. The session
// records that the bridge asked, which is what a restart retries, but the
// report it never accepted is not implied.
func TestAnAgentWithoutFollowIsLeftAsItWas(t *testing.T) {
	f := testFleet(t)
	bin, args, env := helperCommand("registry-nofollow")
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{MarshalBin: bin, Args: args, Env: env}, nil }

	id, err := f.Spawn(ctlContext(t), "/home/u/a", SpawnOptions{Name: "one"})
	if err != nil {
		t.Fatalf("a spawn against an agent without session/follow: %v", err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtimeForAgent: %v", err)
	}
	info, ok := rt.reg.Sessions()["s-1"]
	if !ok {
		t.Fatalf("the spawn's session is not tracked: %+v", rt.reg.Sessions())
	}
	if !info.followAsked {
		t.Fatal("the follow attempt was not recorded for the session")
	}
	if info.Busy || info.followedRun != "" {
		t.Fatalf("an agent without session/follow marked the session busy: %+v", info)
	}
	waitFor(t, 2*time.Second, "the follow attempt in the child's log", func() bool {
		return strings.Contains(rt.child.StderrLog(), "helper saw request session/follow")
	})
}

// TestATransientFollowFailureIsRetriedAfterARestart: the session records the
// follow request, not the reply, so a follow the agent never confirmed (a
// spawn's request context cancelled under it) is asked again by the restart's
// resume instead of leaving the session unfollowed for its life (P5 4c).
func TestATransientFollowFailureIsRetriedAfterARestart(t *testing.T) {
	fake := newFakeAgent()
	// Only the fake's own read goroutine touches the counter.
	var follows int
	fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method != "session/follow" {
			return nil, nil, false
		}
		follows++
		if follows == 1 {
			return nil, &rpcError{Code: -32603, Message: "the request context was cancelled"}, true
		}
		return nil, nil, false
	}
	c := &Child{Transport: fake}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	r := NewRegistry(c)
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := r.Follow(ctx, "s-1"); err == nil {
		t.Fatal("the injected follow failure was not reported")
	}
	if info, ok := r.lookup("s-1"); !ok || !info.followAsked {
		t.Fatalf("a failed follow was not recorded as asked: %+v", info)
	}
	// The replacement process needs the follow too, failed request or not.
	r.resumeAll()
	if got := len(fake.calls("session/follow")); got != 2 {
		t.Fatalf("follow calls after the restart = %d, want the failed attempt retried", got)
	}
	if got := fake.calls("session/follow")[1]; !strings.Contains(got, `"sessionId":"s-1"`) {
		t.Fatalf("the retried follow's params = %s, want the session's id", got)
	}
}

// TestAFollowWarningIsForgottenWithItsSession: the once-per-session log of an
// older agent's missing session/follow is dropped with the session record, so
// the map tracks live sessions rather than growing for the registry's
// lifetime (P5 4c).
func TestAFollowWarningIsForgottenWithItsSession(t *testing.T) {
	removals := []struct {
		name   string
		remove func(*Registry, context.Context, string) error
	}{
		{"delete", func(r *Registry, ctx context.Context, id string) error { return r.Delete(ctx, id) }},
		{"close", func(r *Registry, ctx context.Context, id string) error { return r.Close(ctx, id) }},
		{"forget", func(r *Registry, _ context.Context, id string) error { r.forget(id); return nil }},
	}
	for _, tc := range removals {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newTestRegistry(t, "registry-nofollow")
			ctx, cancel := testContext(t)
			defer cancel()

			if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
				t.Fatalf("New: %v", err)
			}
			if err := r.Follow(ctx, "s-1"); !errors.Is(err, ErrUnsupported{Feature: "follow"}) {
				t.Fatalf("Follow on an older agent = %v, want ErrUnsupported", err)
			}
			r.mu.Lock()
			warned := r.followWarned["s-1"]
			r.mu.Unlock()
			if !warned {
				t.Fatal("the missing session/follow was not logged for the session")
			}
			if err := tc.remove(r, ctx, "s-1"); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			r.mu.Lock()
			_, kept := r.followWarned["s-1"]
			r.mu.Unlock()
			if kept {
				t.Fatalf("the follow log outlived the session record removed by %s", tc.name)
			}
		})
	}
}

// setLastActive makes id's record claim the activity at, so a quiet-rule test
// need not sleep to age one.
func setLastActive(r *Registry, id string, at time.Time) {
	r.mu.Lock()
	if info, ok := r.sessions[id]; ok {
		info.lastActive = at
	}
	r.mu.Unlock()
}

// TestQuietSince: a child is quiet when it has no session, when none of its
// sessions has a viewer, or when none of them was active after the cutoff
// (decision 3).
func TestQuietSince(t *testing.T) {
	cutoff := time.Now()
	cases := []struct {
		name  string
		build func(r *Registry)
		quiet bool
	}{
		{
			name:  "no sessions",
			build: func(r *Registry) {},
			quiet: true,
		},
		{
			// A session nobody watches is not a reason to keep the child
			// busy, however recently it ran.
			name: "sessions with no viewer and recent activity",
			build: func(r *Registry) {
				r.track("s-1", AgentPath("/repo"))
				setLastActive(r, "s-1", cutoff.Add(time.Minute))
			},
			quiet: true,
		},
		{
			name: "a viewer and activity before the cutoff",
			build: func(r *Registry) {
				r.track("s-1", AgentPath("/repo"))
				r.attachViewer("s-1")
				setLastActive(r, "s-1", cutoff.Add(-time.Minute))
			},
			quiet: true,
		},
		{
			name: "a viewer and activity after the cutoff",
			build: func(r *Registry) {
				r.track("s-1", AgentPath("/repo"))
				r.attachViewer("s-1")
				setLastActive(r, "s-1", cutoff.Add(time.Minute))
			},
			quiet: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRegistry(&Child{})
			tc.build(r)
			if got := r.quietSince(cutoff); got != tc.quiet {
				t.Fatalf("quietSince(%v) = %v, want %v", cutoff, got, tc.quiet)
			}
		})
	}
}

// pk finds the parked key that carries id, whichever session issued it, so a
// test that parks one request can look it up by the id it chose. A request
// that is not parked yields a key that is not in the map. Tests with two
// requests on one id name the key themselves.
func pk[V any](parked map[requestKey]V, id string) requestKey {
	for key := range parked {
		if key.ID == id {
			return key
		}
	}
	return requestKey{ID: id}
}
