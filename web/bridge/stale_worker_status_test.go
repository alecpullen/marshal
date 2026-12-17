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

// staleRunningItem is a Factory item whose worker's runtime is live while the
// fleet's registry caches a "running" status unchanged for longer than the stale
// bound, and the agent itself answers session/turn with no running turn (idle).
// The item is journalled in state, with effects as effects builds them.
func staleRunningItem(t *testing.T, state string, effects func(FactoryWorker) []FactoryEffect) (*Fleet, *Registry, *FactoryStore, FactoryItem, FactoryWorker) {
	t.Helper()
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	f, reg, rt, w := staleStatusFleet(t)
	f.git = nil // the retained checkout is a fixture, not a repository
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	i, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: w.AgentID, Project: rt.root, SessionID: w.SessionID, SourceKind: "git",
		FactoryItemID: i.ID, FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID}
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	i, err = s.Update(i.ID, "stale-running", i.Version, json.RawMessage(`{"kind":"stale-running"}`), func(dst *FactoryItem) error {
		dst.State = state
		dst.Approvals = loopItem().Approvals
		dst.Grants = loopItem().Grants
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "impl-1", BaseSHA: "base", StartedAt: now}}
		dst.Effects = effects(w)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return f, reg, s, i, w
}

// staleProcessGone records the agent's process as gone: the process the socket
// record names is not alive.
func staleProcessGone(t *testing.T, f *Fleet, w FactoryWorker) {
	t.Helper()
	if err := writeAgentRecord(agentRecordPath(f.stateDir, w.AgentID), agentRecord{
		Key: w.AgentID, PID: 1 << 22, Token: "t", Socket: "/nonexistent", Marshal: "marshal", Version: "test",
	}); err != nil {
		t.Fatal(err)
	}
}

// TestAttestationSettlesOnAStaleCachedRunningWorker: the operator's attestation
// on a worker whose cached status says running, while the agent answers idle or
// its process is gone, settles the item rather than refusing it for a runtime
// (decision 2).
func TestAttestationSettlesOnAStaleCachedRunningWorker(t *testing.T) {
	for _, gone := range []bool{false, true} {
		name := "agent idle"
		if gone {
			name = "process gone"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f, reg, s, i, w := staleRunningItem(t, "recovering", func(w FactoryWorker) []FactoryEffect {
				return []FactoryEffect{{ID: "impl-1", Kind: "implement", Status: "completed", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base",
					Outcome: &FactoryOutcome{EffectID: "impl-1", Confirmed: true, Report: &FactoryReport{OperationID: "impl-1", Outcome: "bogus"}}}}
			})
			if gone {
				staleProcessGone(t, f, w)
			}
			i, err := s.Update(i.ID, "decision", i.Version, json.RawMessage(`{"kind":"decision"}`), func(dst *FactoryItem) error {
				factoryDecision(dst, "recovery", "previous worker remains unconfirmed: "+w.AgentID, time.Now())
				dst.State = "recovering"
				return nil
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
			got, err := c.Command(ctx, i.ID, FactoryCommand{Kind: "recover", RequestID: "attest", ExpectedVersion: i.Version, ConfirmPreviousWorkerStopped: true, Reason: "The worker " + w.AgentID + " has stopped"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("the stale cached running status held the item: %+v", got.Decision)
			}
			if got.State != "implementing" {
				t.Fatalf("state = %q, want the step after the completed implement", got.State)
			}
			if info, _ := reg.lookup(w.SessionID); info.Busy {
				t.Fatal("the cached running status was not corrected")
			}
		})
	}
}

// TestItemStopSettlesOnAStaleCachedRunningWorker: a stopping item is not held
// by a cached running status the agent contradicts, whether the agent answers
// idle or its process is gone (decision 2).
func TestItemStopSettlesOnAStaleCachedRunningWorker(t *testing.T) {
	for _, gone := range []bool{false, true} {
		name := "agent idle"
		if gone {
			name = "process gone"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f, _, s, i, w := staleRunningItem(t, "stopping", func(w FactoryWorker) []FactoryEffect {
				return []FactoryEffect{
					{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: w.Role, Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
					{ID: "impl-1", Kind: "implement", Status: "dispatched", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base", TurnID: "turn-1"},
				}
			})
			if gone {
				staleProcessGone(t, f, w)
			}
			c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
			got, err := c.reconcile(ctx, i, false, "")
			if err != nil {
				t.Fatal(err)
			}
			last := got.Effects[len(got.Effects)-1]
			if last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "stopped after turn and active work observed idle" {
				t.Fatalf("the stop was held by the stale cached running status: state=%s effect=%+v", got.State, last)
			}
			if got.Decision != nil {
				t.Fatalf("the item kept a decision: %+v", got.Decision)
			}
		})
	}
}

// TestCollectionAsksTheAgentForAStaleCachedRunningWorker: collecting a
// dispatched turn asks the agent's session/turn even while the fleet's cached
// status says running, rather than trusting that cache (decision 2).
func TestCollectionAsksTheAgentForAStaleCachedRunningWorker(t *testing.T) {
	ctx := context.Background()
	f, reg, s, i, w := staleRunningItem(t, "implementing", func(w FactoryWorker) []FactoryEffect {
		return []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: w.Role, Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "impl-1", Kind: "implement", Status: "dispatched", WorkerRole: w.Role, Round: 1, ApprovalRevision: 1, Worker: &w, ExpectedBase: "base", TurnID: "turn-1", PreTurn: &FactoryPreTurn{}},
		}
	})
	rt := f.runtimes[w.AgentID]
	tr, ok := rt.child.Transport.(*captureTransport)
	if !ok {
		t.Fatal("the worker's transport is not a capture transport")
	}
	if info, _ := reg.lookup(w.SessionID); !info.Busy {
		t.Fatal("the test's premise is wrong: the cached status is not running")
	}
	c := NewFactoryController(s, parkedResumeEffects(f, i), time.Now)
	next, err := c.reconcile(ctx, i, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if next.ID != i.ID || next.Effects[len(next.Effects)-1].Status != "dispatched" {
		t.Fatalf("the dispatched effect was not left in flight to collect: %+v", next.Effects)
	}
	// The collection runs on a goroutine of its own, which a newer image
	// counts apart from the controller's active WaitGroup: wait for its
	// journal rather than a WaitGroup that may no longer hold it.
	got := waitCollectedItem(t, s, i.ID)

	tr.mu.Lock()
	asked := false
	for _, f := range tr.seen {
		if f.method == "session/turn" {
			asked = true
		}
	}
	tr.mu.Unlock()
	if !asked {
		t.Fatal("collecting the turn trusted the cached running status; the agent was not asked session/turn")
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("the collection did not journal the agent's answer: effect=%+v decision=%+v", last, got.Decision)
	}
}

// waitCollectedItem waits until the item's newest effect is no longer
// dispatched: the collection journals its answer on a goroutine of its own.
func waitCollectedItem(t *testing.T, s *FactoryStore, id string) FactoryItem {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		item, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(item.Effects) > 0 && item.Effects[len(item.Effects)-1].Status != "dispatched" {
			return item
		}
		if time.Now().After(deadline) {
			t.Fatalf("the collection did not journal the agent's answer within the bound: %+v", item.Effects)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestStaleRunningStatusTurnErrorLeavesTheCacheStanding: a session/turn error
// is not the agent answering idle, so the cached running status stands
// (decision 2); only an idle answer or a gone process corrects the record.
func TestStaleRunningStatusTurnErrorLeavesTheCacheStanding(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	ctx := context.Background()
	f := testFleet(t)
	tr := &captureTransport{
		results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{}`)},
		errs:    map[string]*rpcError{"session/turn": {Code: -32603, Message: "internal error"}},
	}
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

	if !f.workerRunning(ctx, rt, w.SessionID) {
		t.Fatal("a session/turn error was treated as the agent answering idle")
	}
	if info, _ := reg.lookup(w.SessionID); !info.Busy {
		t.Fatal("the cached running status was corrected from an error that never answered idle")
	}
	if info, _ := reg.lookup(w.SessionID); info.busySince.IsZero() {
		t.Fatal("the cached running status lost its stale timestamp on an error")
	}
}

// TestReserveTurnStampsAndReleaseTurnClearsBusySince: a reservation claims
// the turn with a timestamp, so a reservation whose dispatch never ran ages out
// and is confirmed with the agent; releasing it clears that timestamp too.
func TestReserveTurnStampsAndReleaseTurnClearsBusySince(t *testing.T) {
	child := &Child{Transport: &captureTransport{}}
	reg := NewRegistry(child)
	reg.track("s1", "/p")
	if err := reg.reserveTurn("s1"); err != nil {
		t.Fatal(err)
	}
	info, _ := reg.lookup("s1")
	if !info.Busy || info.busySince.IsZero() {
		t.Fatalf("the reservation claimed the turn with no timestamp: busy=%v since=%v", info.Busy, info.busySince)
	}
	reg.releaseTurn("s1")
	info, _ = reg.lookup("s1")
	if info.Busy || !info.busySince.IsZero() {
		t.Fatalf("the released reservation kept busy or its timestamp: busy=%v since=%v", info.Busy, info.busySince)
	}
}

// TestStaleRunningStatusRefreshesTheCacheFromAConfirmedTurn: an agent that
// confirms its turn runs refreshes the cached status's timestamp, so a long
// turn is asked once per stale interval rather than on every observation.
func TestStaleRunningStatusRefreshesTheCacheFromAConfirmedTurn(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	ctx := context.Background()
	f, reg, rt, w := staleStatusFleet(t)
	tr := rt.child.Transport.(*captureTransport)
	tr.results["session/turn"] = json.RawMessage(`{"running":{"turnId":"turn-1"}}`)
	before := time.Now()
	if !f.workerRunning(ctx, rt, w.SessionID) {
		t.Fatal("workerRunning did not trust the agent's answer that the turn runs")
	}
	info, _ := reg.lookup(w.SessionID)
	if !info.Busy || info.busySince.Before(before) {
		t.Fatalf("the confirmed turn did not refresh the cached status's timestamp: busy=%v since=%v", info.Busy, info.busySince)
	}
}

// TestDrainBlockerFollowsTheAgentsOwnGateNotACachedStatus: a drain's blocker
// count for an agent is the gate its own process reports, not the fleet's
// registry cached running status (decision 2).
func TestDrainBlockerFollowsTheAgentsOwnGateNotACachedStatus(t *testing.T) {
	old := statusStaleAfter
	statusStaleAfter = 20 * time.Millisecond
	t.Cleanup(func() { statusStaleAfter = old })

	ctx := ctlContext(t)
	x := newDrainOwnerFixture(t)
	a := Agent{ID: "drain-idle", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, a); err != nil {
		t.Fatal(err)
	}
	x.gate(a.ID).set("draining", 0)
	startDrain(t, x)
	x.f.InstallDrainGates(ctx)
	blockers := drainBlockers(x.c.Status())
	b, ok := blockers[drainOwnerAgent(a.ID)]
	if !ok {
		t.Fatalf("the drain has no blocker for the idle agent: %v", blockerIDs(blockers))
	}
	if b.Running != 0 {
		t.Fatalf("the drain counts %d running for an agent whose own gate reports none", b.Running)
	}

	// The owner's own gate reports a turn: the blocker follows that.
	x.gate(a.ID).set("draining", 1)
	x.f.InstallDrainGates(ctx)
	b, ok = drainBlockers(x.c.Status())[drainOwnerAgent(a.ID)]
	if !ok || b.Running != 1 {
		t.Fatalf("the drain did not follow the agent's own gate: blocker=%+v present=%v", b, ok)
	}
}

// TestAgentRestoredAfterReexecClearsTheInterruptedMarker: a daemon image
// marks every record interrupted at startup before it reattaches to the agents
// that survived the swap (cmd/webbridge/main.go), and a reattached agent whose
// saved session is restored runs again. Its record must stop reporting its last
// turn as interrupted, or GET /api/agents keeps answering interrupted: true
// for an agent that is running (stale-worker status, decision 1's cause).
func TestAgentRestoredAfterReexecClearsTheInterruptedMarker(t *testing.T) {
	stateDir := shortStateDir(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: "worker-interrupted", Project: t.TempDir(), OwnerID: "test", Origin: "test",
		SessionID: "sess-1", Workspace: &AgentWorkspace{Name: "w"}}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	if err := ws.MarkAllInterrupted(); err != nil {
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
	st, ok := agentStatusFor(f, a.ID)
	if !ok {
		t.Fatal("the fleet has no record for the restored agent")
	}
	if st.Interrupted {
		t.Fatal("the record kept reporting its last turn as interrupted after the reattach")
	}
	f.SetCloseDetaches(true)
	f.Close()
}
