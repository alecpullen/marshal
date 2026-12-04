package extagenttest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/extagent"
)

// client is a test's end of a scripted agent's connection: the rpc.Conn the
// engine would hold, and the frames the agent sent it.
type client struct {
	t      *testing.T
	agent  *Agent
	conn   *rpc.Conn
	mu     sync.Mutex
	got    []map[string]any
	notify chan struct{}
}

// start dials a scripted agent and wraps the client end in a connection, which
// answers the agent's requests through answer.
func start(t *testing.T, a *Agent, answer func(ctx context.Context, method string, params json.RawMessage) (any, error)) *client {
	t.Helper()

	transport, stderr, err := a.Dial(context.Background(), extagent.Spec{Name: "scripted"}, t.TempDir())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	if stderr == nil {
		t.Fatal("Dial answered no stderr reader")
	}

	c := &client{t: t, agent: a, notify: make(chan struct{}, 16)}
	c.conn = rpc.NewConn(transport, rpc.Handlers{
		Request: answer,
		Notify: func(method string, params json.RawMessage) {
			var envelope struct {
				SessionID string         `json:"sessionId"`
				Update    map[string]any `json:"update"`
			}
			if method != "session/update" || json.Unmarshal(params, &envelope) != nil {
				return
			}
			c.mu.Lock()
			c.got = append(c.got, envelope.Update)
			c.mu.Unlock()
			select {
			case c.notify <- struct{}{}:
			default:
			}
		},
	})
	t.Cleanup(func() {
		_ = c.conn.Close()
		a.Kill()
	})
	return c
}

// call makes one call and decodes its result.
func (c *client) call(method string, params any, result any) error {
	c.t.Helper()
	return c.conn.Call(context.Background(), method, params, result)
}

// updates answers the updates the agent sent, in arrival order.
func (c *client) updates() []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	updates := make([]map[string]any, len(c.got))
	copy(updates, c.got)
	return updates
}

// waitForUpdate waits until the agent has sent at least n updates, and answers
// them.
func (c *client) waitForUpdate(n int) []map[string]any {
	c.t.Helper()
	deadline := time.After(2 * time.Second)
	for len(c.updates()) < n {
		select {
		case <-c.notify:
		case <-deadline:
			c.t.Fatalf("only %d of %d updates arrived", len(c.updates()), n)
		}
	}
	return c.updates()
}

// open runs the handshake and opens a session in dir.
func (c *client) open(t *testing.T, dir string) string {
	t.Helper()
	var initialized struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	if err := c.call("initialize", map[string]any{"protocolVersion": 1}, &initialized); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if initialized.ProtocolVersion != 1 {
		t.Fatalf("initialize answered version %d, want 1", initialized.ProtocolVersion)
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	params := map[string]any{"cwd": dir, "mcpServers": []any{}}
	if err := c.call("session/new", params, &session); err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if session.SessionID == "" {
		t.Fatal("session/new answered no session id")
	}
	return session.SessionID
}

// TestAgentOpensASession checks the handshake and session/new, and that the
// session id it answers names a session a prompt can use.
func TestAgentOpensASession(t *testing.T) {
	a := &Agent{Modes: []string{"build", "plan"}}
	c := start(t, a, nil)

	sessionID := c.open(t, t.TempDir())

	if err := c.call("session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": "hello"}},
	}, nil); err != nil {
		t.Fatalf("session/prompt: %v", err)
	}

	updates := c.waitForUpdate(1)
	if len(updates) != 1 {
		t.Fatalf("a turn with no Turn sent %d updates, want the text ok", len(updates))
	}
	content, _ := updates[0]["content"].(map[string]any)
	if got, _ := content["text"].(string); got != "ok" {
		t.Fatalf("the turn sent %q, want ok", got)
	}

	if err := c.call("session/set_mode", map[string]any{"sessionId": sessionID, "modeId": "plan"}, nil); err != nil {
		t.Fatalf("session/set_mode: %v", err)
	}

	calls := a.Calls()
	want := []string{"initialize", "session/new", "session/prompt", "session/set_mode"}
	if len(calls) != len(want) {
		t.Fatalf("the agent recorded %d calls, want %v", len(calls), want)
	}
	for i, method := range want {
		if calls[i].Method != method {
			t.Fatalf("call %d is %q, want %q", i, calls[i].Method, method)
		}
	}
}

// TestAgentRunsTheTestsTurn checks that a Turn's updates reach the client and
// that its requests are answered.
func TestAgentRunsTheTestsTurn(t *testing.T) {
	a := &Agent{Turn: func(turn *Turn, text string) (string, error) {
		turn.Thought("thinking")
		turn.Text("answer: " + text)
		if _, err := turn.Ask("session/request_permission", map[string]any{"toolCallId": "t1"}); err != nil {
			return "", err
		}
		return "end_turn", nil
	}}
	c := start(t, a, func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		return map[string]any{"outcome": "allow"}, nil
	})

	sessionID := c.open(t, t.TempDir())
	var answer struct {
		StopReason string `json:"stopReason"`
	}
	err := c.call("session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": "what is it"}},
	}, &answer)
	if err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if answer.StopReason != "end_turn" {
		t.Fatalf("the turn stopped with %q, want end_turn", answer.StopReason)
	}

	updates := c.waitForUpdate(2)
	if got, _ := updates[0]["sessionUpdate"].(string); got != "agent_thought_chunk" {
		t.Fatalf("the first update is %v, want a thought", updates[0])
	}
	content, _ := updates[1]["content"].(map[string]any)
	if got, _ := content["text"].(string); got != "answer: what is it" {
		t.Fatalf("the second update's text is %q, want the turn's answer", got)
	}
}

// TestAgentLoadsASessionAfterKill checks that a session survives a killed
// connection when the agent can load sessions, and that load replays it.
func TestAgentLoadsASessionAfterKill(t *testing.T) {
	a := &Agent{LoadSession: true}
	dir := t.TempDir()

	first := start(t, a, nil)
	sessionID := first.open(t, dir)
	a.Kill()

	second := start(t, a, nil)
	var initialized struct {
		AgentCapabilities struct {
			LoadSession bool `json:"loadSession"`
		} `json:"agentCapabilities"`
	}
	if err := second.call("initialize", map[string]any{"protocolVersion": 1}, &initialized); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	if !initialized.AgentCapabilities.LoadSession {
		t.Fatal("the agent does not advertise loadSession")
	}
	if err := second.call("session/load", map[string]any{"sessionId": sessionID, "cwd": dir, "mcpServers": []any{}}, nil); err != nil {
		t.Fatalf("session/load: %v", err)
	}
	if updates := second.waitForUpdate(1); len(updates) == 0 {
		t.Fatal("session/load replayed nothing")
	}

	// An id the agent does not hold is an error.
	if err := second.call("session/load", map[string]any{"sessionId": "unknown", "cwd": dir, "mcpServers": []any{}}, nil); err == nil {
		t.Fatal("session/load of an unknown id succeeded")
	}
}

// TestAgentNeedsSignIn checks the authRequired answer session/new gives when
// the user has to sign in first.
func TestAgentNeedsSignIn(t *testing.T) {
	a := &Agent{NeedsSignIn: true}
	c := start(t, a, nil)

	err := c.call("session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}}, nil)
	if err == nil {
		t.Fatal("session/new succeeded against an agent that needs a sign-in")
	}
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("the answer = %T %v, want *rpc.Error", err, err)
	}
	if coded.Code != authRequiredCode {
		t.Fatalf("the answer's code = %d, want %d", coded.Code, authRequiredCode)
	}
}

// TestAgentCancelEndsTheTurn checks that session/cancel closes the running
// turn's Cancelled channel.
func TestAgentCancelEndsTheTurn(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	a := &Agent{Turn: func(turn *Turn, text string) (string, error) {
		close(started)
		select {
		case <-turn.Cancelled():
			close(cancelled)
			return "cancelled", nil
		case <-time.After(2 * time.Second):
			return "", errors.New("the turn was never cancelled")
		}
	}}
	c := start(t, a, nil)
	sessionID := c.open(t, t.TempDir())

	errCh := make(chan error, 1)
	var answer struct {
		StopReason string `json:"stopReason"`
	}
	go func() {
		errCh <- c.call("session/prompt", map[string]any{
			"sessionId": sessionID,
			"prompt":    []any{map[string]any{"type": "text", "text": "wait"}},
		}, &answer)
	}()

	// The cancel names a turn, so the turn has to be running first.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the turn never started")
	}
	if err := c.conn.Notify("session/cancel", map[string]any{"sessionId": sessionID}); err != nil {
		t.Fatalf("session/cancel: %v", err)
	}

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("the cancel never ended the turn")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	if answer.StopReason != "cancelled" {
		t.Fatalf("the turn stopped with %q, want cancelled", answer.StopReason)
	}
}
