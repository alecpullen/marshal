package bridge

// This file pins the Child's request-cancellation and stop-confirmation
// lifecycle: a child request must not leak the cancel func registered for it, and
// a stop signal that races an exit must wait for that exit rather than reporting
// an unconfirmable stop.

import (
	"context"
	"encoding/json"
	"os"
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
	c.inboundMu.Lock()
	c.inbound[key] = cancel
	c.inboundMu.Unlock()

	c.answerRequest(ctx, cancel, key, json.RawMessage(key), "session/request_permission", nil)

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

// testCtx is a bounded context for a helper-process request.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}
