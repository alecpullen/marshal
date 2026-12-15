package acp

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// serveListening starts a listening agent with cfg over a unix socket in a
// short directory and returns its address. The server ends with the test.
func serveListening(t *testing.T, cfg runConfig) string {
	t.Helper()
	addr := filepath.Join(shortTempDir(t), "agent.sock")
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	done := make(chan error, 1)
	go func() { done <- listenAndServeWithConfig(context.Background(), ln, cfg) }()
	t.Cleanup(func() {
		_ = ln.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("listenAndServeWithConfig did not return")
		}
	})
	return addr
}

// TestAgentIdentityAnswersTheTokenItWasGiven pins R1's reattach handshake: the
// agent answers agent/identity with the token the bridge started it with and
// the process ID that answers, on the supervising connection.
func TestAgentIdentityAnswersTheTokenItWasGiven(t *testing.T) {
	const token = "token-from-the-record"
	cfg := testRunConfig(t)
	cfg.agentToken = token
	addr := serveListening(t, cfg)

	control := dialViewerSocket(t, addr)
	if err := control.initializeErr(); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	var got AgentIdentity
	if err := control.client.Call(context.Background(), MethodAgentIdentity, nil, &got); err != nil {
		t.Fatalf("agent/identity: %v", err)
	}
	if got.Token != token {
		t.Fatalf("agent/identity token = %q, want %q", got.Token, token)
	}
	if got.PID != os.Getpid() {
		t.Fatalf("agent/identity pid = %d, want %d", got.PID, os.Getpid())
	}
}

// TestAgentIdentityAnswersNoTokenWithoutOne pins the empty case: a process
// started without a token still serves the method, and answers with the empty
// token no record matches, so reattach refuses it. That is the safe direction.
func TestAgentIdentityAnswersNoTokenWithoutOne(t *testing.T) {
	addr := serveListening(t, testRunConfig(t))
	control := dialViewerSocket(t, addr)
	if err := control.initializeErr(); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	var got AgentIdentity
	if err := control.client.Call(context.Background(), MethodAgentIdentity, nil, &got); err != nil {
		t.Fatalf("agent/identity: %v", err)
	}
	if got.Token != "" {
		t.Fatalf("agent/identity token = %q, want the empty token", got.Token)
	}
}

// TestAgentIdentityIsNotServedToAViewer pins that the token stays on the
// supervising connection: a viewer connection is not served the method at all.
func TestAgentIdentityIsNotServedToAViewer(t *testing.T) {
	cfg := testRunConfig(t)
	cfg.agentToken = "tok"
	pair := serveControlAndViewers(t, cfg)

	viewer := dialViewerSocket(t, pair.viewers)
	if err := viewer.initializeErr(); err != nil {
		t.Fatalf("the viewer's initialize: %v", err)
	}
	var res AgentIdentity
	if err := viewer.client.Call(context.Background(), MethodAgentIdentity, nil, &res); err == nil {
		t.Fatalf("agent/identity answered a viewer with %+v, want a refusal", res)
	}
	if res.Token != "" {
		t.Fatalf("a viewer was told the token %q", res.Token)
	}
}

// TestListeningAgentWithAnOrphanWindowStillServes pins the accept loop against
// the orphan watcher: the watcher blocks for the whole window, so running it on
// the accept goroutine would leave every dialer unanswered in the backlog. A
// connection must be served while the window runs, and the window must only end
// the process once the connection is gone.
func TestListeningAgentWithAnOrphanWindowStillServes(t *testing.T) {
	addr := filepath.Join(shortTempDir(t), "agent.sock")
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	cfg := testRunConfig(t)
	cfg.orphanAfter = 150 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- listenAndServeWithConfig(context.Background(), ln, cfg) }()

	// Served at once, not left waiting in the backlog while the window runs.
	control := dialViewerSocket(t, addr)
	if err := control.initializeErr(); err != nil {
		t.Fatalf("initialize with an orphan window set: %v", err)
	}

	// The connection closes, and only then does the window end the process.
	_ = control.client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the listener ended with %v, want a clean orphan exit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listening agent did not exit after its connection closed")
	}
}

// TestListeningAgentExitsAfterOrphanTimeout pins decision 8: an agent nobody is
// driving ends itself, so one whose record was lost does not run forever.
func TestListeningAgentExitsAfterOrphanTimeout(t *testing.T) {
	addr := filepath.Join(shortTempDir(t), "agent.sock")
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	cfg := testRunConfig(t)
	cfg.orphanAfter = 100 * time.Millisecond

	done := make(chan error, 1)
	go func() { done <- listenAndServeWithConfig(context.Background(), ln, cfg) }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the listener ended with %v, want a clean orphan exit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listening agent did not exit after its orphan window")
	}
}

// TestListeningAgentWithARunningTurnDoesNotExit pins the other half of decision
// 8: "idle" is no connection and nothing the drain membership counts as work.
// An admitted turn holds the process open past the window, and the agent exits
// once that turn ends.
func TestListeningAgentWithARunningTurnDoesNotExit(t *testing.T) {
	addr := filepath.Join(shortTempDir(t), "agent.sock")
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatalf("listen on %s: %v", addr, err)
	}
	cfg := testRunConfig(t)
	cfg.orphanAfter = 100 * time.Millisecond

	admitted := make(chan *drainReservation, 1)
	cfg.onHost = func(h *agentHost) {
		res, err := h.drain.admit("a turn", "sess_orphan")
		if err != nil {
			admitted <- nil
			return
		}
		admitted <- res
	}

	done := make(chan error, 1)
	go func() { done <- listenAndServeWithConfig(context.Background(), ln, cfg) }()
	turn := <-admitted
	if turn == nil {
		t.Fatal("the host never admitted the turn the test holds open")
	}
	t.Cleanup(turn.Release)

	// Well past the window: the running turn keeps the process alive.
	select {
	case err := <-done:
		t.Fatalf("the listening agent exited with %v while a turn was running", err)
	case <-time.After(4 * cfg.orphanAfter):
	}

	// The turn ends, so the agent is idle again and the watcher reaps it.
	turn.Release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the listener ended with %v, want a clean orphan exit", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listening agent did not exit after its turn finished")
	}
}
