package bridge

// This file pins the Child's request-cancellation and stop-confirmation
// lifecycle: a child request must not leak the cancel func registered for it, and
// a stop signal that races an exit must wait for that exit rather than reporting
// an unconfirmable stop.

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"sync"
	"testing"
	"time"
)

// TestAnswerRequestCancelsContextOnReturn: readLoop registers a cancel func per
// child request so a later $/cancel_request can end it. The handler's own
// return must release it too, or every answered request leaks its context for
// the life of the process.
func TestAnswerRequestCancelsContextOnReturn(t *testing.T) {
	c := &Child{Transport: newFakeTransport()}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	var handled context.Context
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		handled = ctx
		return map[string]any{"ok": true}, nil
	}
	const key = "1"
	req := &inboundRequest{cancel: cancel}
	c.inboundMu.Lock()
	c.inbound[key] = req
	c.inboundMu.Unlock()

	c.answerRequest(ctx, req, key, json.RawMessage(key), "session/request_permission", nil)

	if handled == nil {
		t.Fatal("the handler never ran")
	}
	if served := handled; served.Err() == nil {
		t.Fatal("the request's context outlived its handler: the registered cancel func leaked")
	}
	c.inboundMu.Lock()
	_, kept := c.inbound[key]
	c.inboundMu.Unlock()
	if kept {
		t.Fatal("the answered request kept its inbound entry")
	}
}

// exitedOnSignalTransport is a transport whose generation has already exited by
// the time the bridge signals it: Signal reports os.ErrProcessDone while the
// generation's pipes close and Wait returns, exactly as a real exit racing the
// signal does.
type exitedOnSignalTransport struct {
	*fakeTransport
}

func (e *exitedOnSignalTransport) Signal(sig os.Signal) error {
	// The exit still happens: the pipe closes and Wait returns, so the bridge
	// can observe it.
	_ = e.fakeTransport.Signal(sig)
	return os.ErrProcessDone
}

// TestStopConfirmedWaitsOnErrProcessDone: a stop signal that finds the process
// already gone is not a failed stop. stopConfirmed must wait for the exit it can
// still observe, so a caller that retains work on an unconfirmed stop frees its
// slot on real evidence.
func TestStopConfirmedWaitsOnErrProcessDone(t *testing.T) {
	tr := &exitedOnSignalTransport{fakeTransport: newFakeTransport()}
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- c.stopConfirmed() }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stopConfirmed = %v, want nil for a process that already exited", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stopConfirmed neither waited for nor reported the exit")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("stopConfirmed returned before the generation was gone")
	}
}

// TestDuplicateRequestIDSupersedesTheEarlierRequest: a child may reuse a raw
// id while an earlier request is still in flight. Registering the second must
// cancel the first rather than replace it silently, and the superseded
// request's own return must leave the registration that replaced it in place
// so a later $/cancel_request still reaches the live request.
func TestDuplicateRequestIDSupersedesTheEarlierRequest(t *testing.T) {
	c := &Child{}
	c.inboundMu.Lock()
	c.inbound = make(map[string]*inboundRequest)
	c.inboundMu.Unlock()
	c.pendMu.Lock()
	c.pending = make(map[int]chan requestResult)
	c.pendMu.Unlock()

	var mu sync.Mutex
	var calls int
	firstCancelled := make(chan struct{})
	secondCancelled := make(chan struct{})
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		<-ctx.Done()
		if n == 1 {
			close(firstCancelled)
		} else {
			close(secondCancelled)
		}
		return nil, ctx.Err()
	}

	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	go c.readLoop(pr)
	defer func() { _ = pw.Close() }()

	frame := []byte(`{"jsonrpc":"2.0","id":1,"method":"session/request_permission"}` + "\n")
	if _, err := pw.Write(frame); err != nil {
		t.Fatalf("write the first frame: %v", err)
	}
	waitFor(t, 2*time.Second, "the first request registered", func() bool {
		c.inboundMu.Lock()
		defer c.inboundMu.Unlock()
		return c.inbound["1"] != nil
	})
	if _, err := pw.Write(frame); err != nil {
		t.Fatalf("write the second frame: %v", err)
	}
	select {
	case <-firstCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the request a reused id superseded was never cancelled")
	}
	// The superseded handler returns on its own goroutine and runs its
	// deferred cleanup there; before the registration type, that cleanup
	// deleted the entry the second request had just installed.
	time.Sleep(100 * time.Millisecond)
	c.inboundMu.Lock()
	_, kept := c.inbound["1"]
	c.inboundMu.Unlock()
	if !kept {
		t.Fatal("the superseded request's return unregistered the request that replaced it")
	}
	// And a cancel for the id must still reach the live request.
	c.handleCancelRequest(json.RawMessage(`{"id":1}`))
	select {
	case <-secondCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("a $/cancel_request missed the live request after an id was reused")
	}
}

// testCtx is a bounded context for a helper-process request.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}
