package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// testContext returns a context that times out quickly so a broken
// child fails the test instead of hanging it.
func testContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// helperEnv marks a re-exec'd test binary as a fake ACP child. See
// TestHelperProcess.
const helperEnv = "GO_WANT_HELPER_PROCESS"

// TestMain sends a re-exec'd helper straight to its fake-child loop.
//
// Child.spawn runs the binary as `marshal acp <args>`, so a helper's argv
// carries "acp" ahead of the -test.run filter. Go's flag parsing stops at that
// first non-flag argument, so the filter never applies and the whole package
// would run inside the helper — recursively, because the tests there start
// helpers of their own. Dispatching here, before m.Run, keeps a helper to the
// single mode it was started for.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		runHelperChild(os.Getenv("HELPER_MODE"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestHelperProcess is not a test: it is the fake ACP child, re-exec'd
// by the real tests via exec.Command(os.Args[0], ...). Behavior is
// selected with HELPER_MODE:
//
//   - "normal": line-oriented echo server. Requests (frames with an
//     "id") get {"jsonrpc":"2.0","id":<id>,"result":<method>} replies;
//     notifications are counted and echoed back once as the
//     "helper/notifyEcho" notification.
//   - "die": replies to the first request, then exits 1.
//   - "notify": emits the "helper/ready" notification immediately, then
//     behaves like "normal".
//   - "stubborn": behaves like "normal" but ignores SIGTERM and outlives
//     the close of its stdin, so only SIGKILL ends it.
func TestHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	runHelperChild(os.Getenv("HELPER_MODE"))
	os.Exit(0)
}

// helperCommand returns the exec.Cmd that re-execs this test binary as
// the fake child in the given mode.
func helperCommand(mode string) (string, []string, []string) {
	env := []string{helperEnv + "=1", "HELPER_MODE=" + mode}
	return os.Args[0], []string{"-test.run=^TestHelperProcess$", "-test.v"}, env
}

func runHelperChild(mode string) {
	// A helper started with --listen is the fake socket-served agent (fast
	// restart, R1): it answers on a unix socket rather than over stdio.
	if addr := helperListenAddr(); addr != "" {
		if dir := scenarioDir(); dir != "" {
			runTurnStatusAgent(addr, dir)
			return
		}
		runHelperListener(addr)
		return
	}
	if mode == "stubborn" {
		// Survive the SIGTERM a recycle sends, so ending this generation takes
		// the escalation to SIGKILL. This must run before the ready line below:
		// TestRecycleEscalatesAStubbornGeneration signals as soon as it reads
		// that line, so a later Ignore would lose the race.
		signal.Ignore(syscall.SIGTERM)
	}
	fmt.Fprintln(os.Stderr, "helper ready")
	// "orphan-pipe" spawns a grandchild that inherits this process's stdout
	// — the bridge's stdout pipe — and keeps it open, records both pids on
	// stderr, then exits 7, leaving that pipe open with no process on the
	// other end of it. It is the zombie case: a supervisor that waits for
	// stdout EOF before Wait never reaps this process.
	if mode == "orphan-pipe" {
		fmt.Fprintf(os.Stderr, "helper pid %d\n", os.Getpid())
		hold := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		// Carry the environment, replacing this helper's own mode so the
		// grandchild takes the holding branch rather than this one.
		env := make([]string, 0, len(os.Environ())+1)
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "HELPER_MODE=") {
				continue
			}
			env = append(env, kv)
		}
		hold.Env = append(env, "HELPER_MODE=hold-pipe")
		hold.Stdout = os.Stdout
		if err := hold.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "helper: start grandchild: %v\n", err)
			os.Exit(3)
		}
		fmt.Fprintf(os.Stderr, "grandchild pid %d\n", hold.Process.Pid)
		os.Exit(7)
	}
	// "hold-pipe" holds this process's stdout open and silent, bounded so a
	// leaked grandchild cannot outlive the test run by long.
	if mode == "hold-pipe" {
		time.Sleep(30 * time.Second)
		return
	}
	if mode == "notify" {
		fmt.Println(`{"jsonrpc":"2.0","method":"helper/ready","params":{"pid":1}}`)
	}
	sc := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	notifyCount := 0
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
			// Inbound notification: count it and (once) echo the tally.
			// A $/cancel_request is reported on stderr so a test can read
			// back the id it named.
			if req.Method == "$/cancel_request" {
				fmt.Fprintf(os.Stderr, "helper saw cancel %s\n", string(req.Params))
			}
			notifyCount++
			if notifyCount == 1 {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "helper/notifyEcho",
					"params":  map[string]any{"count": notifyCount},
				})
			}
			continue
		}
		if len(req.Method) == 0 {
			// A response, i.e. the bridge's answer to a child-initiated
			// request. Report the frame verbatim on stderr so a test can
			// read back the id it carried and, for a cancelled request,
			// its error code.
			fmt.Fprintf(os.Stderr, "helper saw answer %s\n", sc.Bytes())
			continue
		}
		fmt.Fprintf(os.Stderr, "helper saw request %s\n", req.Method)
		// test/big answers with a result of params.bytes "x" characters, in
		// any mode. It exists to drive the bridge's inbound frame cap.
		if req.Method == "test/big" {
			var p struct {
				Bytes int `json:"bytes"`
			}
			_ = json.Unmarshal(req.Params, &p)
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  strings.Repeat("x", p.Bytes),
			})
			continue
		}
		if mode == "registry" || mode == "registry-die" || mode == "registry-merged" || mode == "registry-version" || mode == "registry-nofollow" {
			handleRegistryMode(&req, enc, mode)
			// registry-die kills the process only after session/new, so
			// the post-restart session/resume survives on generation 2.
			if mode == "registry-die" && req.Method == "session/new" {
				os.Exit(1)
			}
			continue
		}
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  req.Method,
		}
		_ = enc.Encode(resp)
		if mode == "die" {
			os.Exit(1)
		}
	}
	// "stubborn" outlives the close of its stdin and keeps its stdout open,
	// so only SIGKILL ends this generation.
	if mode == "stubborn" {
		for {
			time.Sleep(time.Hour)
		}
	}
}

// askRequestSeq numbers the child-initiated requests the helper emits.
// Each ask carries its own id: the bridge ends an in-flight child request
// when the child reuses an id (Child.readLoop supersedes the prior one),
// so a second ask under the same id would cancel the first, and a test
// waiting for both to be pending would wait on an entry the cancelled
// handler removes. The first id stays 9000, which
// TestACancelledQuestionStopsBeingPending cancels by number.
var askRequestSeq atomic.Int64

// askRequestID returns the id for the next child-initiated request.
func askRequestID() int {
	return 9000 + int(askRequestSeq.Add(1)) - 1
}

// handleRegistryMode backs the registry tests: session/new returns a
// sessionId, everything else returns an empty object. The trigger
// methods test/ask_permission and test/ask_question make the helper
// issue a child-initiated request and report the bridge's response on
// stderr, where tests can observe it via StderrLog.
// test/ask_permission_string issues the same permission request under a
// string id, and test/cancel_request cancels it with $/cancel_request —
// the pair that exercises the bridge's request cancellation.
//
// session/follow answers the empty object a follower's agent returns and
// records the call on stderr; the "registry-nofollow" mode answers
// method-not-found instead, standing for an agent older than the method
// (P5 4c). test/followed_run emits the followed_run update a follower
// sends, with the state, run id, outcome and error it is given.
func handleRegistryMode(req *struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}, enc *json.Encoder, mode string) {
	switch req.Method {
	case "initialize":
		// The handshake reports the agent's own version so the bridge can
		// detect skew on derived/custom images. The version is injected via
		// HELPER_VERSION; default to "dev" so a missing env var still
		// produces a well-formed response.
		version := os.Getenv("HELPER_VERSION")
		if version == "" {
			version = "dev"
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"protocolVersion": 1,
				"agentInfo":       map[string]any{"name": "marshal", "title": "Marshal", "version": version},
			},
		})
	case "session/new":
		result := map[string]any{"sessionId": "s-1"}
		if strings.Contains(string(req.Params), `"isolation"`) {
			result["workspace"] = map[string]any{
				"activeRoot": "/tmp/wt", "branch": "marshal/fix", "baseSha": "abc", "targetBranch": "main",
			}
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
	case "session/diff":
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID,
			"result": map[string]any{"files": []map[string]any{{"path": "a.go", "added": 2, "removed": 0}}}})
	case "session/merge":
		if mode == "registry-merged" {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"merged": true, "branch": "f", "target": "main"}})
			return
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID,
			"result": map[string]any{"merged": false, "branch": "f", "target": "main", "reason": "dirty"}})
	case "session/discard":
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
	case "session/worktree_prune":
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID,
			"result": map[string]any{"pruned": []string{}, "unknown": []string{"/home/u/a/.marshal/worktrees/orphan"}}})
	case "test/emit_update":
		// Reply, then emit one session/update notification so the event
		// log wiring can be observed end to end.
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "s-1",
				"update":    map[string]any{"kind": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "hi"}},
			},
		})
	case "session/prompt":
		// ACP's session/prompt blocks until the turn completes. Hold the
		// response briefly so tests can observe the bridge's busy state
		// mid-turn before the (empty) turn result goes back.
		time.Sleep(200 * time.Millisecond)
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{"stopReason": "end_turn"},
		})
	case "session/follow":
		// A follower's request: the empty object an agent with the method
		// returns, recorded on stderr where a test can count it. The
		// registry-nofollow mode is an older agent, whose method is absent.
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if mode == "registry-nofollow" {
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
			return
		}
		fmt.Fprintf(os.Stderr, "helper followed %s\n", p.SessionID)
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
	case "test/followed_run":
		// Reply, then emit the followed_run update a follower sends for a run
		// on another connection, so the registry's observation of it can be
		// driven from a test (P5 4c).
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
		var p struct {
			SessionID string `json:"sessionId"`
			State     string `json:"state"`
			RunID     string `json:"runId"`
			RunKind   string `json:"runKind"`
			Outcome   string `json:"outcome"`
			Error     string `json:"error"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.SessionID == "" {
			p.SessionID = "s-1"
		}
		update := map[string]any{"kind": "followed_run", "state": p.State, "runId": p.RunID}
		if p.RunKind != "" {
			update["runKind"] = p.RunKind
		}
		if p.Outcome != "" {
			update["outcome"] = p.Outcome
		}
		if p.Error != "" {
			update["error"] = p.Error
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params":  map[string]any{"sessionId": p.SessionID, "update": update},
		})
	case "test/ask_permission", "test/ask_question":
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
		method := "session/request_permission"
		params := map[string]any{"sessionId": "s-1", "toolCallId": "tc-1", "toolName": "shell.run"}
		if req.Method == "test/ask_question" {
			method = "session/request_question"
			params = map[string]any{
				"sessionId":  "s-1",
				"questionId": "q-1",
				"questions":  []map[string]any{{"question": "proceed?"}},
			}
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      askRequestID(),
			"method":  method,
			"params":  params,
		})
	case "test/ask_permission_string":
		// The same permission request as test/ask_permission, but under a
		// string id, so the bridge must key and answer it as raw JSON.
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      "marshal-out-1",
			"method":  "session/request_permission",
			"params":  map[string]any{"sessionId": "s-1", "toolCallId": "tc-1", "toolName": "shell.run"},
		})
	case "test/hang":
		// Never answers: the bridge's Request stays pending until its
		// context ends and the bridge sends $/cancel_request.
	case "test/cancel_request":
		// $/cancel_request for the string-id request above. A trigger may
		// name another id with params.id, so a test can cancel a request
		// the helper issued under an integer id.
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
		var target json.RawMessage = json.RawMessage(`"marshal-out-1"`)
		var p struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(req.Params, &p); err == nil && len(p.ID) > 0 {
			target = p.ID
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "$/cancel_request",
			"params":  map[string]any{"id": target},
		})
	default:
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  map[string]any{},
		})
	}
}

// waitFor polls cond every 10 ms until it is true or the timeout
// elapses, failing the test in the latter case.
func waitFor(t *testing.T, d time.Duration, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", msg)
}

func newTestChild(t *testing.T, mode string) *Child {
	t.Helper()
	bin, args, env := helperCommand(mode)
	return &Child{
		MarshalBin: bin,
		Args:       args,
		Env:        env,
	}
}

func TestChildStartStop(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	ctx, cancel := testContext(t)
	defer cancel()
	res, err := c.Request(ctx, "session/new", map[string]string{"cwd": "/tmp"})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	var got string
	if err := json.Unmarshal(res, &got); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if got != "session/new" {
		t.Fatalf("result = %q, want %q", got, "session/new")
	}

	c.Stop()
	c.Stop() // idempotent: second call must not panic or block
}

func TestChildStopWithoutStart(t *testing.T) {
	c := &Child{}
	c.Stop() // must not panic
}

func TestChildRequestErrorWhenStopped(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "session/new", nil); err == nil {
		t.Fatal("Request after Stop: expected error, got nil")
	}
}

func TestChildNotificationRouting(t *testing.T) {
	type note struct {
		method string
		params json.RawMessage
	}
	var mu sync.Mutex
	var notes []note

	c := newTestChild(t, "notify")
	c.OnNotification = func(method string, params json.RawMessage) {
		mu.Lock()
		notes = append(notes, note{method: method, params: params})
		mu.Unlock()
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// The "notify" helper emits helper/ready on startup.
	waitFor(t, 5*time.Second, "startup notification", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(notes) >= 1
	})

	// Round-trip one notification through the child; it echoes a
	// helper/notifyEcho notification back.
	if err := c.Notify("session/cancel", map[string]string{"sessionId": "s1"}); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	waitFor(t, 5*time.Second, "notify echo", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(notes) >= 2
	})

	mu.Lock()
	defer mu.Unlock()
	if notes[0].method != "helper/ready" {
		t.Fatalf("first notification method = %q, want helper/ready", notes[0].method)
	}
	if notes[1].method != "helper/notifyEcho" {
		t.Fatalf("second notification method = %q, want helper/notifyEcho", notes[1].method)
	}
	var params struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(notes[1].params, &params); err != nil {
		t.Fatalf("unmarshal echo params: %v", err)
	}
	if params.Count != 1 {
		t.Fatalf("echo count = %d, want 1", params.Count)
	}
}

func TestChildRestartOnExit(t *testing.T) {
	restarts := make(chan struct{}, 4)
	c := newTestChild(t, "die")
	c.OnRestart = func() {
		restarts <- struct{}{}
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// The "die" helper replies once, then exits 1 — that reply proves
	// the first generation was up before it died.
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "session/new", nil); err != nil {
		t.Fatalf("first Request: %v", err)
	}

	// The supervisor must respawn the child and invoke OnRestart.
	select {
	case <-restarts:
	case <-time.After(5 * time.Second):
		t.Fatal("OnRestart was not invoked after unexpected exit")
	}

	// The respawned generation answers requests again.
	waitFor(t, 5*time.Second, "respawned child to answer", func() bool {
		rctx, rcancel := testContext(t)
		defer rcancel()
		_, err := c.Request(rctx, "ping", nil)
		return err == nil
	})
}

// TestChildReadsFramesAboveOneMiB covers the case the frame cap exists for:
// a long session's session/stack result or first stack_patch runs past 2 MiB,
// well over the 1 MiB the scanner used to allow.
func TestChildReadsFramesAboveOneMiB(t *testing.T) {
	const size = 3 << 20
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	res, err := c.Request(ctx, "test/big", map[string]int{"bytes": size})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	var got string
	if err := json.Unmarshal(res, &got); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if len(got) != size {
		t.Fatalf("result length = %d, want %d", len(got), size)
	}
	if got != strings.Repeat("x", size) {
		t.Fatal("result is not the child's payload")
	}
}

// TestChildOversizedFrameFailsTheChild covers the other side of the cap: a
// frame larger than maxFrameBytes must fail the request waiting on it rather
// than wedge the connection, and the supervisor must respawn the child.
func TestChildOversizedFrameFailsTheChild(t *testing.T) {
	prev := maxFrameBytes
	maxFrameBytes = 1 << 20
	defer func() { maxFrameBytes = prev }()

	restarts := make(chan struct{}, 4)
	c := newTestChild(t, "normal")
	c.OnRestart = func() {
		restarts <- struct{}{}
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	_, err := c.Request(ctx, "test/big", map[string]int{"bytes": 2 << 20})
	if err == nil {
		t.Fatal("Request of an oversized frame succeeded, want an error")
	}
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("Request error = %v, want it to wrap bufio.ErrTooLong", err)
	}
	if !strings.HasPrefix(err.Error(), "bridge: read child output: ") {
		t.Fatalf("Request error = %q, want the read-failure prefix", err)
	}

	// The dead generation is reaped and a replacement spawned, as on any
	// other unexpected exit.
	select {
	case <-restarts:
	case <-time.After(5 * time.Second):
		t.Fatal("OnRestart was not invoked after the oversized frame")
	}

	waitFor(t, 5*time.Second, "respawned child to answer", func() bool {
		rctx, rcancel := testContext(t)
		defer rcancel()
		_, err := c.Request(rctx, "ping", nil)
		return err == nil
	})
}

// TestWriteFrameRefusesOversize pins design D4: a frame over maxFrameBytes
// is refused before anything is written, and the child keeps answering.
func TestWriteFrameRefusesOversize(t *testing.T) {
	prev := maxFrameBytes
	maxFrameBytes = 1 << 20
	defer func() { maxFrameBytes = prev }()

	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	_, err := c.Request(ctx, "session/new", map[string]any{"cwd": "/tmp", "pad": strings.Repeat("x", 2<<20)})
	if !errors.Is(err, errFrameTooLarge) {
		t.Fatalf("Request error = %v, want errFrameTooLarge", err)
	}
	if !strings.Contains(err.Error(), "limit is 1048576") {
		t.Fatalf("Request error = %q, want it to name the limit", err)
	}
	// The refused frame was never written, so the child is still usable.
	if _, err := c.Request(ctx, "ping", nil); err != nil {
		t.Fatalf("the child was unusable after a refused frame: %v", err)
	}
}

func TestChildConcurrentRequests(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			method := fmt.Sprintf("method/%d", i)
			ctx, cancel := testContext(t)
			defer cancel()
			res, err := c.Request(ctx, method, map[string]int{"n": i})
			if err != nil {
				errs <- fmt.Errorf("worker %d: %w", i, err)
				return
			}
			var got string
			if err := json.Unmarshal(res, &got); err != nil {
				errs <- fmt.Errorf("worker %d: unmarshal: %w", i, err)
				return
			}
			if got != method {
				errs <- fmt.Errorf("worker %d: result = %q, want %q", i, got, method)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestChildSerializedConcurrentWrites(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// Interleave Notify and Request from many goroutines. If stdin
	// writes were not serialized, frames would interleave mid-line and
	// the child's scanner would fail to parse them, hanging requests.
	const workers = 16
	const rounds = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range rounds {
				if err := c.Notify("session/update", map[string]int{"i": i, "j": j}); err != nil {
					errs <- fmt.Errorf("worker %d notify: %w", i, err)
					return
				}
				ctx, cancel := testContext(t)
				_, err := c.Request(ctx, "session/prompt", map[string]int{"i": i, "j": j})
				cancel()
				if err != nil {
					errs <- fmt.Errorf("worker %d request: %w", i, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestChildStderrCapture(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// Drive one request so the child writes to its stderr log.
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "session/new", nil); err != nil {
		t.Fatalf("Request: %v", err)
	}

	waitFor(t, 5*time.Second, "stderr capture", func() bool {
		return strings.Contains(c.StderrLog(), "helper saw request")
	})
	if !strings.Contains(c.StderrLog(), "helper ready") {
		t.Fatalf("StderrLog() missing startup line; got:\n%s", c.StderrLog())
	}
}

// TestChildStopDuringRestartReturns covers the race where Stop runs while
// supervise is respawning. Stop used to capture one generation's cmd and
// stdin, so it signalled a process that had already exited while the
// replacement kept running; supervise stayed blocked in Wait on the new
// generation and Stop's wait on done never returned.
func TestChildStopDuringRestartReturns(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out a widened respawn window")
	}
	// Widen the respawn window so the timing below is deterministic.
	prev := restartBackoff
	restartBackoff = 2 * time.Second
	defer func() { restartBackoff = prev }()

	c := newTestChild(t, "die")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The reply proves generation 1 was up. The "die" helper exits right
	// after it, so a respawn is in flight by the time Stop runs — and the
	// replacement only ever blocks reading stdin, so nothing else stops it.
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "session/new", nil); err != nil {
		t.Fatalf("first Request: %v", err)
	}

	// Land Stop inside the respawn window. Calling it immediately would
	// usually beat supervise to its stopping check, which exits cleanly and
	// never exercises the race; the bug needs Stop to arrive after that
	// check but before the replacement is signalled.
	time.Sleep(restartBackoff / 2)

	stopped := make(chan struct{})
	go func() {
		c.Stop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		t.Fatal("Stop did not return: it is waiting on a generation it never signalled")
	}
}

// restartCounter counts OnRestart calls for the recycle tests.
type restartCounter struct {
	mu sync.Mutex
	n  int
}

func (r *restartCounter) count() { r.mu.Lock(); r.n++; r.mu.Unlock() }

func (r *restartCounter) get() int { r.mu.Lock(); defer r.mu.Unlock(); return r.n }

// TestRecycleRespawnsAndKeepsSupervising: a recycle ends only the current
// generation. Supervision respawns it, OnRestart runs, the replacement serves
// requests, and a later Stop still ends the Child.
func TestRecycleRespawnsAndKeepsSupervising(t *testing.T) {
	var restarts restartCounter
	c := newTestChild(t, "normal")
	c.OnRestart = restarts.count
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// Generation 1 is up and answering before it is recycled.
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "session/new", nil); err != nil {
		t.Fatalf("request on generation 1: %v", err)
	}

	if err := c.Recycle(); err != nil {
		t.Fatalf("Recycle: %v", err)
	}

	waitFor(t, 5*time.Second, "a replacement generation", func() bool {
		return c.Generation() >= 2
	})
	// OnRestart runs after the replacement has spawned and the generation is
	// already bumped, so wait for it rather than asserting straight away.
	waitFor(t, 5*time.Second, "OnRestart to run once", func() bool {
		return restarts.get() == 1
	})

	waitFor(t, 5*time.Second, "the replacement to answer", func() bool {
		rctx, rcancel := testContext(t)
		defer rcancel()
		_, err := c.Request(rctx, "ping", nil)
		return err == nil
	})

	// Supervision is intact: Stop still ends the Child.
	stopped := make(chan struct{})
	go func() {
		c.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop did not end the Child after a recycle")
	}
}

// TestRecycleEscalatesAStubbornGeneration: a generation that ignores SIGTERM
// and the stdin close is killed once stopGrace passes, and the kill reaches
// only that generation — the replacement still answers.
func TestRecycleEscalatesAStubbornGeneration(t *testing.T) {
	prev := stopGrace
	stopGrace = 200 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })

	var restarts restartCounter
	c := newTestChild(t, "stubborn")
	c.OnRestart = restarts.count
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	// Generation 1 prints its startup line before it starts reading stdin.
	waitFor(t, 5*time.Second, "generation 1 to start", func() bool {
		return strings.Contains(c.StderrLog(), "helper ready")
	})

	start := time.Now()
	done := make(chan error, 1)
	go func() { done <- c.Recycle() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Recycle: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Recycle did not return: the stubborn generation was never killed")
	}
	if elapsed := time.Since(start); elapsed < stopGrace {
		t.Fatalf("Recycle returned after %v, before the %v grace period: the generation did not survive the signal", elapsed, stopGrace)
	}

	waitFor(t, 5*time.Second, "a replacement generation", func() bool {
		return c.Generation() >= 2
	})
	waitFor(t, 5*time.Second, "OnRestart to run once", func() bool {
		return restarts.get() == 1
	})

	// The replacement was not caught by the escalation, so it still serves.
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "ping", nil); err != nil {
		t.Fatalf("request on the replacement generation: %v", err)
	}
}

// TestRecycleRefusesAStoppedChild: there is no generation to recycle before
// Start or after Stop, and both are errors.
func TestRecycleRefusesAStoppedChild(t *testing.T) {
	c := newTestChild(t, "normal")
	if err := c.Recycle(); err == nil {
		t.Fatal("Recycle before Start: expected an error, got nil")
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	c.Stop()
	if err := c.Recycle(); err == nil {
		t.Fatal("Recycle after Stop: expected an error, got nil")
	}
}

// blockingWaitTransport never returns from Wait, like `docker wait` on a
// container that is still running after a detach.
type blockingWaitTransport struct {
	mu       sync.Mutex
	opens    int
	detached int
	release  chan struct{}
}

func (b *blockingWaitTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	b.mu.Lock()
	b.opens++
	b.mu.Unlock()
	_, stdinW := io.Pipe()
	stdoutR, _ := io.Pipe()
	return stdinW, stdoutR, io.NopCloser(strings.NewReader("")), nil
}

func (b *blockingWaitTransport) Wait() error {
	<-b.release // never closed by the test: Wait must not gate Detach
	return nil
}

func (b *blockingWaitTransport) Signal(sig os.Signal) error { return nil }
func (b *blockingWaitTransport) Kill() error                { return nil }

func (b *blockingWaitTransport) Detach() error {
	b.mu.Lock()
	b.detached++
	b.mu.Unlock()
	return nil
}

func TestChildDetachReturnsWhileTheAgentIsStillRunning(t *testing.T) {
	tr := &blockingWaitTransport{release: make(chan struct{})}
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	done := make(chan struct{})
	go func() { c.Detach(); close(done) }()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		// Stop ends with <-c.done, which supervise closes only after
		// Wait returns. Detach must not, or Fleet.Close deadlocks and
		// the bridge never exits.
		t.Fatal("Detach blocked on a transport whose Wait never returns")
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.detached != 1 {
		t.Fatalf("transport detached %d times, want 1", tr.detached)
	}
}

func TestChildDetachDoesNotRespawn(t *testing.T) {
	tr := &blockingWaitTransport{release: make(chan struct{})}
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	c.Detach()

	// Let supervise observe the release and take its branch.
	close(tr.release)
	time.Sleep(50 * time.Millisecond)

	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.opens != 1 {
		t.Fatalf("transport opened %d times, want 1 — Detach respawned the agent", tr.opens)
	}
}

// TestAChildRequestWithAStringIDIsHandled: a child request's id may be any
// JSON, not only an integer. The handler runs and the answer carries the
// string id back exactly as the child sent it.
func TestAChildRequestWithAStringIDIsHandled(t *testing.T) {
	c := newTestChild(t, "registry")
	handled := make(chan string, 1)
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		handled <- method
		return map[string]any{"approved": true}, nil
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "test/ask_permission_string", nil); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	select {
	case method := <-handled:
		if method != "session/request_permission" {
			t.Fatalf("handler ran for %q, want session/request_permission", method)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the child's string-id request was never handled")
	}
	waitFor(t, 2*time.Second, "the answer to carry the string id", func() bool {
		return strings.Contains(c.StderrLog(), `"id":"marshal-out-1"`)
	})
}

// TestAChildsCancelEndsItsRequest: $/cancel_request ends the request it
// names, and the answer for that id is JSON-RPC -32800.
func TestAChildsCancelEndsItsRequest(t *testing.T) {
	c := newTestChild(t, "registry")
	started := make(chan struct{})
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, errRequestCancelled
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := c.Request(ctx, "test/ask_permission_string", nil); err != nil {
		t.Fatalf("request trigger: %v", err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler never started")
	}
	// The request is registered before its handler runs, so this cancel
	// always finds it.
	if _, err := c.Request(ctx, "test/cancel_request", nil); err != nil {
		t.Fatalf("cancel trigger: %v", err)
	}
	waitFor(t, 3*time.Second, "a -32800 answer for the cancelled id", func() bool {
		log := c.StderrLog()
		return strings.Contains(log, `"id":"marshal-out-1"`) &&
			strings.Contains(log, `"code":-32800`) &&
			strings.Contains(log, `"message":"request cancelled"`)
	})
}

// TestARequestCancelledBeforeItsAnswerTellsTheChild: when a caller's context
// ends before the child answers, the bridge sends $/cancel_request naming the
// request's numeric id so the child ends the work instead of running on.
func TestARequestCancelledBeforeItsAnswerTellsTheChild(t *testing.T) {
	c := newTestChild(t, "registry")
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.Request(ctx, "test/hang", nil)
		done <- err
	}()
	waitFor(t, 3*time.Second, "the hanging request to reach the child", func() bool {
		return strings.Contains(c.StderrLog(), "helper saw request test/hang")
	})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Request = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled request did not return")
	}
	waitFor(t, 3*time.Second, "a $/cancel_request naming the request's id", func() bool {
		return strings.Contains(c.StderrLog(), `helper saw cancel {"id":0}`)
	})
}

// TestACancelForNoRequestIsIgnored: a cancel for an id nothing registered
// changes nothing and is never passed on as a notification.
func TestACancelForNoRequestIsIgnored(t *testing.T) {
	c := newTestChild(t, "registry")
	requests := make(chan string, 4)
	c.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		requests <- method
		return map[string]any{}, nil
	}
	notes := make(chan string, 8)
	c.OnNotification = func(method string, params json.RawMessage) {
		notes <- method
	}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Stop()

	ctx, cancel := testContext(t)
	defer cancel()
	// No request has registered "marshal-out-1".
	if _, err := c.Request(ctx, "test/cancel_request", nil); err != nil {
		t.Fatalf("cancel trigger: %v", err)
	}
	// A notification emitted afterwards proves the read loop has moved
	// past the cancel, so the check below is not a race.
	if _, err := c.Request(ctx, "test/emit_update", nil); err != nil {
		t.Fatalf("notification trigger: %v", err)
	}
	select {
	case method := <-notes:
		if method != "session/update" {
			t.Fatalf("the cancel reached OnNotification as %q", method)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the later notification never arrived")
	}
	select {
	case method := <-notes:
		t.Fatalf("unexpected extra notification %q", method)
	case <-time.After(200 * time.Millisecond):
	}
	select {
	case method := <-requests:
		t.Fatalf("the cancel was handled as a request %q", method)
	default:
	}
	c.inboundMu.Lock()
	inbound := len(c.inbound)
	c.inboundMu.Unlock()
	if inbound != 0 {
		t.Fatalf("inbound holds %d entries after a cancel for no request", inbound)
	}
}

// shrinkReapGrace narrows the bound supervise gives a generation's stdout to
// reach EOF, so the tests below do not wait the production grace out.
func shrinkReapGrace(t *testing.T, d time.Duration) {
	t.Helper()
	old := reapGrace
	reapGrace = d
	t.Cleanup(func() { reapGrace = old })
}

// stopAfterStart marks the Child as stopping, as Stop's own first step does,
// so the supervisor ends after the generation under test is reaped instead of
// respawning it. Tests that end supervision this way assert on c.done.
func stopAfterStart(t *testing.T, c *Child) {
	t.Helper()
	c.mu.Lock()
	c.stopping = true
	c.mu.Unlock()
}

// observedOutput records whether the reader of a generation's stdout ever saw
// EOF, so a test can prove the generation ended without it.
type observedOutput struct {
	io.ReadCloser
	mu  sync.Mutex
	eof bool
}

func (o *observedOutput) Read(p []byte) (int, error) {
	n, err := o.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		o.mu.Lock()
		o.eof = true
		o.mu.Unlock()
	}
	return n, err
}

func (o *observedOutput) reachedEOF() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.eof
}

// reapingTransport runs the local process transport and records the result of
// every Wait, which is the supervisor's only reap, plus the last generation's
// stdout.
type reapingTransport struct {
	*processTransport

	mu      sync.Mutex
	output  *observedOutput
	grandpa chan error // one result per Wait, buffered by the test
}

func (r *reapingTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	stdin, stdout, stderr, err := r.processTransport.Open()
	if err != nil {
		return stdin, stdout, stderr, err
	}
	o := &observedOutput{ReadCloser: stdout}
	r.mu.Lock()
	r.output = o
	r.mu.Unlock()
	return stdin, o, stderr, nil
}

func (r *reapingTransport) Wait() error {
	err := r.processTransport.Wait()
	r.pending() <- err
	return err
}

func (r *reapingTransport) pending() chan error { return r.grandpa }

func (r *reapingTransport) stdout() *observedOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.output
}

// stderrPID reads back the pid a helper mode printed on stderr as
// "<label> pid <n>", waiting for the line to arrive.
func stderrPID(t *testing.T, c *Child, label string) int {
	t.Helper()
	pid := 0
	waitFor(t, 5*time.Second, label+" pid on the child's stderr", func() bool {
		for _, line := range strings.Split(c.StderrLog(), "\n") {
			rest, ok := strings.CutPrefix(line, label+" pid ")
			if !ok {
				continue
			}
			if n, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil && n > 0 {
				pid = n
				return true
			}
		}
		return false
	})
	return pid
}

// TestChildReapsWhenStdoutOutlivesTheProcess is the regression test for the
// zombie leak. The helper spawns a grandchild that inherits its stdout — the
// bridge's stdout pipe — and then exits 7. The pipe therefore never reaches
// EOF, and a supervisor that waits for EOF before Wait never reaps the
// helper: it stays <defunct> for the daemon's whole lifetime, and a re-exec,
// which keeps the process id, inherits it with no *Child left that could reap
// it.
//
// The assertions are the invariant, in order: the reap returned the child's
// own exit status, it did so with the output still open, and the pid is no
// longer an unreaped child of this process.
func TestChildReapsWhenStdoutOutlivesTheProcess(t *testing.T) {
	shrinkReapGrace(t, 150*time.Millisecond)

	bin, args, env := helperCommand("orphan-pipe")
	tr := &reapingTransport{
		processTransport: newProcessTransport(bin, "", args, env),
		grandpa:          make(chan error, 4),
	}
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopAfterStart(t, c)

	helperPID := stderrPID(t, c, "helper")
	grandchildPID := stderrPID(t, c, "grandchild")
	t.Cleanup(func() { _ = syscall.Kill(grandchildPID, syscall.SIGKILL) })

	// The helper exits on its own with code 7, so the reap is what unblocks.
	var reapErr error
	select {
	case reapErr = <-tr.grandpa:
	case <-time.After(10 * time.Second):
		t.Fatalf("the child was never reaped: its stdout is still open (grandchild pid %d) "+
			"and supervise is waiting for EOF before Wait", grandchildPID)
	}
	var exitErr *exec.ExitError
	if !errors.As(reapErr, &exitErr) {
		t.Fatalf("the reap returned %v, want the child's exit status", reapErr)
	}
	if code := exitErr.ExitCode(); code != 7 {
		t.Fatalf("the reaped child exited %d, want 7", code)
	}
	// The control that makes the reap meaningful: the stdout this child's
	// grandchild holds is still open, so no EOF could have released it.
	if out := tr.stdout(); out == nil || out.reachedEOF() {
		t.Fatalf("stdout reached EOF, so the reap did not outlive an open pipe")
	}
	if err := syscall.Kill(grandchildPID, 0); err != nil {
		t.Fatalf("grandchild pid %d is already gone (%v): its stdout could not have held the pipe", grandchildPID, err)
	}
	// Reaped, not <defunct>: a pid this process already waited for is no
	// longer one of its children. A zombie would be returned here instead.
	var ws syscall.WaitStatus
	if pid, err := syscall.Wait4(helperPID, &ws, syscall.WNOHANG, nil); errors.Is(err, syscall.ECHILD) == false {
		t.Fatalf("Wait4(%d) = (%d, %v), want ECHILD: the child was left unreaped", helperPID, pid, err)
	}
	// Supervision finished the generation rather than parking on the pipe,
	// which is what makes Stop and a re-exec able to move on.
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("supervision did not end after reaping a child whose stdout outlived it")
	}
}

// noEOFTransport is an agentTransport whose stdout never closes on its own
// and whose Wait stands in for a reap. It pins the ordering invariant without
// a real process: the reap must happen even though the stream never reaches
// EOF, and the generation must still not be over until the stream does close.
type noEOFTransport struct {
	mu     sync.Mutex
	stdout *io.PipeWriter
	reaps  chan error
}

func newNoEOFTransport() *noEOFTransport {
	return &noEOFTransport{reaps: make(chan error, 4)}
}

func (s *noEOFTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	r, w := io.Pipe()
	s.mu.Lock()
	s.stdout = w
	s.mu.Unlock()
	return nopWriteCloser{io.Discard}, r, io.NopCloser(strings.NewReader("")), nil
}

func (s *noEOFTransport) Wait() error {
	s.reaps <- nil
	return nil
}

func (s *noEOFTransport) Signal(os.Signal) error { return nil }

func (s *noEOFTransport) Kill() error {
	s.closeStdout()
	return nil
}

func (s *noEOFTransport) Detach() error { return nil }

func (s *noEOFTransport) closeStdout() {
	s.mu.Lock()
	w := s.stdout
	s.mu.Unlock()
	if w != nil {
		_ = w.Close()
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// TestChildReapsWhenTheOutputStreamNeverCloses pins the reap's ordering
// invariant against a transport whose stdout never closes: the supervisor
// must reach Wait on the grace bound, and must still treat the generation as
// live until its output ends.
func TestChildReapsWhenTheOutputStreamNeverCloses(t *testing.T) {
	shrinkReapGrace(t, 80*time.Millisecond)

	tr := newNoEOFTransport()
	c := &Child{Transport: tr}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	stopAfterStart(t, c)
	t.Cleanup(tr.closeStdout)

	select {
	case <-tr.reaps:
	case <-time.After(5 * time.Second):
		t.Fatal("the supervisor never reaped a generation whose stdout stays open")
	}
	// The supervisor is past the reap and joining the reader; the generation
	// is not over until its output closes, so done must still be open.
	select {
	case <-c.done:
		t.Fatal("supervision ended before the generation's output closed")
	default:
	}
	tr.closeStdout()
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatal("supervision did not end once the generation's output closed")
	}
}
