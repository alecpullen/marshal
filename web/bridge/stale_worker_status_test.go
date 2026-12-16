package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// scenarioEnvDir names the directory a fake socket-served agent watches for
// the files that end its turn, end its process, or ask it to answer a request
// with a turn running or idle. It is how a test drives the agent across the
// several daemon images that reattach to the same process.
const scenarioEnvDir = "HELPER_SCENARIO_DIR"

// scenarioDirFor answers the directory the fake agent was given, and whether
// this helper is one.
func scenarioDir() string { return os.Getenv(scenarioEnvDir) }

// fakeTurnAgent is the fake socket-served agent: it serves one connection at a
// time, answers the lifecycle and turn reads, and reports a turn running until
// the test says it ended. Sessions belong to the process, not the connection,
// so it accepts again after a hangup.
type fakeTurnAgent struct {
	dir string
	// state is guarded by mu. conn is the connection the agent serves now, nil
	// between connections; ended reports whether the turn has ended.
	mu      sync.Mutex
	conn    net.Conn
	enc     *json.Encoder
	ended   bool
	token   string
	startAt int64
	// prompted is whether a session/prompt request was received; it is kept
	// even after its connection closed, so the turn stays running.
	prompted bool
}

// runTurnStatusAgent serves the ACP read surface the bridge asks of a socket-
// served agent across several daemon images. It answers agent/identity with its
// token and process ID, session/load and session/follow with an empty object,
// session/turn with the turn it is running (or nothing once the test ends it),
// and session/end_work as idle. The test controls the turn through files in
// the scenario directory:
//
//   - "end-turn": the turn ends; the agent sends a session/update of kind
//     turn_end to the connection it serves now (when one is attached).
//   - "exit": the process exits at once, as a killed agent does.
func runTurnStatusAgent(addr, dir string) {
	network, path, err := parseHelperListen(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper turn agent:", err)
		os.Exit(1)
	}
	ln, err := net.Listen(network, path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper turn agent:", err)
		os.Exit(1)
	}
	defer ln.Close()
	if network == "unix" {
		if err := os.Chmod(path, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "helper turn agent:", err)
			os.Exit(1)
		}
	}
	// A process spawned after an exit signal consumed it: the signal ended the
	// process it was written for, not the replacement the bridge started.
	_ = os.Remove(filepath.Join(dir, "exit"))

	agent := &fakeTurnAgent{
		dir:     dir,
		token:   os.Getenv(agentTokenEnv),
		startAt: time.Now().UnixMilli(),
	}

	go agent.watchScenario()

	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		agent.serveConn(conn)
		_ = conn.Close()
	}
}

// fail writes a debug line and exits without failing the test binary's own
// run: the helper is a separate process.
func (a *fakeTurnAgent) fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "helper turn agent: "+format+"\n", args...)
}

// write sends one frame on the connection the agent serves now, if one is
// attached. A frame nobody is attached for is dropped, exactly as the real
// agent's sink drops a notification with no connection.
func (a *fakeTurnAgent) write(frame any) {
	a.mu.Lock()
	enc := a.enc
	a.mu.Unlock()
	if enc == nil {
		return
	}
	_ = enc.Encode(frame)
}

// watchScenario waits for the test's files. A turn's end is announced once to
// whichever connection is attached at that moment; a process exit ends the
// helper at once.
func (a *fakeTurnAgent) watchScenario() {
	for {
		if _, err := os.Stat(filepath.Join(a.dir, "exit")); err == nil {
			os.Exit(0)
		}
		if _, err := os.Stat(filepath.Join(a.dir, "end-turn")); err == nil {
			a.mu.Lock()
			already := a.ended
			a.ended = true
			a.mu.Unlock()
			if !already {
				a.write(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": "sess-1",
						"update": map[string]any{
							"kind":       "turn_end",
							"turnId":     "turn-1",
							"stopReason": "end_turn",
						},
					},
				})
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// serveConn answers one connection until it closes. The connection's write is
// serialized with the scenario watcher's notification.
func (a *fakeTurnAgent) serveConn(conn net.Conn) {
	a.mu.Lock()
	a.conn = conn
	a.enc = json.NewEncoder(conn)
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.conn == conn {
			a.conn, a.enc = nil, nil
		}
		a.mu.Unlock()
	}()

	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 4096), maxFrameBytes)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification: the agent's answers are the reads
		}
		a.mu.Lock()
		ended := a.ended
		a.mu.Unlock()
		_, running := os.Stat(filepath.Join(a.dir, "turn-running"))
		turnRunning := running == nil && !ended
		var result any
		switch req.Method {
		case "agent/identity":
			result = map[string]any{"token": a.token, "pid": os.Getpid()}
		case "initialize":
			result = map[string]any{
				"protocolVersion":     1,
				"agentInfo":           map[string]any{"name": "marshal", "title": "Marshal", "version": "test"},
				"agentCapabilities":   map[string]any{},
				"sessionCapabilities": map[string]any{},
			}
		case "session/load", "session/follow", "session/access_state", "session/status", "session/end_work":
			result = map[string]any{}
		case "session/new":
			a.mu.Lock()
			a.prompted = true
			a.mu.Unlock()
			result = map[string]any{"sessionId": "sess-1"}
		case "session/prompt":
			// A prompt is held: the turn stays running until the test ends it
			// with the scenario file. A held prompt is answered when the turn
			// ends, the way the real agent's durable prompt handler replies.
			a.mu.Lock()
			a.prompted = true
			a.mu.Unlock()
			for {
				a.mu.Lock()
				ended = a.ended
				a.mu.Unlock()
				if ended {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			result = map[string]any{"stopReason": "end_turn"}
		case "session/turn":
			if turnRunning {
				result = map[string]any{"running": map[string]any{"turnId": "turn-1", "startedAt": a.startAt}}
			} else {
				result = map[string]any{}
			}
		default:
			result = req.Method
		}
		a.mu.Lock()
		enc := a.enc
		a.mu.Unlock()
		if enc == nil {
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
}

// turnStatusFleet builds a fleet whose host agents are socket-served by the
// fake turn agent in dir. The workspace is shared between the several fleets a
// test starts, standing in for the process images a re-exec replaces.
func turnStatusFleet(t *testing.T, ws *Workspace, stateDir, dir string) *Fleet {
	t.Helper()
	f := NewFleet(ws, os.Args[0], nil, stateDir, Limits{}, "test")
	f.newRuntime = func(a Agent) (*Child, error) {
		return &Child{
			MarshalBin: os.Args[0],
			Env:        socketAgentEnv(t, scenarioEnvDir+"="+dir),
			Socket:     f.socketOptions(a.ID),
		}, nil
	}
	return f
}

// agentStatusFor answers the fleet's status record for id.
func agentStatusFor(f *Fleet, id string) (AgentStatus, bool) {
	for _, st := range f.Snapshot() {
		if st.ID == id {
			return st, true
		}
	}
	return AgentStatus{}, false
}

// staleStatusFleet builds a fleet with one worker whose runtime is a capture
// transport answering the agent's reads, its registry cached status set to
// "running" and backdated beyond the stale bound, so the cached status says
// running while the agent itself answers session/turn with an empty object.
func staleStatusFleet(t *testing.T) (*Fleet, *Registry, *agentRuntime, FactoryWorker) {
	t.Helper()
	f := testFleet(t)
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/end_work": json.RawMessage(`{}`),
		"session/turn":     json.RawMessage(`{}`),
	}}
	child := &Child{Transport: tr}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatalf("start the child: %v", err)
	}
	t.Cleanup(child.Stop)
	rt := &agentRuntime{id: "a1", root: "/p", child: child, reg: reg}
	f.mu.Lock()
	f.runtimes["a1"] = rt
	f.mu.Unlock()
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1"}
	reg.track("s1", "/p")
	reg.setBusy("s1", true)
	reg.mu.Lock()
	reg.sessions["s1"].busySince = time.Now().Add(-2 * statusStaleAfter)
	reg.mu.Unlock()
	return f, reg, rt, w
}

// TestStaleRunningStatusAsksTheAgent: a cached "running" unchanged for longer
// than the stale bound is confirmed with the agent (stale-worker status,
// decision 2). An agent that answers idle is treated as idle and the record
// corrected.
func TestStaleRunningStatusAsksTheAgent(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	ctx := context.Background()
	f, reg, rt, w := staleStatusFleet(t)
	if info, _ := reg.lookup(w.SessionID); !info.Busy {
		t.Fatal("the cached status is not running; the test's premise is wrong")
	}
	if f.workerRunning(ctx, rt, w.SessionID) {
		t.Fatal("workerRunning trusted the stale cached running status")
	}
	if info, _ := reg.lookup(w.SessionID); info.Busy {
		t.Fatal("the record was not corrected after the agent answered idle")
	}
}

// TestStaleRunningStatusProcessGoneIsIdle: a cached "running" unchanged for
// longer than the stale bound, for an agent whose recorded process is gone, is
// treated as stopped and the record corrected.
func TestStaleRunningStatusProcessGoneIsIdle(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	stateDir := shortStateDir(t)
	f, reg, rt, w := staleStatusFleet(t)
	f.stateDir = stateDir
	if err := writeAgentRecord(agentRecordPath(stateDir, rt.id), agentRecord{
		Key: rt.id, PID: 1 << 22, Token: "t", Socket: "/nonexistent", Marshal: "marshal", Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if f.workerRunning(context.Background(), rt, w.SessionID) {
		t.Fatal("workerRunning trusted a running status whose recorded process is gone")
	}
	if info, _ := reg.lookup(w.SessionID); info.Busy {
		t.Fatal("the record was not corrected after its recorded process was gone")
	}
}

// TestStopWorkerOnAStaleIdleWorkerSettlesAtOnce: stop_worker for a worker whose
// cached "running" the agent contradicts settles at once, rather than refusing
// it as not confirmed idle (decision 3).
func TestStopWorkerOnAStaleIdleWorkerSettlesAtOnce(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	ctx := context.Background()
	f, _, rt, w := staleStatusFleet(t)
	if err := f.confirmFactoryRuntimeIdle(ctx, rt, w); err != nil {
		t.Fatalf("a stale worker the agent answered idle was refused: %v", err)
	}
}

// TestAgentStatusCarriesTheProcessID: GET /api/agents reports each agent's
// process ID, so an operator can tell from outside whether it runs (decision 4).
func TestAgentStatusCarriesTheProcessID(t *testing.T) {
	stateDir := shortStateDir(t)
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	if err := ws.PutAgent(Agent{ID: "a1", Project: t.TempDir(), OwnerID: "test", Origin: "test", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := writeAgentRecord(agentRecordPath(stateDir, "a1"), agentRecord{
		Key: "a1", PID: os.Getpid(), Token: "t", Socket: "/nonexistent", Marshal: "marshal", Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, os.Args[0], nil, stateDir, Limits{}, "test")
	child := &Child{Transport: &captureTransport{}}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatalf("start the child: %v", err)
	}
	t.Cleanup(child.Stop)
	f.mu.Lock()
	f.runtimes["a1"] = &agentRuntime{id: "a1", root: "/p", child: child, reg: reg}
	f.mu.Unlock()
	st, ok := agentStatusFor(f, "a1")
	if !ok {
		t.Fatal("the fleet has no record for agent a1")
	}
	if st.ProcessID != os.Getpid() {
		t.Fatalf("processId = %d, want %d", st.ProcessID, os.Getpid())
	}
}

// waitStatus waits until the fleet's status record for id answers want, within
// the bound.
func waitStatus(t *testing.T, f *Fleet, id string, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, ok := agentStatusFor(f, id)
		if !ok {
			t.Fatalf("the fleet has no record for agent %s", id)
		}
		if string(st.Status) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent %s status = %q (activity %q, updatedAt %v, interrupted %v), want %q",
				id, st.Status, st.Activity, st.UpdatedAt, st.Interrupted, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// TestAgentStatusFollowsItsTurnAfterReexecs starts a socket-served agent with
// a turn running, re-attaches two new daemon images to it in quick succession,
// then lets the turn end. The fleet's record must follow the turn.
func TestAgentStatusFollowsItsTurnAfterReexecs(t *testing.T) {
	stateDir := shortStateDir(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: "worker-turn", Project: t.TempDir(), OwnerID: "test", Origin: "test",
		SessionID: "sess-1", Workspace: &AgentWorkspace{Name: "w"}}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "turn-running"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := turnStatusFleet(t, ws, stateDir, dir)
	if errs := f.ReattachAll(ctx); len(errs) != 0 {
		t.Fatalf("ReattachAll: %v", errs)
	}
	rec, err := readAgentRecord(agentRecordPath(stateDir, a.ID))
	if err != nil {
		t.Fatalf("the agent's record: %v", err)
	}
	t.Cleanup(func() {
		// The helper may have been respawned after this fleet's generation:
		// the record names the process that serves the socket now.
		if cur, err := readAgentRecord(agentRecordPath(stateDir, a.ID)); err == nil {
			_ = killProcessGroup(cur.PID)
		}
		_ = killProcessGroup(rec.PID)
	})

	waitStatus(t, f, a.ID, "running")

	for i := 0; i < 2; i++ {
		f.SetCloseDetaches(true)
		f.Close()
		f = turnStatusFleet(t, ws, stateDir, dir)
		if errs := f.ReattachAll(ctx); len(errs) != 0 {
			t.Fatalf("ReattachAll %d: %v", i+2, errs)
		}
	}
	waitStatus(t, f, a.ID, "running")

	if err := os.WriteFile(filepath.Join(dir, "end-turn"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f, a.ID, "idle")
	f.SetCloseDetaches(true)
	f.Close()
}

// TestAgentStatusFollowsItsExitAfterReexecs starts a socket-served agent with
// a turn running, re-attaches two new daemon images to it in quick succession,
// then ends the agent's process. The fleet's record must follow its exit.
func TestAgentStatusFollowsItsExitAfterReexecs(t *testing.T) {
	stateDir := shortStateDir(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: "worker-exit", Project: t.TempDir(), OwnerID: "test", Origin: "test",
		SessionID: "sess-1", Workspace: &AgentWorkspace{Name: "w"}}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "turn-running"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := turnStatusFleet(t, ws, stateDir, dir)
	if errs := f.ReattachAll(ctx); len(errs) != 0 {
		t.Fatalf("ReattachAll: %v", errs)
	}
	rec, err := readAgentRecord(agentRecordPath(stateDir, a.ID))
	if err != nil {
		t.Fatalf("the agent's record: %v", err)
	}
	t.Cleanup(func() {
		// The helper may have been respawned after this fleet's generation:
		// the record names the process that serves the socket now.
		if cur, err := readAgentRecord(agentRecordPath(stateDir, a.ID)); err == nil {
			_ = killProcessGroup(cur.PID)
		}
		_ = killProcessGroup(rec.PID)
	})

	waitStatus(t, f, a.ID, "running")

	for i := 0; i < 2; i++ {
		f.SetCloseDetaches(true)
		f.Close()
		f = turnStatusFleet(t, ws, stateDir, dir)
		if errs := f.ReattachAll(ctx); len(errs) != 0 {
			t.Fatalf("ReattachAll %d: %v", i+2, errs)
		}
	}
	waitStatus(t, f, a.ID, "running")

	_ = os.Remove(filepath.Join(dir, "turn-running"))
	if err := os.WriteFile(filepath.Join(dir, "exit"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f, a.ID, "idle")
	f.SetCloseDetaches(true)
	f.Close()
}
