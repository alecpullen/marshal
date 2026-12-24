package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/extagent"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Len()
}

func (l *lockedBuffer) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]byte(nil), l.buf.Bytes()...)
}

func (l *lockedBuffer) String() string {
	return string(l.Bytes())
}

// --- Helpers for async tests ---

func mustMarshalWrite(t *testing.T, w io.Writer, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	b = append(b, '\n')
	if _, err := w.Write(b); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func pollUntil(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// sentFrames decodes every JSON frame the peer has been sent so far.
func sentFrames(out *lockedBuffer) []map[string]any {
	var frames []map[string]any
	for _, line := range bytes.Split(out.Bytes(), []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal(line, &frame); err != nil {
			continue
		}
		frames = append(frames, frame)
	}
	return frames
}

// waitForSentFrames waits until the peer has received at least want frames.
func waitForSentFrames(t *testing.T, out *lockedBuffer, want int) []map[string]any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		frames := sentFrames(out)
		if len(frames) >= want {
			return frames
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d sent frames; got %d", want, len(frames))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServerInitialize(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}` + "\n")
	out := &bytes.Buffer{}
	srv := NewServer(in, out)
	srv.Handle("initialize", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"protocolVersion": 1,
			"agent":           map[string]any{"name": "Marshal"},
		}, nil
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}

	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if !scan.Scan() {
		t.Fatalf("no response line written; buf=%q", out.String())
	}
	var resp Response
	if err := json.Unmarshal(scan.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v; line=%q", err, scan.Text())
	}
	if resp.ID == nil || string(*resp.ID) != "1" {
		t.Fatalf("resp.ID = %v, want 1", resp.ID)
	}
	if resp.Error != nil {
		t.Fatalf("resp.Error = %+v", resp.Error)
	}
	m, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("resp.Result type = %T", resp.Result)
	}
	if m["protocolVersion"] != float64(1) {
		t.Fatalf("protocolVersion = %v", m["protocolVersion"])
	}
	agent, ok := m["agent"].(map[string]any)
	if !ok || agent["name"] != "Marshal" {
		t.Fatalf("agent = %v", m["agent"])
	}
}

func TestServerNotificationNoResponse(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","method":"event"}` + "\n")
	out := &bytes.Buffer{}
	srv := NewServer(in, out)
	srv.Handle("event", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected no output for notification, got %q", out.String())
	}
}

func TestServerParseErrorEmitsNullID(t *testing.T) {
	// Malformed JSON: not a valid JSON-RPC request. The server must
	// emit a parse-error response with id: null per JSON-RPC 2.0.
	in := strings.NewReader("{not valid json}\n")
	out := &bytes.Buffer{}
	srv := NewServer(in, out)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
	line := strings.TrimSpace(out.String())
	if line == "" {
		t.Fatal("expected a parse-error response line")
	}
	// The response must contain "id":null literally (not omit id).
	if !strings.Contains(line, `"id":null`) {
		t.Fatalf("parse-error response missing id:null: %q", line)
	}
	var resp Response
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatalf("unmarshal: %v; line=%q", err, line)
	}
	if resp.Error == nil || resp.Error.Code != parseError {
		t.Fatalf("expected parse error, got %+v", resp)
	}
}

func TestServerUnknownMethod(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"nope"}` + "\n")
	out := &bytes.Buffer{}
	srv := NewServer(in, out)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve() error = %v", err)
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if !scan.Scan() {
		t.Fatalf("expected error response line")
	}
	var resp Response
	if err := json.Unmarshal(scan.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == nil {
		t.Fatalf("expected error for unknown method, got %+v", resp)
	}
}

// TestServerReadsOutboundResponseWhileInboundHandlerRuns is the primary
// nonblocking-reader regression. A prompt handler calls Request to ask
// for permission; the synchronous reader deadlocks because it cannot
// read the permission response while the handler runs.
func TestServerReadsOutboundResponseWhileInboundHandlerRuns(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	srv.Handle("session/prompt", func(ctx context.Context, params json.RawMessage) (any, error) {
		var decision struct {
			Approved bool `json:"approved"`
		}
		if err := srv.Request(ctx, "session/request_permission",
			map[string]any{"sessionId": "s1"}, &decision); err != nil {
			return nil, err
		}
		return map[string]any{"approved": decision.Approved}, nil
	})

	go srv.Serve(context.Background())

	// Send the prompt request
	mustMarshalWrite(t, pw, map[string]any{
		"jsonrpc": "2.0", "id": float64(1), "method": "session/prompt",
		"params": map[string]any{"sessionId": "s1"},
	})

	// Wait for the outbound request to appear in stdout
	var sentID string
	pollUntil(t, 2*time.Second, func() bool {
		if out.Len() == 0 {
			return false
		}
		lines := bytes.SplitN(bytes.TrimSpace(out.Bytes()), []byte{'\n'}, 2)
		if len(lines) == 0 {
			return false
		}
		var sent map[string]any
		if json.Unmarshal(lines[0], &sent) != nil {
			return false
		}
		id, _ := sent["id"].(string)
		sentID = id
		return id != ""
	})
	if sentID == "" {
		t.Fatal("no outbound request written (timeout — likely deadlocked)")
	}

	// Send the response to the outbound request
	mustMarshalWrite(t, pw, map[string]any{
		"jsonrpc": "2.0", "id": sentID, "result": map[string]any{"approved": true},
	})

	// Wait for the prompt response to appear in output
	var promptResp *Response
	pollUntil(t, 2*time.Second, func() bool {
		if out.Len() == 0 {
			return false
		}
		sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
		for sc.Scan() {
			var resp Response
			if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
				continue
			}
			if resp.ID != nil && string(*resp.ID) == "1" {
				promptResp = &resp
				return true
			}
		}
		return false
	})
	if promptResp == nil {
		t.Fatal("no prompt response within 2 seconds (deadlock)")
	}
	if promptResp.Error != nil {
		t.Fatalf("prompt response error: %+v", promptResp.Error)
	}
	m, ok := promptResp.Result.(map[string]any)
	if !ok || m["approved"] != true {
		t.Fatalf("prompt result = %+v", promptResp.Result)
	}

	pw.Close()
}

// TestServerResponsesCorrelateWhenHandlersFinishOutOfOrder verifies that
// two concurrent handlers produce responses whose wire order matches
// completion order, not request order.
func TestServerResponsesCorrelateWhenHandlersFinishOutOfOrder(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	block1 := make(chan struct{})
	srv.Handle("slow", func(ctx context.Context, params json.RawMessage) (any, error) {
		<-block1
		return "first", nil
	})
	srv.Handle("fast", func(ctx context.Context, params json.RawMessage) (any, error) {
		return "second", nil
	})

	go srv.Serve(context.Background())

	// Send both requests — both are already buffered in the pipe
	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(1), "method": "slow"})
	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(2), "method": "fast"})

	// Give the fast handler time to finish (async dispatch)
	time.Sleep(200 * time.Millisecond)

	// Unblock slow handler
	close(block1)
	time.Sleep(100 * time.Millisecond)

	// Parse output — must have response 2 then response 1
	sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	var responses []Response
	for sc.Scan() {
		var resp Response
		if err := json.Unmarshal(sc.Bytes(), &resp); err == nil && resp.ID != nil {
			responses = append(responses, resp)
		}
	}

	if len(responses) != 2 {
		t.Fatalf("expected 2 responses, got %d: %+v", len(responses), responses)
	}
	if string(*responses[0].ID) != "2" {
		t.Fatalf("first response should have id 2 (fast), got %s", string(*responses[0].ID))
	}
	if string(*responses[1].ID) != "1" {
		t.Fatalf("second response should have id 1 (slow), got %s", string(*responses[1].ID))
	}

	pw.Close()
}

// TestServerIgnoresUnmatchedResponse verifies that an ID/result frame
// with no pending outbound waiter is silently discarded.
func TestServerIgnoresUnmatchedResponse(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	// Register a handler so we don't get method-not-found for it
	_ = srv // no handler needed — unmatched frames are ignored

	go srv.Serve(context.Background())

	// Send a response frame with no matching waiter
	mustMarshalWrite(t, pw, map[string]any{
		"jsonrpc": "2.0", "id": "nonexistent-42", "result": "hello",
	})

	time.Sleep(100 * time.Millisecond)

	if out.Len() != 0 {
		t.Fatalf("expected no output for unmatched response, got %q", out.String())
	}

	pw.Close()
}

// TestServerNotificationRunsWithoutResponse verifies that a notification
// frame runs the handler but produces no output.
func TestServerNotificationRunsWithoutResponse(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	handled := make(chan struct{})
	srv.Handle("event", func(ctx context.Context, params json.RawMessage) (any, error) {
		close(handled)
		return map[string]any{"ok": true}, nil
	})

	go srv.Serve(context.Background())

	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "method": "event"})

	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("handler was not called for notification")
	}

	if out.Len() != 0 {
		t.Fatalf("expected no output for notification, got %q", out.String())
	}

	pw.Close()
}

// TestServerEOFReleasesOutboundWaiter verifies that closing the transport
// releases a blocked Request with a "connection closed" error.
func TestServerEOFReleasesOutboundWaiter(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	go srv.Serve(context.Background())

	reqErr := make(chan error, 1)
	go func() {
		reqErr <- srv.Request(context.Background(), "test", map[string]any{}, nil)
	}()

	// Wait for the outbound request to be sent
	time.Sleep(50 * time.Millisecond)

	// Close the pipe — should release the waiter
	pw.Close()

	select {
	case err := <-reqErr:
		if err == nil || !strings.Contains(err.Error(), "connection closed") {
			t.Fatalf("expected 'connection closed' error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Request was not released by EOF")
	}

	// Drain serveErr
	_ = out // Serve may or may not return; ignore
}

// TestServerCancellationJoinsHandlers verifies that cancelling the parent
// context causes the handler to return (via context cancellation) before
// Serve returns.
func TestServerCancellationJoinsHandlers(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	handlerReturned := make(chan struct{})
	srv.Handle("wait", func(ctx context.Context, params json.RawMessage) (any, error) {
		<-ctx.Done()
		close(handlerReturned)
		return nil, ctx.Err()
	})

	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ctx)
	}()

	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(1), "method": "wait"})

	// Let handler start
	time.Sleep(50 * time.Millisecond)

	// Cancel parent context
	cancel()

	// Handler must return before (or very shortly after) Serve
	select {
	case <-handlerReturned:
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancellation")
	}

	select {
	case err := <-serveErr:
		if err == nil {
			t.Fatal("expected Serve to return an error after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after cancellation")
	}

	pw.Close()
}

// TestServerShutdownHonorsBound verifies that when a handler ignores
// context cancellation, Serve still returns within handlerShutdownTimeout.
func TestServerShutdownHonorsBound(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)
	srv.handlerShutdownTimeout = 50 * time.Millisecond

	block := make(chan struct{})
	// Intentionally context-ignoring to exercise the timeout path.
	// This is NOT a recommended handler pattern; real handlers SHOULD
	// select on ctx.Done() alongside their blocking operation.
	srv.Handle("block", func(ctx context.Context, params json.RawMessage) (any, error) {
		<-block // never closed — handler ignores cancellation
		return nil, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ctx)
	}()

	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(1), "method": "block"})

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-serveErr:
		if err != nil && !strings.Contains(err.Error(), "deadline") && !strings.Contains(err.Error(), "timeout") {
			t.Fatalf("expected deadline/timeout error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return within shutdown bound")
	}

	close(block) // prevent goroutine leak
	pw.Close()
}

// writeFailer returns a sentinel error on every Write call.
type writeFailer struct {
	err error
}

func (w *writeFailer) Write(p []byte) (int, error) {
	return 0, w.err
}

// TestServerResponseWriteFailureStopsServe verifies that a failed response
// encode causes Serve to exit with the underlying error.
func TestServerResponseWriteFailureStopsServe(t *testing.T) {
	sentinel := errors.New("write failure")

	pr, pw := io.Pipe()
	out := &writeFailer{err: sentinel}
	srv := NewServer(pr, out)

	srv.Handle("test", func(ctx context.Context, params json.RawMessage) (any, error) {
		return "ok", nil
	})

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(context.Background())
	}()

	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(1), "method": "test"})

	select {
	case err := <-serveErr:
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected sentinel error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after write failure")
	}

	pw.Close()
}

// TestServerOutboundRequestReceivesResponse exercises the outbound
// request path: pre-load the editor's stdin with a response frame
// (keyed to a placeholder id), then have the test goroutine send a
// request, extract the assigned id, and feed a matching response back
// into the pipe. Serve reads the response and routes it via the
// outbound id map.
func TestServerOutboundRequestReceivesResponse(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(context.Background())
	}()

	type result struct {
		Approved bool   `json:"approved"`
		Edited   string `json:"edited,omitempty"`
	}
	resCh := make(chan result, 1)
	reqErr := make(chan error, 1)
	go func() {
		var got result
		err := srv.Request(context.Background(), "session/request_permission",
			map[string]any{"toolName": "shell.run"}, &got)
		resCh <- got
		reqErr <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if out.Len() > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if out.Len() == 0 {
		t.Fatalf("no request written to stdout")
	}
	var sent map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &sent); err != nil {
		t.Fatalf("unmarshal sent request: %v", err)
	}
	id, _ := sent["id"].(string)
	if id == "" {
		t.Fatalf("sent id = %v, want non-empty string", sent["id"])
	}

	respFrame := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"approved": true, "edited": "rm tmp.bak"},
	}
	rb, _ := json.Marshal(respFrame)
	if _, err := pw.Write(append(rb, '\n')); err != nil {
		t.Fatalf("write response: %v", err)
	}

	select {
	case got := <-resCh:
		if !got.Approved || got.Edited != "rm tmp.bak" {
			t.Fatalf("result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Request never returned")
	}
	if err := <-reqErr; err != nil {
		t.Fatalf("Request error: %v", err)
	}
	pw.Close()
	select {
	case err := <-serveErr:
		if err != nil && err != context.Canceled && err.Error() != "EOF" {
			t.Logf("Serve returned: %v", err)
		}
	case <-time.After(time.Second):
		t.Logf("Serve did not return; harmless in pipe EOF race")
	}
}

// TestACancelledOutboundRequestTellsThePeer verifies that an outbound request
// whose context ends before an answer tells the peer with $/cancel_request for
// its own id, and still returns the context's error.
func TestACancelledOutboundRequestTellsThePeer(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(context.Background())
	}()

	ctx, cancel := context.WithCancel(context.Background())
	reqErr := make(chan error, 1)
	go func() {
		reqErr <- srv.Request(ctx, "session/request_permission",
			map[string]any{"toolName": "shell.run"}, nil)
	}()

	frames := waitForSentFrames(t, out, 1)
	id, _ := frames[0]["id"].(string)
	if id == "" {
		t.Fatalf("sent id = %v, want non-empty string", frames[0]["id"])
	}

	cancel()

	select {
	case err := <-reqErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Request error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Request did not return after its context was cancelled")
	}

	frames = waitForSentFrames(t, out, 2)
	var cancelFrame map[string]any
	for _, frame := range frames {
		if frame["method"] != acpwire.MethodCancelRequest {
			continue
		}
		params, _ := frame["params"].(map[string]any)
		if got, _ := params["id"].(string); got == id {
			cancelFrame = frame
			break
		}
	}
	if cancelFrame == nil {
		t.Fatalf("no %s naming %q reached the peer; sent frames: %v",
			acpwire.MethodCancelRequest, id, frames)
	}

	pw.Close()
	select {
	case <-serveErr:
	case <-time.After(time.Second):
		t.Log("Serve did not return; harmless in pipe EOF race")
	}
}

// TestAnAnsweredOutboundRequestSendsNoCancel verifies that an ordinary answered
// request tells the peer nothing about cancellation.
func TestAnAnsweredOutboundRequestSendsNoCancel(t *testing.T) {
	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(context.Background())
	}()

	reqErr := make(chan error, 1)
	go func() {
		var got struct {
			Approved bool `json:"approved"`
		}
		reqErr <- srv.Request(context.Background(), "session/request_permission",
			map[string]any{"toolName": "shell.run"}, &got)
	}()

	frames := waitForSentFrames(t, out, 1)
	id, _ := frames[0]["id"].(string)
	if id == "" {
		t.Fatalf("sent id = %v, want non-empty string", frames[0]["id"])
	}
	respFrame := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"approved": true},
	}
	rb, _ := json.Marshal(respFrame)
	if _, err := pw.Write(append(rb, '\n')); err != nil {
		t.Fatalf("write response: %v", err)
	}

	select {
	case err := <-reqErr:
		if err != nil {
			t.Fatalf("Request error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Request never returned")
	}

	// A cancel for an answered request would already be on the wire when
	// Request returned; poll a short window anyway, in case of an ordering bug.
	for _, frame := range sentFrames(out) {
		if frame["method"] == acpwire.MethodCancelRequest {
			t.Fatalf("an answered request sent %s: %v", acpwire.MethodCancelRequest, frame)
		}
	}
	pollUntil(t, 200*time.Millisecond, func() bool {
		for _, frame := range sentFrames(out) {
			if frame["method"] == acpwire.MethodCancelRequest {
				t.Fatalf("an answered request sent %s: %v", acpwire.MethodCancelRequest, frame)
			}
		}
		return false
	})

	pw.Close()
	select {
	case <-serveErr:
	case <-time.After(time.Second):
		t.Log("Serve did not return; harmless in pipe EOF race")
	}
}

// --- F-CON-52: Non-blocking outbound channel sends ---

func TestDeliverOutboundDoesNotBlockOnFullChannel(t *testing.T) {
	s := &Server{
		outbound: make(map[string]chan outboundResult),
	}
	id := json.RawMessage(`"abc"`)
	ch := make(chan outboundResult, 1)
	ch <- outboundResult{response: &Response{}} // pre-fill buffer
	s.outbound["abc"] = ch

	done := make(chan bool, 1)
	go func() {
		_ = s.deliverOutbound(&id, []byte(`{"jsonrpc":"2.0","id":"abc","result":{}}`))
		done <- true
	}()
	select {
	case <-done:
		// ok
	case <-time.After(200 * time.Millisecond):
		t.Fatal("deliverOutbound blocked on a full waiter channel (F-CON-52)")
	}
}

func TestServeDrainsBufferedFramesOnEOF(t *testing.T) {
	// Write two frames, then close input. Both frames should be
	// handled before Serve returns, even if scannerDone and frames
	// are both ready when the select runs.
	var handledMu sync.Mutex
	var handled []string

	pr, pw := io.Pipe()
	out := &lockedBuffer{}
	srv := NewServer(pr, out)
	srv.Handle("ping", func(ctx context.Context, params json.RawMessage) (any, error) {
		handledMu.Lock()
		handled = append(handled, "ping")
		handledMu.Unlock()
		return map[string]any{"ok": true}, nil
	})

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(context.Background()) }()

	// Write two frames, then close the pipe.
	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(1), "method": "ping"})
	mustMarshalWrite(t, pw, map[string]any{"jsonrpc": "2.0", "id": float64(2), "method": "ping"})
	pw.Close()

	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after EOF")
	}

	handledMu.Lock()
	defer handledMu.Unlock()
	if len(handled) < 2 {
		t.Fatalf("expected at least 2 handled frames, got %d: %v", len(handled), handled)
	}
}

func TestFailOutboundClosesOldChannels(t *testing.T) {
	s := &Server{
		outbound: make(map[string]chan outboundResult),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ch := make(chan outboundResult, 1)
	s.outbound["abc"] = ch

	s.failOutbound(errors.New("test close"))

	// First receive: the error sent by failOutbound.
	res, ok := <-ch
	if !ok {
		t.Fatal("channel was closed before delivering the error")
	}
	if res.err == nil {
		t.Fatal("expected error in channel, got nil")
	}
	// Second receive: channel should now be closed.
	_, ok = <-ch
	if ok {
		t.Fatal("expected channel to be closed after error was consumed")
	}
}

func TestDeliverOutboundQueuesSecondResponseInBuffer2(t *testing.T) {
	s := &Server{
		outbound: make(map[string]chan outboundResult),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	id := json.RawMessage(`"abc"`)
	// Buffer 2: pre-fill with one response, second should queue (not drop).
	ch := make(chan outboundResult, 2)
	ch <- outboundResult{response: &Response{}}
	s.outbound["abc"] = ch

	done := make(chan bool, 1)
	go func() {
		_ = s.deliverOutbound(&id, []byte(`{"jsonrpc":"2.0","id":"abc","result":{}}`))
		done <- true
	}()
	select {
	case <-done:
		// ok — second response queued
	case <-time.After(200 * time.Millisecond):
		t.Fatal("deliverOutbound blocked on a 2-buffer with 1 pre-filled (should queue)")
	}

	// Drain both
	<-ch
	res := <-ch
	if res.response == nil {
		t.Fatal("second queued response was nil")
	}
}

func TestFailOutboundDoesNotBlockOnFullChannel(t *testing.T) {
	s := &Server{
		outbound: make(map[string]chan outboundResult),
		closed:   true,
	}
	full := make(chan outboundResult, 1)
	full <- outboundResult{response: &Response{}}
	s.outbound["full"] = full
	open := make(chan outboundResult, 1)
	s.outbound["open"] = open

	done := make(chan struct{})
	go func() {
		s.failOutbound(errors.New("test close"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("failOutbound blocked on a full waiter channel (F-CON-52)")
	}
	// The "open" waiter should have received the error.
	select {
	case res := <-open:
		if res.err == nil {
			t.Fatal("open waiter received no error")
		}
	default:
		t.Fatal("open waiter did not receive the fail error")
	}
}

// --- Wire harness used by the integration_test.go TestACPWire* tests ---

// wireHarness drives a Server through real newline-delimited JSON. Input
// is fed via an io.Pipe; output is read by a scanner goroutine that
// decodes each line into a map[string]any. next() has a 2-second
// timeout; close() closes the input pipe and waits for both the
// scanner and Serve to finish, failing the test on any non-nil error.
//
// responses caches response frames (frames with a non-empty id) keyed
// by id, so the test can request a particular id even if the matching
// frame was read by a previous readResponse call.
type wireHarness struct {
	inputWriter *io.PipeWriter
	frames      <-chan map[string]any
	responses   map[string]map[string]any
	scannerErr  <-chan error
	serveErr    <-chan error
}

func newWireHarness(t *testing.T, configure func(*Server)) *wireHarness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(inR, outW)
	if configure != nil {
		configure(srv)
	}
	frames := make(chan map[string]any, 512)
	scannerErr := make(chan error, 1)
	serveErr := make(chan error, 1)

	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var f map[string]any
			if err := json.Unmarshal([]byte(line), &f); err != nil {
				scannerErr <- fmt.Errorf("wire harness: decode frame: %w (line=%q)", err, line)
				return
			}
			frames <- f
		}
		if err := sc.Err(); err != nil {
			scannerErr <- fmt.Errorf("wire harness: scanner: %w", err)
			return
		}
		scannerErr <- nil
	}()

	go func() {
		serveErr <- srv.Serve(context.Background())
		// Close the output pipe once Serve returns so the scanner
		// goroutine sees EOF and can exit.
		_ = outW.Close()
	}()

	return &wireHarness{
		inputWriter: inW,
		frames:      frames,
		responses:   map[string]map[string]any{},
		scannerErr:  scannerErr,
		serveErr:    serveErr,
	}
}

func (h *wireHarness) send(t *testing.T, frame any) {
	t.Helper()
	b, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	b = append(b, '\n')
	if _, err := h.inputWriter.Write(b); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func (h *wireHarness) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case f, ok := <-h.frames:
		if !ok {
			t.Fatalf("frames channel closed before next frame arrived")
		}
		return f
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for next wire frame")
		return nil
	}
}

// close closes the input pipe and waits for both the scanner and Serve
// to return. The test fails if either returns a non-nil error within a
// 2-second budget.
func (h *wireHarness) close(t *testing.T) {
	t.Helper()
	if err := h.inputWriter.Close(); err != nil {
		t.Fatalf("close input pipe: %v", err)
	}
	for _, name := range []string{"scanner", "serve"} {
		var ch <-chan error
		if name == "scanner" {
			ch = h.scannerErr
		} else {
			ch = h.serveErr
		}
		select {
		case err := <-ch:
			if err != nil {
				t.Fatalf("wire harness: %s returned non-nil: %v", name, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("wire harness: %s did not return within 2 seconds of close", name)
		}
	}
}

// TestReportFatalSurfacesAllErrors reproduces F-CON-55: the pre-fix
// reportFatal uses select-default with a capacity-1 channel, silently
// dropping excess fatal errors. Post-fix, a blocking send and a drain
// loop on shutdown surface every reported error.
func TestReportFatalSurfacesAllErrors(t *testing.T) {
	s := &Server{fatalErr: make(chan error, 1)}

	var mu sync.Mutex
	var got []error
	var drainWg sync.WaitGroup
	drainWg.Add(1)
	go func() {
		defer drainWg.Done()
		for err := range s.fatalErr {
			mu.Lock()
			got = append(got, err)
			mu.Unlock()
		}
	}()

	s.reportFatal(errors.New("first"))
	s.reportFatal(errors.New("second"))
	s.reportFatal(errors.New("third"))

	close(s.fatalErr)
	drainWg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("got %d errors, want 3", len(got))
	}
}

// --- F-POL-61: Empty method rejection ---

func TestRequestRejectsEmptyMethod(t *testing.T) {
	s := &Server{
		outbound: make(map[string]chan outboundResult),
	}
	err := s.Request(context.Background(), "", nil, nil)
	if err == nil {
		t.Fatal("expected error for empty method, got nil")
	}
	if !strings.Contains(err.Error(), "method") {
		t.Errorf("error should mention 'method', got: %v", err)
	}
}

// --- F-POL-60: MaxLineBytes scanner cap ---

func TestScanLinesRespectsMaxLineBytes(t *testing.T) {
	// The scanner enforces MaxLineBytes when it needs to grow its
	// internal buffer. The default initial buffer is 64 KiB, so the
	// test line must exceed that to force growth.
	s := &Server{MaxLineBytes: 4096} // tiny cap
	big := strings.Repeat("a", 70000) + "\n"
	in := strings.NewReader(big)
	s.in = in
	frames := make(chan []byte, 1)
	done := make(chan error, 1)
	go s.scanLines(context.Background(), frames, done)

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("scanner did not error on oversized line")
		}
	case <-time.After(time.Second):
		t.Fatal("scanLines did not return after oversized line")
	}
}

// TestScanLinesAcceptsFiveMiBFrame pins design D3: with no MaxLineBytes set,
// the scanner's limit is the bridge's 64 MiB, so a 5 MiB frame passes.
func TestScanLinesAcceptsFiveMiBFrame(t *testing.T) {
	s := &Server{}
	big := strings.Repeat("a", 5<<20)
	s.in = strings.NewReader(big + "\n")
	frames := make(chan []byte, 1)
	done := make(chan error, 1)
	go s.scanLines(context.Background(), frames, done)

	select {
	case line := <-frames:
		if len(line) != len(big) {
			t.Fatalf("frame length = %d, want %d", len(line), len(big))
		}
	case err := <-done:
		t.Fatalf("scanLines ended on a 5 MiB frame: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("scanLines did not deliver a 5 MiB frame")
	}
	if err := <-done; err != nil {
		t.Fatalf("scanLines error = %v, want nil", err)
	}
}

// TestScanLinesLogsTooLongFrame pins design D3: a frame over the limit ends
// the scanner with one error logged naming the limit before the connection
// closes.
func TestScanLinesLogsTooLongFrame(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{MaxLineBytes: 4096, Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	s.in = strings.NewReader(strings.Repeat("a", 70000) + "\n")
	frames := make(chan []byte, 1)
	done := make(chan error, 1)
	go s.scanLines(context.Background(), frames, done)

	select {
	case err := <-done:
		if !errors.Is(err, bufio.ErrTooLong) {
			t.Fatalf("scanLines error = %v, want it to wrap bufio.ErrTooLong", err)
		}
	case <-time.After(time.Second):
		t.Fatal("scanLines did not return after an oversized frame")
	}
	if text := logs.String(); !strings.Contains(text, "level=ERROR") || !strings.Contains(text, "limit=4096") {
		t.Fatalf("the oversized frame was not logged with its limit: %q", text)
	}
}

// TestDispatchRecoversFromHandlerPanic reproduces F-BUG-57. Pre-fix
// code lets a panicking handler crash the process. Post-fix, the
// panic is recovered and returned as a JSON-RPC internalError.
func TestDispatchRecoversFromHandlerPanic(t *testing.T) {
	s := &Server{handlers: map[string]Handler{
		"panic": func(ctx context.Context, params json.RawMessage) (any, error) {
			panic("handler bug")
		},
	}}
	req := Request{Method: "panic"}
	// The dispatch function is private; call it directly.
	res, err := s.dispatch(context.Background(), req)
	if err == nil {
		t.Fatal("expected error from panicking handler, got nil")
	}
	if res != nil {
		t.Errorf("result = %v, want nil", res)
	}
	// Convert to JSON-RPC error and check the code.
	rpcErr, ok := err.(*jsonRPCError)
	if !ok {
		t.Fatalf("err type = %T, want *jsonRPCError", err)
	}
	if rpcErr.Code != internalError {
		t.Errorf("code = %d, want %d (internalError)", rpcErr.Code, internalError)
	}
}

// TestAPanicIsAnsweredWithoutEndOnPanic pins the recovering default: the call
// is answered "internal error" and the connection keeps serving.
func TestAPanicIsAnsweredWithoutEndOnPanic(t *testing.T) {
	frames := `{"jsonrpc":"2.0","id":1,"method":"panic"}
{"jsonrpc":"2.0","id":2,"method":"ping"}
`
	var out bytes.Buffer
	var logs bytes.Buffer
	srv := NewServer(strings.NewReader(frames), &out, WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	srv.Handle("panic", func(ctx context.Context, params json.RawMessage) (any, error) {
		panic("handler bug")
	})
	srv.Handle("ping", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve = %v, want nil: a panic must not end the connection", err)
	}
	if got := out.String(); !strings.Contains(got, `"code":-32603`) {
		t.Errorf("output = %q, want the internal error code", got)
	}
	if got := out.String(); !strings.Contains(got, `"ok":true`) {
		t.Errorf("output = %q, want the next call answered", got)
	}
}

// TestAPanicEndsTheConnectionWithEndOnPanic pins the embedding's behaviour: the
// panic is logged with its stack, the call is answered as before, and Serve
// returns an error naming the method (P3 R11).
func TestAPanicEndsTheConnectionWithEndOnPanic(t *testing.T) {
	frames := `{"jsonrpc":"2.0","id":1,"method":"panic"}
`
	var out bytes.Buffer
	var logs bytes.Buffer
	srv := NewServer(strings.NewReader(frames), &out, WithLogger(slog.New(slog.NewTextHandler(&logs, nil))))
	srv.EndOnPanic = true
	srv.Handle("panic", func(ctx context.Context, params json.RawMessage) (any, error) {
		panic("handler bug")
	})
	err := srv.Serve(context.Background())
	if err == nil {
		t.Fatal("Serve = nil, want the panic's error")
	}
	if !strings.Contains(err.Error(), "panic") || !strings.Contains(err.Error(), "panicked") {
		t.Errorf("Serve error = %v, want it to name the method and the panic", err)
	}
	if got := out.String(); !strings.Contains(got, `"code":-32603`) {
		t.Errorf("output = %q, want the call answered as before", got)
	}
	if got := logs.String(); !strings.Contains(got, "handler panicked") || !strings.Contains(got, "goroutine") {
		t.Errorf("logs = %q, want the panic and its stack", got)
	}
}

func TestServerDispatchLogs(t *testing.T) {
	var buf bytes.Buffer
	s := NewServer(strings.NewReader(""), &bytes.Buffer{},
		WithLogger(slog.New(slog.NewTextHandler(&buf, nil))))

	s.Handle("ping", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	})

	req := Request{Method: "ping", ID: rawMessagePtr(`1`), Params: json.RawMessage(`{}`)}
	_, _ = s.dispatch(context.Background(), req)

	if !strings.Contains(buf.String(), "method=ping") {
		t.Fatalf("expected dispatch log, got %q", buf.String())
	}
}

// --- F-SEC-37: Sanitized wire error messages ---

func TestDispatchRequestSanitizesWireErrorMessage(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	s.handlers["reveal"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		return nil, &jsonRPCError{
			Code:    internalError,
			Message: "internal: open /home/alice/.config/marshal/secrets.json: permission denied",
		}
	}
	req := Request{
		JSONRPC: "2.0",
		Method:  "reveal",
		ID:      rawMessagePtr("1"),
	}
	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), req)

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("expected error in response")
	}
	if resp.Error.Message == "" {
		t.Fatal("error message should not be empty")
	}
	if strings.Contains(resp.Error.Message, "/home/alice") {
		t.Fatal("error message leaked filesystem path")
	}
	if strings.Contains(resp.Error.Message, "permission denied") {
		t.Fatal("error message leaked internal error detail")
	}
	if resp.Error.Message != "internal error" {
		t.Fatalf("error message = %q, want %q", resp.Error.Message, "internal error")
	}
}

func TestDispatchRequestCarriesAcpwireErrorData(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	s.handlers["turn"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		return nil, &acpwire.Error{Code: acpwire.CodeBusy, Message: "A turn is running."}
	}
	req := Request{
		JSONRPC: "2.0",
		Method:  "turn",
		ID:      rawMessagePtr("7"),
	}
	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), req)

	want := `{"jsonrpc":"2.0","id":7,"error":{"code":-32000,"message":"server error: A turn is running.","data":{"code":"busy","message":"A turn is running."}}}`
	if got := strings.TrimSpace(out.String()); got != want {
		t.Fatalf("response =\n%s\nwant\n%s", got, want)
	}
}

// TestDispatchRequestCarriesAnAgentLimit checks that a turn an external
// agent's account limited reaches the client with its structured agentLimit
// intact: resultOrError builds the data, and failure must not drop it when it
// answers.
func TestDispatchRequestCarriesAnAgentLimit(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	s.handlers["session/prompt"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		reset := time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC)
		limit := &extagent.LimitError{
			Limit: acpwire.AgentLimit{
				Agent:     "claude",
				Model:     "opus",
				Exhausted: true,
				ResetsAt:  reset.Format(time.RFC3339),
			},
			Title:   "Claude Agent",
			Message: "You've hit your limit",
		}
		_, err := resultOrError(fmt.Errorf("agent failed: %w", limit), &activeTurn{})
		return nil, err
	}
	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), Request{
		JSONRPC: "2.0",
		Method:  "session/prompt",
		ID:      rawMessagePtr("9"),
	})

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("expected an error in the response")
	}
	if resp.Error.Code != serverError {
		t.Fatalf("code = %d, want %d", resp.Error.Code, serverError)
	}
	var data struct {
		AgentLimit acpwire.AgentLimit `json:"agentLimit"`
	}
	if err := json.Unmarshal(resp.Error.Data, &data); err != nil {
		t.Fatalf("data %s is not an agentLimit: %v", resp.Error.Data, err)
	}
	if data.AgentLimit.Agent != "claude" || data.AgentLimit.Model != "opus" || !data.AgentLimit.Exhausted {
		t.Fatalf("agentLimit = %+v, want claude/opus exhausted", data.AgentLimit)
	}
}

func TestDispatchRequestKeepsOtherErrorsOpaque(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	s.handlers["reveal"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		return nil, errors.New("open /home/alice/.config/marshal/secrets.json: permission denied")
	}
	req := Request{
		JSONRPC: "2.0",
		Method:  "reveal",
		ID:      rawMessagePtr("1"),
	}
	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), req)

	want := `{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"internal error"}}`
	if got := strings.TrimSpace(out.String()); got != want {
		t.Fatalf("response =\n%s\nwant\n%s", got, want)
	}
}

// declareMarshalClient answers initialize as a client that declared the
// marshal capability, and empties out so the caller reads only its own
// response.
func declareMarshalClient(t *testing.T, s *Server, out *bytes.Buffer) {
	t.Helper()
	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), Request{
		JSONRPC: "2.0",
		Method:  "initialize",
		ID:      rawMessagePtr("0"),
		Params:  json.RawMessage(`{"protocolVersion":1,"clientCapabilities":{"marshal":{"protocolVersion":1}}}`),
	})
	if !s.marshalClient() {
		t.Fatal("initialize did not declare the marshal client")
	}
	out.Reset()
}

// TestAMarshalClientsPlainErrorKeepsItsSentence pins decision 1's agent half: a
// marshal client's plain handler error travels as an *acpwire.Error with no
// code and its own sentence, where every other client gets F-SEC-37's fixed
// text (TestDispatchRequestKeepsOtherErrorsOpaque).
func TestAMarshalClientsPlainErrorKeepsItsSentence(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	registerInitialize(s)
	s.handlers["plan/parse"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		return nil, errors.New("the plan does not parse")
	}
	declareMarshalClient(t, s, out)

	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), Request{
		JSONRPC: "2.0",
		Method:  "plan/parse",
		ID:      rawMessagePtr("1"),
	})

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("expected an error in the response")
	}
	if resp.Error.Code != serverError {
		t.Fatalf("code = %d, want %d", resp.Error.Code, serverError)
	}
	var wired acpwire.Error
	if err := json.Unmarshal(resp.Error.Data, &wired); err != nil {
		t.Fatalf("data %s is not an *acpwire.Error: %v", resp.Error.Data, err)
	}
	if wired.Message != "the plan does not parse" {
		t.Fatalf("data message = %q, want the handler's sentence", wired.Message)
	}
	if wired.Code != "" {
		t.Fatalf("data code = %q, want none: the error is uncoded", wired.Code)
	}
}

// TestAMarshalClientsCancellationStaysACancellation pins that a marshal client
// keeps a cancellation's own code: settingsFailure leaves it alone, so the
// response is the request-cancelled error, with no data.
func TestAMarshalClientsCancellationStaysACancellation(t *testing.T) {
	out := &bytes.Buffer{}
	s := &Server{
		out:      json.NewEncoder(out),
		handlers: map[string]Handler{},
	}
	registerInitialize(s)
	s.handlers["plan/parse"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		return nil, context.Canceled
	}
	declareMarshalClient(t, s, out)

	s.handlerWG.Add(1)
	s.dispatchRequest(context.Background(), Request{
		JSONRPC: "2.0",
		Method:  "plan/parse",
		ID:      rawMessagePtr("1"),
	})

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error == nil {
		t.Fatal("expected an error in the response")
	}
	if resp.Error.Code != requestCancelled {
		t.Fatalf("code = %d, want %d", resp.Error.Code, requestCancelled)
	}
	if len(resp.Error.Data) != 0 {
		t.Fatalf("data = %s, want none for a cancellation", resp.Error.Data)
	}
}

func TestWireErrorPreservesServerError(t *testing.T) {
	err := &jsonRPCError{Code: serverError, Message: "session not found: sess_abc"}
	got := wireError(err)
	if !strings.Contains(got, "session not found: sess_abc") {
		t.Fatalf("wireError should preserve serverError message, got %q", got)
	}
}

// TestWireErrorPreservesInvalidRequest pins the one code whose message the
// server authors itself: a viewer's refusal sentence reaches the client (P4 D2).
func TestWireErrorPreservesInvalidRequest(t *testing.T) {
	err := &jsonRPCError{Code: invalidRequest, Message: "a viewer connection serves marshal clients only"}
	got := wireError(err)
	if !strings.Contains(got, "a viewer connection serves marshal clients only") {
		t.Fatalf("wireError should preserve invalidRequest message, got %q", got)
	}
}

func TestWireErrorStillOpaqueForKnownCodes(t *testing.T) {
	cases := []struct {
		code int
		want string
	}{
		{parseError, "parse error"},
		{methodNotFound, "method not found"},
		{invalidParams, "invalid params"},
		{internalError, "internal error"},
		{requestCancelled, "request cancelled"},
	}
	for _, tc := range cases {
		err := &jsonRPCError{Code: tc.code, Message: "sensitive details"}
		got := wireError(err)
		if got != tc.want {
			t.Fatalf("code %d: got %q, want %q", tc.code, got, tc.want)
		}
	}
}

// rawMessagePtr returns a *json.RawMessage pointing to the given JSON string.
func rawMessagePtr(s string) *json.RawMessage {
	r := json.RawMessage(s)
	return &r
}

// TestAllowRefusesBeforeTheHandler pins decision 2's gate: a method the
// allowlist refuses is answered with the sentence, its handler never runs, and
// a refused notification is dropped without a write.
func TestAllowRefusesBeforeTheHandler(t *testing.T) {
	const method = "config/set_value"
	var calls atomic.Int32

	in := strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"config/set_value","params":{}}` + "\n" +
			`{"jsonrpc":"2.0","method":"config/set_value","params":{}}` + "\n")
	out := &lockedBuffer{}
	srv := NewServer(in, out)
	srv.Allow = func(m string) bool { return containerViewerAllowed[m] }
	srv.Handle(method, func(ctx context.Context, params json.RawMessage) (any, error) {
		calls.Add(1)
		return struct{}{}, nil
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	if got := calls.Load(); got != 0 {
		t.Fatalf("the refused handler ran %d times, want 0", got)
	}

	// The request's answer is the only frame: the refused notification wrote
	// nothing at all.
	frames := sentFrames(out)
	if len(frames) != 1 {
		t.Fatalf("the peer received %d frames, want just the request's answer: %s", len(frames), out.String())
	}
	if id, _ := frames[0]["id"].(float64); id != 1 {
		t.Fatalf("the answer's id = %v, want 1", frames[0]["id"])
	}
	respErr, ok := frames[0]["error"].(map[string]any)
	if !ok {
		t.Fatalf("the answer carries no error: %s", out.String())
	}
	message, _ := respErr["message"].(string)
	if want := "config/set_value is not available for a containerized agent"; !strings.Contains(message, want) {
		t.Fatalf("the refusal = %q, want it to carry %q", message, want)
	}
}

// TestAllowLetsListedMethodsThrough pins the other side of decision 2's gate: a
// method on the allowlist reaches its handler and is answered.
func TestAllowLetsListedMethodsThrough(t *testing.T) {
	const method = "session/status"
	var calls atomic.Int32

	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"session/status","params":{"sessionId":"s1"}}` + "\n")
	out := &lockedBuffer{}
	srv := NewServer(in, out)
	srv.Allow = func(m string) bool { return containerViewerAllowed[m] }
	srv.Handle(method, func(ctx context.Context, params json.RawMessage) (any, error) {
		calls.Add(1)
		return map[string]any{"sessionId": "s1"}, nil
	})
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	if got := calls.Load(); got != 1 {
		t.Fatalf("the listed handler ran %d times, want 1", got)
	}
	frames := sentFrames(out)
	if len(frames) != 1 {
		t.Fatalf("the peer received %d frames, want one answer: %s", len(frames), out.String())
	}
	if respErr, ok := frames[0]["error"]; ok {
		t.Fatalf("a listed method was refused: %v", respErr)
	}
	result, ok := frames[0]["result"].(map[string]any)
	if !ok || result["sessionId"] != "s1" {
		t.Fatalf("the answer's result = %v, want the handler's", frames[0]["result"])
	}
}
