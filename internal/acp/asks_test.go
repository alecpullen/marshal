package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// askTestConn is one connection an askHub can send asks on, with the client
// side of the pipe in the test's hands.
type askTestConn struct {
	srv    *Server
	client net.Conn
	reader *bufio.Reader
}

// newAskTestConn serves srv on one end of an in-memory pipe and returns the
// client end, so a test can see the frames the hub sends and answer them.
func newAskTestConn(t *testing.T) *askTestConn {
	t.Helper()
	serverSide, clientSide := net.Pipe()
	srv := NewServer(serverSide, serverSide, WithLogger(discardLogger()))
	go func() { _ = srv.Serve(context.Background()) }()
	return &askTestConn{srv: srv, client: clientSide, reader: bufio.NewReader(clientSide)}
}

// close ends this connection the way a client hanging up does: the pipe
// closes, the server reads EOF, and its pending outbound asks fail.
func (c *askTestConn) close() { _ = c.client.Close() }

// readFrame returns the next JSON-RPC frame the server sent.
func (c *askTestConn) readFrame(t *testing.T) map[string]any {
	t.Helper()
	_ = c.client.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := c.reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read server frame: %v", err)
	}
	var frame map[string]any
	if err := json.Unmarshal(line, &frame); err != nil {
		t.Fatalf("decode server frame %q: %v", line, err)
	}
	return frame
}

// answer sends a successful response to the outbound request the frame names.
func (c *askTestConn) answer(t *testing.T, frame map[string]any, result any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      frame["id"],
		"result":  result,
	})
	if err != nil {
		t.Fatalf("encode answer: %v", err)
	}
	if _, err := c.client.Write(append(body, '\n')); err != nil {
		t.Fatalf("write answer: %v", err)
	}
}

// awaitMethod reads frames until one names method, so incidental traffic (an
// initialize response, a notification) does not confuse the assertion.
func (c *askTestConn) awaitMethod(t *testing.T, method string) map[string]any {
	t.Helper()
	for i := 0; i < 8; i++ {
		frame := c.readFrame(t)
		if got, _ := frame["method"].(string); got == method {
			return frame
		}
	}
	t.Fatalf("no %q frame arrived", method)
	return nil
}

// paramsOf returns a frame's params object.
func paramsOf(t *testing.T, frame map[string]any) map[string]any {
	t.Helper()
	params, ok := frame["params"].(map[string]any)
	if !ok {
		t.Fatalf("frame has no params object: %v", frame)
	}
	return params
}

// TestPermissionPendingAtHangupIsAskedAgainOnReconnect pins Decision 1's first
// half: an ask pending when the connection closes stays pending in the agent
// host, and the next connection is asked instead of the ask failing.
func TestPermissionPendingAtHangupIsAskedAgainOnReconnect(t *testing.T) {
	hub := newAskHub()
	first := newAskTestConn(t)
	hub.attach(first.srv)

	type outcome struct {
		decision PermissionDecision
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		var decision PermissionDecision
		err := hub.request(context.Background(), "session/request_permission", PermissionRequest{
			SessionID: "s1", ToolCallID: "call-1", ToolName: "shell.run", Command: "ls",
		}, &decision)
		done <- outcome{decision: decision, err: err}
	}()

	asked := first.awaitMethod(t, "session/request_permission")
	params := paramsOf(t, asked)
	if params["sessionId"] != "s1" || params["toolCallId"] != "call-1" {
		t.Fatalf("first ask = %v, want s1/call-1", params)
	}

	// The client hangs up with the ask unanswered.
	first.close()

	second := newAskTestConn(t)
	hub.attach(second.srv)
	again := second.awaitMethod(t, "session/request_permission")
	againParams := paramsOf(t, again)
	if againParams["sessionId"] != "s1" || againParams["toolCallId"] != "call-1" {
		t.Fatalf("second ask = %v, want the same session and tool call as the first", againParams)
	}
	// What is preserved across the reconnect is the identity the answer is
	// about — the session and the tool call. The JSON-RPC request id is the
	// connection's own, so the re-ask is a fresh request on the new connection
	// rather than a replay of the dead one's.

	second.answer(t, again, map[string]any{"approved": true})
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("held ask returned an error: %v", got.err)
		}
		if !got.decision.Approved {
			t.Fatalf("held ask decision = %+v, want approved", got.decision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the held ask was never settled by the second connection")
	}
}

// TestQuestionPendingAtHangupIsAskedAgainOnReconnect is the question half of
// the same rule.
func TestQuestionPendingAtHangupIsAskedAgainOnReconnect(t *testing.T) {
	hub := newAskHub()
	first := newAskTestConn(t)
	hub.attach(first.srv)

	done := make(chan error, 1)
	go func() {
		var resp QuestionResponse
		done <- hub.request(context.Background(), "session/request_question", QuestionRequest{
			SessionID: "s1", QuestionID: "q1",
			Questions: nil,
		}, &resp)
	}()

	asked := first.awaitMethod(t, "session/request_question")
	if got := paramsOf(t, asked)["questionId"]; got != "q1" {
		t.Fatalf("first question id = %v, want q1", got)
	}
	first.close()

	second := newAskTestConn(t)
	hub.attach(second.srv)
	again := second.awaitMethod(t, "session/request_question")
	if got := paramsOf(t, again)["questionId"]; got != "q1" {
		t.Fatalf("re-asked question id = %v, want q1", got)
	}
	second.answer(t, again, map[string]any{"declined": false})
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("held question returned an error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the held question was never settled")
	}
}

// TestAnswerOnTheNewConnectionSettlesTheOriginalWait pins that the first
// answer on any connection settles the wait the turn is blocked in — the
// decision reaches the original caller, not a copy of it.
func TestAnswerOnTheNewConnectionSettlesTheOriginalWait(t *testing.T) {
	hub := newAskHub()
	first := newAskTestConn(t)
	hub.attach(first.srv)

	decisions := make(chan PermissionDecision, 1)
	go func() {
		var decision PermissionDecision
		if err := hub.request(context.Background(), "session/request_permission", PermissionRequest{
			SessionID: "s2", ToolCallID: "call-2", ToolName: "shell.run",
		}, &decision); err == nil {
			decisions <- decision
		}
	}()

	_ = first.awaitMethod(t, "session/request_permission")
	first.close()

	second := newAskTestConn(t)
	hub.attach(second.srv)
	again := second.awaitMethod(t, "session/request_permission")
	second.answer(t, again, map[string]any{"approved": true, "edited": "ls -la"})

	select {
	case decision := <-decisions:
		if !decision.Approved || decision.Edited != "ls -la" {
			t.Fatalf("decision = %+v, want the approved/edited answer given on the new connection", decision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the answer on the new connection never reached the original wait")
	}
}

// TestSessionCancelStillDrainsHeldAsks pins that cancelling the session ends a
// held ask, as it ends an ordinary one: the turn's context is what the wait
// rides on, and a cancel ends it whether or not a connection is attached.
func TestSessionCancelStillDrainsHeldAsks(t *testing.T) {
	hub := newAskHub()
	conn := newAskTestConn(t)
	hub.attach(conn.srv)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		var decision PermissionDecision
		done <- hub.request(ctx, "session/request_permission", PermissionRequest{
			SessionID: "s3", ToolCallID: "call-3", ToolName: "shell.run",
		}, &decision)
	}()

	_ = conn.awaitMethod(t, "session/request_permission")
	// The server tells a live client it abandoned the request, and io.Pipe is
	// synchronous: a reader must keep draining or that write blocks the very
	// cancel this test is about.
	go func() { _, _ = io.Copy(io.Discard, conn.client) }()
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled ask returned success, want the context's error")
		}
		if !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("cancelled ask error = %v, want a cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a cancelled ask did not drain")
	}
}

// TestStdioAgentStillFailsAsksOnClose pins that the pipe fallback keeps today's
// behaviour: its connection is its life, so an ask it cannot answer fails with
// it rather than being held for a connection that will never come.
func TestStdioAgentStillFailsAsksOnClose(t *testing.T) {
	// A host that is not listening has no ask hub at all.
	host, err := newAgentHost(testRunConfig(t))
	if err != nil {
		t.Fatalf("newAgentHost: %v", err)
	}
	if host.asks != nil {
		t.Fatal("a stdio agent has an ask hub, want none: its connection is its life")
	}

	// The per-connection client is what such a host uses, and it fails when
	// the connection closes instead of waiting for a replacement.
	conn := newAskTestConn(t)
	client := &serverPermissionClient{server: conn.srv}
	done := make(chan error, 1)
	go func() {
		_, err := client.RequestPermission(context.Background(), PermissionRequest{
			SessionID: "s4", ToolCallID: "call-4", ToolName: "shell.run",
		})
		done <- err
	}()

	_ = conn.awaitMethod(t, "session/request_permission")
	conn.close()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stdio agent's ask survived its connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a stdio agent's ask did not fail with its connection")
	}
}
