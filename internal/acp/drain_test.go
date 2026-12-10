package acp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
)

// drainTestHost is an agent host with no runtime: a session call that gets
// past admission fails at once, so the fence can be read on its own.
func drainTestHost(t *testing.T, restrictViewers bool) *agentHost {
	t.Helper()
	h, err := newAgentHost(runConfig{
		startRuntime: func(context.Context, ...app.Option) (*app.Runtime, error) {
			return nil, errors.New("no runtime in these tests")
		},
		restrictViewers: restrictViewers,
		shutdown:        time.Second,
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("newAgentHost: %v", err)
	}
	return h
}

// drainTestConn serves one connection of h and returns the client end. A
// viewer is served over the viewer socket's path, everything else as the
// supervising connection.
func drainTestConn(t *testing.T, h *agentHost, viewer bool) *rpc.Conn {
	t.Helper()
	client, agent := rpc.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if viewer {
			_ = h.serveViewer(ctx, pipeNetConn{ReadWriteCloser: agent})
			return
		}
		_ = h.serveConn(ctx, agent, agent)
	}()
	conn := rpc.NewConn(client, rpc.Handlers{})
	t.Cleanup(func() {
		_ = conn.Close()
		cancel()
		<-done
	})
	return conn
}

// drainTestInitialize runs the handshake as a marshal client does and returns
// the agent capabilities the connection was told about.
func drainTestInitialize(t *testing.T, c *rpc.Conn) map[string]any {
	t.Helper()
	var res struct {
		AgentCapabilities map[string]any `json:"agentCapabilities"`
	}
	err := c.Call(context.Background(), "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"marshal": map[string]any{"protocolVersion": acpwire.MarshalProtocolVersion},
		},
	}, &res)
	if err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return res.AgentCapabilities
}

// drainTestPrompt is a submission on one session.
func drainTestPrompt(sessionID string) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"prompt":    []map[string]any{{"type": "text", "text": "hello"}},
	}
}

// drainRefusal reports whether err is the gate's typed refusal: an
// *acpwire.Error coded daemon_draining, so a client can tell a fence from a
// failure and keep the draft.
func drainRefusal(err error) bool {
	var wired *acpwire.Error
	return errors.As(err, &wired) && wired.Code == acpwire.CodeDraining
}

func callDrainInstall(t *testing.T, c *rpc.Conn, id string) acpwire.DrainState {
	t.Helper()
	var state acpwire.DrainState
	if err := c.Call(context.Background(), acpwire.MethodDrainInstall, acpwire.DrainInstallParams{DrainID: id}, &state); err != nil {
		t.Fatalf("daemon/drain_install: %v", err)
	}
	return state
}

func callDrainState(t *testing.T, c *rpc.Conn) acpwire.DrainState {
	t.Helper()
	var state acpwire.DrainState
	if err := c.Call(context.Background(), acpwire.MethodDrainState, nil, &state); err != nil {
		t.Fatalf("daemon/drain_state: %v", err)
	}
	return state
}

func callDrainThaw(t *testing.T, c *rpc.Conn, id string) acpwire.DrainThawResult {
	t.Helper()
	var result acpwire.DrainThawResult
	if err := c.Call(context.Background(), acpwire.MethodDrainThaw, acpwire.DrainThawParams{DrainID: id}, &result); err != nil {
		t.Fatalf("daemon/drain_thaw: %v", err)
	}
	return result
}

// TestDrainOwnerAcrossViewers pins the process-wide drain gate (durable
// restart, plan 2 task 1): one gate per ACP process, shared by every
// connection and session. Admission is decided at the gate before a handler's
// first side effect, so an operation admitted before the fence joins the drain
// and a later submission is refused with the typed daemon_draining. The three
// control methods belong to the supervising connection alone: a viewer,
// direct or container, is refused them.
func TestDrainOwnerAcrossViewers(t *testing.T) {
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	viewerA := drainTestConn(t, h, true)
	viewerB := drainTestConn(t, h, true)

	// The controlling connection discovers the gate during initialize; a
	// viewer, which may never drive this process's drain, is not told of a
	// capability it cannot use.
	caps := drainTestInitialize(t, control)
	drainCap, ok := caps["drain"].(map[string]any)
	if !ok || drainCap["version"] != float64(acpwire.DrainProtocolVersion) {
		t.Fatalf("the controlling connection was told agentCapabilities.drain = %v, want version %d", caps["drain"], acpwire.DrainProtocolVersion)
	}
	for i, viewer := range []*rpc.Conn{viewerA, viewerB} {
		if got := drainTestInitialize(t, viewer); got["drain"] != nil {
			t.Fatalf("viewer %d was told agentCapabilities.drain = %v, want none", i, got["drain"])
		}
	}

	// A child created during a drain enters it before it serves anything: the
	// gate is installed at host construction, from the drain its parent named.
	t.Setenv(DrainEnv, "drain-inherited")
	booted := drainTestHost(t, false)
	// Nothing was admitted yet, so the inherited gate is already closed and
	// finally empty: it is closed before the child serves anything.
	if got := booted.drain.state(); got.DrainID != "drain-inherited" || got.Gate != acpwire.DrainGateDrained || !got.Empty {
		t.Fatalf("a bootstrapped owner reported %+v, want the inherited drain installed before serving", got)
	}
	bootedControl := drainTestConn(t, booted, false)
	bootedViewer := drainTestConn(t, booted, true)
	drainTestInitialize(t, bootedControl)
	drainTestInitialize(t, bootedViewer)
	if err := bootedViewer.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); !drainRefusal(err) {
		t.Fatalf("a prompt on a bootstrapped owner = %v, want the typed daemon_draining refusal", err)
	}

	// Two operations admitted before the fence, on different sessions: they
	// are the ones the drain must let finish.
	first, err := h.drain.admit("a turn", "sess_a")
	if err != nil {
		t.Fatalf("admit before the fence: %v", err)
	}
	second, err := h.drain.admit("a turn", "sess_b")
	if err != nil {
		t.Fatalf("admit before the fence: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		first.release()
		second.release()
	}
	t.Cleanup(release)

	// Two direct viewers race to submit on different sessions while the
	// controlling connection installs the fence.
	const drainID = "drain-1"
	var wg sync.WaitGroup
	raceErrs := make([]error, 2)
	var installed acpwire.DrainState
	start := make(chan struct{})
	for i, viewer := range []*rpc.Conn{viewerA, viewerB} {
		wg.Add(1)
		go func(i int, viewer *rpc.Conn) {
			defer wg.Done()
			<-start
			sessionID := "sess_a"
			if i == 1 {
				sessionID = "sess_b"
			}
			raceErrs[i] = viewer.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt(sessionID), nil)
		}(i, viewer)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		installed = callDrainInstall(t, control, drainID)
	}()
	close(start)
	wg.Wait()

	for i, err := range raceErrs {
		switch {
		case err == nil:
			// Admitted as the fence went in: the submission joins the drain.
		case drainRefusal(err):
			// Refused as the fence went in: typed and retryable.
		case strings.Contains(err.Error(), "unknown session"):
			// Admitted as the fence went in, and the handler ran: this host
			// has no runtime, so that is where the submission ends.
		default:
			t.Fatalf("viewer %d's racing submission = %v, want an admission or the typed daemon_draining refusal", i, err)
		}
	}

	// The install reply carries the drain, the process's boot ID, the epoch and
	// the operations admitted before the fence.
	state := callDrainState(t, control)
	if state.DrainID != drainID {
		t.Fatalf("drain_state DrainID = %q, want %q", state.DrainID, drainID)
	}
	if state.BootID == "" || state.BootID != installed.BootID {
		t.Fatalf("drain_state BootID = %q (install answered %q), want one stable process boot ID", state.BootID, installed.BootID)
	}
	if state.Gate != acpwire.DrainGateDraining {
		t.Fatalf("drain_state Gate = %q, want %q while work is admitted", state.Gate, acpwire.DrainGateDraining)
	}
	if len(state.Members) != 2 {
		t.Fatalf("drain_state Members = %+v, want the two operations admitted before the fence", state.Members)
	}
	for i, want := range []string{"sess_a", "sess_b"} {
		if state.Members[i].SessionID != want || state.Members[i].Kind != "a turn" {
			t.Fatalf("drain_state Members[%d] = %+v, want a turn in %s", i, state.Members[i], want)
		}
	}
	if state.Empty {
		t.Fatal("drain_state reported the final-empty acknowledgement while two operations are admitted")
	}
	if len(state.Blockers) != 2 {
		t.Fatalf("drain_state Blockers = %v, want one line per admitted operation", state.Blockers)
	}

	// A submission after the fence is refused with the typed, retryable code —
	// on either viewer and on the controlling connection alike, because the
	// gate belongs to the process and not to a connection.
	for i, c := range []*rpc.Conn{viewerA, viewerB, control} {
		if err := c.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); !drainRefusal(err) {
			t.Fatalf("connection %d's submission after the fence = %v, want the typed daemon_draining refusal", i, err)
		}
	}

	// No control method from an attached viewer succeeds.
	refused := func(c *rpc.Conn, method string) {
		t.Helper()
		if err := c.Call(context.Background(), method, map[string]any{"drainId": drainID}, nil); err == nil {
			t.Fatalf("%s from a viewer succeeded, want a refusal", method)
		}
	}
	for _, viewer := range []*rpc.Conn{viewerA, viewerB} {
		for _, method := range []string{acpwire.MethodDrainInstall, acpwire.MethodDrainState, acpwire.MethodDrainThaw} {
			refused(viewer, method)
		}
	}

	// The final-empty acknowledgement comes last: only once the work admitted
	// before the fence has finished.
	release()
	state = callDrainState(t, control)
	if len(state.Members) != 0 {
		t.Fatalf("drain_state Members = %+v after the admitted work finished, want none", state.Members)
	}
	if !state.Empty || state.Gate != acpwire.DrainGateDrained {
		t.Fatalf("drain_state = %+v, want the final-empty acknowledgement", state)
	}
	if state.DrainID != drainID {
		t.Fatalf("drain_state DrainID = %q after the admitted work finished, want %q still installed", state.DrainID, drainID)
	}

	// Installing the same drain again is idempotent: same gate, same epoch.
	again := callDrainInstall(t, control, drainID)
	if again.DrainID != drainID || again.Epoch != state.Epoch || again.Gate != acpwire.DrainGateDrained {
		t.Fatalf("the repeated install answered %+v, want %+v unchanged", again, state)
	}

	// Thawing with the installed ID reopens admission, and a repeat of the same
	// withdrawal is idempotent too.
	thawed := callDrainThaw(t, control, drainID)
	if !thawed.Thawed || thawed.State.Gate != acpwire.DrainGateOpen || thawed.State.DrainID != "" {
		t.Fatalf("daemon/drain_thaw answered %+v, want the gate open", thawed)
	}
	if repeat := callDrainThaw(t, control, drainID); !repeat.Thawed || repeat.State.Gate != acpwire.DrainGateOpen {
		t.Fatalf("the repeated thaw answered %+v, want the gate open and the same answer", repeat)
	}
	if err := viewerA.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); drainRefusal(err) {
		t.Fatalf("a submission after the thaw = %v, want ordinary admission", err)
	}

	// An old ID cannot thaw a newer gate.
	const newerID = "drain-2"
	newer := callDrainInstall(t, control, newerID)
	if newer.DrainID != newerID || newer.Gate != acpwire.DrainGateDrained {
		t.Fatalf("the second install answered %+v, want %q installed", newer, newerID)
	}
	stale := callDrainThaw(t, control, drainID)
	if stale.Thawed {
		t.Fatalf("an old drain ID thawed the newer gate: %+v", stale)
	}
	if stale.State.DrainID != newerID || stale.State.Gate != acpwire.DrainGateDrained {
		t.Fatalf("the stale thaw left %+v, want %q still installed", stale, newerID)
	}

	// A containerized agent's viewer refuses the control methods too: its
	// allowlist never carries them, so the refusal happens before dispatch.
	container := drainTestHost(t, true)
	containerControl := drainTestConn(t, container, false)
	containerViewer := drainTestConn(t, container, true)
	drainTestInitialize(t, containerControl)
	drainTestInitialize(t, containerViewer)
	for _, method := range []string{acpwire.MethodDrainInstall, acpwire.MethodDrainState, acpwire.MethodDrainThaw} {
		refused(containerViewer, method)
	}
	// Its prompt is admitted until the containing process's gate closes, and
	// then refused; the allowlist keeps the prompt, so this is the gate's
	// refusal rather than the container's.
	callDrainInstall(t, containerControl, "container-drain")
	if err := containerViewer.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); !drainRefusal(err) {
		t.Fatalf("a container viewer's submission during a drain = %v, want the typed daemon_draining refusal", err)
	}
}
