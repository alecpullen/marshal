// web/bridge/factory_dispatch_child_exit_test.go — a worker dispatch whose
// request was lost to its worker's child process exiting is settled from the
// restored session's turn state: re-dispatched when the prompt never ran,
// collected when a new turn exists, and uncertain only when neither can be
// proven (factory worker exit, R2).
package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// lostDispatchTransport is a fake transport for one worker's child: the write
// that carries a session/prompt request fails with the broken pipe a write to
// a dead control socket reports, and every other request is answered from
// the results a test states. The results and the error for session/turn are
// read and written under the transport's own mutex, so a test can change the
// session's turn state while the bridge reads it.
type lostDispatchTransport struct {
	mu        sync.Mutex
	results   map[string]json.RawMessage
	stacks    []json.RawMessage
	turnError *rpcError
	out       io.WriteCloser
}

// setStacks states the session/stack answers in order, one read each: the
// dispatcher's read before the prompt is the first, and the read the session
// is asked after the lost request is the next. The last answer repeats.
func (t *lostDispatchTransport) setStacks(stacks ...json.RawMessage) {
	t.mu.Lock()
	t.stacks = stacks
	t.mu.Unlock()
}

// nextStack pops the next stated stack, repeating the last. The caller holds
// t.mu.
func (t *lostDispatchTransport) nextStack() json.RawMessage {
	if len(t.stacks) == 0 {
		return nil
	}
	raw := t.stacks[0]
	if len(t.stacks) > 1 {
		t.stacks = t.stacks[1:]
	}
	return raw
}

func newLostDispatchTransport(results map[string]json.RawMessage) *lostDispatchTransport {
	return &lostDispatchTransport{results: results}
}

func (t *lostDispatchTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	t.mu.Lock()
	t.out = stdoutW
	t.mu.Unlock()
	go t.serve(stdinR, stdoutW)
	return &promptLostWriter{WriteCloser: stdinW, t: t}, stdoutR, io.NopCloser(strings.NewReader("")), nil
}

// promptLostWriter fails the write that carries a worker prompt with the
// broken pipe a write to a dead control socket reports, and passes every
// other frame to the pipe.
type promptLostWriter struct {
	io.WriteCloser
	t *lostDispatchTransport
}

func (w *promptLostWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), `"method":"session/prompt"`) {
		return 0, lostPromptFailure()
	}
	return w.WriteCloser.Write(p)
}

// lostPromptFailure is the error the prompt write fails with: the broken
// pipe a write to a dead worker's control socket reports.
func lostPromptFailure() error {
	return &net.OpError{Op: "write", Net: "unix", Err: os.NewSyscallError("write", syscall.EPIPE)}
}

func (t *lostDispatchTransport) serve(r io.Reader, w io.WriteCloser) {
	defer w.Close()
	sc := bufio.NewScanner(r)
	enc := json.NewEncoder(w)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		t.mu.Lock()
		if req.Method == "session/turn" && t.turnError != nil {
			turnErr := t.turnError
			t.mu.Unlock()
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": turnErr})
			continue
		}
		if req.Method == "session/stack" {
			if raw := t.nextStack(); raw != nil {
				t.mu.Unlock()
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": raw})
				continue
			}
		}
		raw, ok := t.results[req.Method]
		t.mu.Unlock()
		if !ok {
			if req.Method == "session/end_work" {
				raw = json.RawMessage(`{"items":[]}`)
			} else {
				raw = json.RawMessage(`{}`)
			}
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": raw})
	}
}

func (t *lostDispatchTransport) setResult(method string, raw json.RawMessage) {
	t.mu.Lock()
	t.results[method] = raw
	t.mu.Unlock()
}

func (t *lostDispatchTransport) setTurnError(err *rpcError) {
	t.mu.Lock()
	t.turnError = err
	t.mu.Unlock()
}

func (t *lostDispatchTransport) Wait() error { return nil }

func (t *lostDispatchTransport) Signal(os.Signal) error {
	t.mu.Lock()
	out := t.out
	t.mu.Unlock()
	if out != nil {
		_ = out.Close()
	}
	return nil
}

func (t *lostDispatchTransport) Kill() error   { return t.Signal(nil) }
func (t *lostDispatchTransport) Detach() error { return t.Kill() }

// lostDispatchFixture builds a world whose newest journal effect is a
// dispatched implement or describe step on one worker, whose child's control
// channel fails the write that carries its prompt with a broken pipe. The
// stack the dispatcher reads before the prompt is turn-1's, and
// session/turn's answer is the test's to state.
func lostDispatchFixture(t *testing.T, request, kind string) (*turnFixture, *lostDispatchTransport) {
	t.Helper()
	root := t.TempDir()
	mustGit(t, root, "init", "--initial-branch=main")
	mustGit(t, root, "config", "user.email", "test@example.com")
	mustGit(t, root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, root, "add", "-A")
	mustGitAt(t, root, "2026-01-01T00:00:00Z", "commit", "-m", "seed")
	baseOut, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	base := strings.TrimSpace(string(baseOut))

	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	created, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cfg := factoryReq().Config
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn", ApprovalRevision: 1}
	item, err := s.Update(created.ID, request+"-shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.BaseSHA = base
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: "plan", Spec: "spec", PlanHash: FactoryPlanHash("plan", "spec"), Config: cfg, ApprovedAt: time.Now()}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "op1", BaseSHA: base, StartedAt: time.Now()}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "op1", Kind: kind, Status: "dispatched", WorkerRole: "implementer",
			Round: 1, ApprovalRevision: 1, Worker: &dst.Workers[0], ExpectedBase: base,
		})
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	tr := newLostDispatchTransport(map[string]json.RawMessage{
		"session/turn": json.RawMessage(`{"last":{"turnId":"turn-1","stopReason":"end_turn"}}`),
	})
	tr.setStacks(turnStack(t, "turn-1", "implemented the step"))
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	agent := Agent{ID: worker.AgentID, Project: root, SessionID: worker.SessionID,
		FactoryItemID: item.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(agent); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	child := &Child{Transport: tr, Owner: "agent " + worker.AgentID}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg.track(worker.SessionID, AgentPath(root))
	fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: root, sessionID: worker.SessionID, child: child, reg: reg}
	fleet.sessionAgent[worker.SessionID] = worker.AgentID
	if err := fleet.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	workers := newFactoryWorkers(fleet)
	workers.synthesize = func(context.Context, factorySynthRequest) (factorySynthResponse, error) {
		return factorySynthResponse{Outcome: "complete", Summary: "implemented"}, nil
	}
	ctrl := NewFactoryController(s, &turnCollectEffects{fleet: fleet, workers: workers}, time.Now)
	// The local host is the one a collection asks whether the worker is live:
	// the controller resolves it from its hosts map rather than from a
	// test-double effects adapter.
	ctrl.hosts = map[string]factoryHost{factoryHostLocal: newFactoryLocalHost(fleet, workers, nil)}
	fleet.SetFactoryController(ctrl)
	return &turnFixture{fleet: fleet, store: s, ctrl: ctrl, item: item, worker: worker, root: root}, tr
}

// TestDispatchLostToChildExitIsRedispatched: a dispatch whose prompt write
// failed because the worker's child process exited, and whose session shows
// nothing new — nothing running, and the stack still the one the dispatcher
// read before the prompt — sends the same step again within the bounded
// stall budget: the effect goes back to prepared with one stall retry and a
// cause naming the exit, charging no repair round and raising no decision.
// A describe step is settled the same way as an implement step.
func TestDispatchLostToChildExitIsRedispatched(t *testing.T) {
	for _, kind := range []string{"implement", "describe"} {
		t.Run(kind, func(t *testing.T) {
			fx, _ := lostDispatchFixture(t, "lost-redispatch-"+kind, kind)
			dispatched := storeItem(t, fx.store, fx.item.ID)
			e := dispatched.Effects[len(dispatched.Effects)-1]
			if err := fx.ctrl.finishDispatch(context.Background(), dispatched, e); err != nil {
				t.Fatalf("finishDispatch = %v, want the step re-dispatched", err)
			}

			item := storeItem(t, fx.store, fx.item.ID)
			last := item.Effects[len(item.Effects)-1]
			if last.Status != "prepared" {
				t.Fatalf("the lost dispatch left the step %q, want it prepared for retry: %+v history %+v outcome %+v", last.Status, last, item.History, last.Outcome)
			}
			if last.StallRetries != 1 {
				t.Fatalf("the lost dispatch records %d stall retries, want 1", last.StallRetries)
			}
			const cause = "the worker process exited before the step started"
			if !strings.Contains(last.StallCause, cause) {
				t.Fatalf("the stall cause %q does not name the exit", last.StallCause)
			}
			msg, ok := factoryEventMessage(item, "stall_retry")
			if !ok || !strings.Contains(msg, cause) {
				t.Fatalf("the stall retry is not journalled with the exit: %q (found %v)", msg, ok)
			}
			if item.Decision != nil {
				t.Fatalf("the lost dispatch raised a decision for a person: %+v", item.Decision)
			}
			if len(item.Rounds) != 1 {
				t.Fatalf("the lost dispatch charged %d rounds, want the round unchanged", len(item.Rounds))
			}
		})
	}
}

// TestDispatchLostToChildExitWithNewTurnIsCollected: the same failure, but
// the session shows a turn the journal does not name — running, or finished
// after the dispatch. The effect stays dispatched, naming the turn the session
// showed, and the recovery pass collects it the way a restarted daemon
// collects one. A describe step is collected the same way.
func TestDispatchLostToChildExitWithNewTurnIsCollected(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  string
		shape func(*testing.T, *lostDispatchTransport)
	}{
		{"implement running", "implement", func(_ *testing.T, tr *lostDispatchTransport) {
			tr.setResult("session/turn", json.RawMessage(`{"running":{"turnId":"turn-2"}}`))
		}},
		{"implement finished", "implement", func(t *testing.T, tr *lostDispatchTransport) {
			tr.setResult("session/turn", json.RawMessage(`{"last":{"turnId":"turn-2","stopReason":"end_turn"}}`))
			// The dispatcher's read before the prompt is turn-1's stack; the
			// read after the lost request is the new turn's.
			tr.setStacks(turnStack(t, "turn-1", "implemented the step"), turnStack(t, "turn-2", "implemented the step"))
		}},
		{"describe running", "describe", func(_ *testing.T, tr *lostDispatchTransport) {
			tr.setResult("session/turn", json.RawMessage(`{"running":{"turnId":"turn-2"}}`))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, tr := lostDispatchFixture(t, "lost-new-turn-"+strings.ReplaceAll(tc.name, " ", "-"), tc.kind)
			tc.shape(t, tr)
			t.Cleanup(func() { _ = fx.ctrl.Quiesce() })

			dispatched := storeItem(t, fx.store, fx.item.ID)
			e := dispatched.Effects[len(dispatched.Effects)-1]
			if err := fx.ctrl.finishDispatch(context.Background(), dispatched, e); err != nil {
				t.Fatalf("finishDispatch = %v, want the turn left for collection", err)
			}

			item := storeItem(t, fx.store, fx.item.ID)
			last := item.Effects[len(item.Effects)-1]
			if last.Status != "dispatched" {
				t.Fatalf("the lost dispatch left the step %q, want it dispatched for collection: %+v", last.Status, last)
			}
			if last.TurnID != "turn-2" {
				t.Fatalf("the lost dispatch names turn %q, want the session's turn-2", last.TurnID)
			}
			if last.PreTurn == nil {
				t.Fatalf("the lost dispatch recorded no pre-turn facts: %+v", last)
			}
			if item.Decision != nil {
				t.Fatalf("the lost dispatch raised a decision for a person: %+v", item.Decision)
			}
			if factoryHistoryHas(item, "recovery") {
				t.Fatalf("the lost dispatch raised a recovery decision: %+v", item.History)
			}
			if factoryHistoryHas(item, "stall_retry") {
				t.Fatalf("the lost dispatch re-dispatched a turn the session showed it ran: %+v", item.History)
			}
			if !factoryCollectableTurn(last) {
				t.Fatalf("the lost dispatch's step is not collectable: %+v", last)
			}

			// The recovery pass collects it the way a restarted daemon
			// collects a turn that outlived its dispatcher: the item as the
			// journal holds it, which is the version the collection writes
			// over.
			if _, handled := fx.ctrl.collectWorkerEffect(item, last); !handled {
				t.Fatalf("the recovery pass refused to collect the turn the session named: %+v", last)
			}
			collected := storeItem(t, fx.store, fx.item.ID)
			if !factoryHistoryHas(collected, "turn_collecting") {
				t.Fatalf("the collection was not journalled: %+v", collected.History)
			}
		})
	}
}

// TestDispatchLostToChildExitUnprovenStaysUncertain: the same failure, but
// the session's turn state cannot be read, so nothing is proven and the
// effect stays uncertain with the recovery decision it raises today, its text
// unchanged.
func TestDispatchLostToChildExitUnprovenStaysUncertain(t *testing.T) {
	fx, tr := lostDispatchFixture(t, "lost-unproven", "implement")
	tr.setTurnError(&rpcError{Code: -32000, Message: "turn state unavailable"})
	dispatched := storeItem(t, fx.store, fx.item.ID)
	e := dispatched.Effects[len(dispatched.Effects)-1]
	if err := fx.ctrl.finishDispatch(context.Background(), dispatched, e); err != nil {
		t.Fatalf("finishDispatch = %v", err)
	}

	item := storeItem(t, fx.store, fx.item.ID)
	last := item.Effects[len(item.Effects)-1]
	if last.Status != "uncertain" {
		t.Fatalf("the unproven lost dispatch left the step %q, want it uncertain: %+v", last.Status, last)
	}
	if item.Decision == nil || item.Decision.Kind != "recovery" {
		t.Fatalf("the unproven lost dispatch has decision %+v, want the recovery decision", item.Decision)
	}
	// Today's text: the uncertain wrap around the transport's own error.
	want := ErrFactoryUncertain.Error() + ": " + lostPromptFailure().Error()
	if item.Decision.Reason != want {
		t.Fatalf("the recovery decision's reason = %q, want %q", item.Decision.Reason, want)
	}
	if factoryHistoryHas(item, "stall_retry") {
		t.Fatalf("the unproven lost dispatch journalled a stall retry: %+v", item.History)
	}
	if factoryHistoryHas(item, "turn_collecting") {
		t.Fatalf("the unproven lost dispatch journalled a collection: %+v", item.History)
	}
}

// TestFactoryChildExitedClassifiesExitErrors: a broken pipe, a reset
// connection, the bridge's own child-exit and respawn errors classify as a
// child exit, and an unrelated failure — a drain refusal, a provider limit —
// never does.
func TestFactoryChildExitedClassifiesExitErrors(t *testing.T) {
	brokenPipe := &net.OpError{Op: "write", Net: "unix", Err: os.NewSyscallError("write", syscall.EPIPE)}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"child exited", errors.New("bridge: child exited"), true},
		{"respawn", fmt.Errorf("bridge: respawn: %w", errors.New("no such file")), true},
		{"epipe", brokenPipe, true},
		{"econnreset", &net.OpError{Op: "write", Net: "unix", Err: os.NewSyscallError("write", syscall.ECONNRESET)}, true},
		{"wrapped text", fmt.Errorf("session/prompt: %v", errors.New("write unix /state/c/hash.sock: write: broken pipe")), true},
		{"uncertain wrap", fmt.Errorf("%w: %v", ErrFactoryUncertain, brokenPipe), true},
		{"drain refusal", errors.New("the process is draining: new work is refused until the drain is withdrawn"), false},
		{"provider limit", errors.New("turn failed: the provider's rate limit"), false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryChildExited(tc.err); got != tc.want {
				t.Fatalf("factoryChildExited(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
