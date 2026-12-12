package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/daemon"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/registry"
)

// This file is Studio attach 2's proof: a build-time enrollment that failed in
// a way waiting could fix is retried off the session's start, a decision is not,
// and a session that runs no daemon stays silent. Every fixture is a unix socket
// in a temporary home, so daemon.PathsFor(home) is the fixture and nothing here
// reaches the developer's daemon or the network.

// studioAttachFixture is a daemon-shaped endpoint: the enrollment route a daemon
// serves on its socket, and the MCP route the built-in client handshakes with.
type studioAttachFixture struct {
	t      *testing.T
	home   string
	socket string
	server *http.Server
	l      *studioAttachListener

	mu          sync.Mutex
	mode        string
	enrollCalls int
	attaches    int
	tokens      map[string]bool
}

// The fixture's enrollment dispositions.
const (
	// studioFixtureConnected mints a credential and answers connected.
	studioFixtureConnected = "connected"
	// studioFixtureTokenless answers connected with no credential: the shape
	// runtime.go downgrades to unavailable.
	studioFixtureTokenless = "tokenless"
	// studioFixtureUnsupported serves no enrollment route at all.
	studioFixtureUnsupported = "unsupported"
	// studioFixtureAmbiguous offers two candidate projects.
	studioFixtureAmbiguous = "ambiguous"
)

// studioAttachTool is the one tool the fixture advertises.
const studioAttachTool = "list_items"

// newStudioAttachFixture returns a fixture whose home is a short temporary
// directory (a unix socket path is length-bounded). Nothing is listening until
// serve is called.
func newStudioAttachFixture(t *testing.T, mode string) *studioAttachFixture {
	t.Helper()
	base, err := os.MkdirTemp("", "sa")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("home dir: %v", err)
	}
	return &studioAttachFixture{t: t, home: home, mode: mode, tokens: map[string]bool{}}
}

// serve starts the fixture on its daemon socket, closing the first refusals
// connections without answering a byte — a daemon that is not listening yet.
func (f *studioAttachFixture) serve(refusals int) {
	f.t.Helper()
	f.socket = daemon.PathsFor(f.home).Socket
	if err := os.MkdirAll(filepath.Dir(f.socket), 0o755); err != nil {
		f.t.Fatalf("socket dir: %v", err)
	}
	inner, err := net.Listen("unix", f.socket)
	if err != nil {
		f.t.Fatalf("listen on %s: %v", f.socket, err)
	}
	f.l = &studioAttachListener{Listener: inner, refusals: refusals}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/marshal/enroll", f.enroll)
	mux.HandleFunc("/mcp", f.handleMCP)
	f.server = &http.Server{Handler: mux}
	go func() { _ = f.server.Serve(f.l) }()
	f.t.Cleanup(func() { _ = f.server.Close() })
}

// counters reports how many connections the socket accepted and how many of
// them were refused unanswered.
func (f *studioAttachFixture) counters() (accepted, refused int) {
	f.l.mu.Lock()
	defer f.l.mu.Unlock()
	return f.l.accepted, f.l.refused
}

// enrollmentCount is how many enrollment requests actually reached the daemon.
func (f *studioAttachFixture) enrollmentCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enrollCalls
}

// attachCount is how many built-in clients completed a handshake.
func (f *studioAttachFixture) attachCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attaches
}

// enroll is the daemon's enrollment route.
func (f *studioAttachFixture) enroll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectRoot string `json:"projectRoot"`
		SessionID   string `json:"sessionId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	f.mu.Lock()
	f.enrollCalls++
	mode := f.mode
	token := ""
	if mode == studioFixtureConnected {
		token = "studio-credential-" + req.SessionID
		f.tokens[token] = true
	}
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case studioFixtureUnsupported:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"this daemon serves no enrollment"}`)
		return
	case studioFixtureAmbiguous:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state":      daemon.MarshalStateAmbiguous,
			"candidates": []string{"/one", "/two"},
		})
		return
	case studioFixtureTokenless:
		// A "connected" answer carrying no credential: the daemon answered, so
		// this is a protocol mismatch and not a race.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"state":     daemon.MarshalStateConnected,
			"sessionId": req.SessionID,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"state":      daemon.MarshalStateConnected,
		"generation": "4242:1700000000000",
		"projectId":  "proj-attach",
		"sessionId":  req.SessionID,
		"token":      token,
		"expiresAt":  time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})
}

// handleMCP is the Streamable-HTTP MCP endpoint, as a bridge serves it.
func (f *studioAttachFixture) handleMCP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read", http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "decode", http.StatusBadRequest)
		return
	}
	switch req.Method {
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
		return
	case "initialize":
		f.mu.Lock()
		f.attaches++
		f.mu.Unlock()
		f.writeResult(w, req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "studio-attach-fixture", "version": "1"},
		})
	case "tools/list":
		f.writeResult(w, req.ID, map[string]any{"tools": []map[string]any{{
			"name":        studioAttachTool,
			"description": "List the project's factory items.",
			"inputSchema": map[string]any{"type": "object"},
		}}})
	default:
		f.writeError(w, req.ID, -32601, "method not found: "+req.Method)
	}
}

func (f *studioAttachFixture) writeResult(w http.ResponseWriter, id json.RawMessage, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  result,
	})
}

func (f *studioAttachFixture) writeError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"error":   map[string]any{"code": code, "message": message},
	})
}

// studioAttachListener refuses the first N connections unanswered, which is a
// daemon whose socket exists but is not serving yet.
type studioAttachListener struct {
	net.Listener

	mu       sync.Mutex
	refusals int
	accepted int
	refused  int
}

func (l *studioAttachListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		l.mu.Lock()
		l.accepted++
		refuse := l.refusals > 0
		if refuse {
			l.refusals--
			l.refused++
		}
		l.mu.Unlock()
		if refuse {
			// Closed before a byte is written: the client sees a failed dial.
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

// setStudioAttachSchedule replaces the worker's schedule and the enrollment
// bound for one test, restoring both afterwards: a schedule left mutated would
// change every later test in this package.
func setStudioAttachSchedule(t *testing.T, delays []time.Duration, timeout time.Duration) {
	t.Helper()
	oldBackoff, oldTimeout := studioAttachBackoff, marshalEnrollTimeout
	studioAttachBackoff = delays
	marshalEnrollTimeout = timeout
	t.Cleanup(func() {
		studioAttachBackoff = oldBackoff
		marshalEnrollTimeout = oldTimeout
	})
}

// studioAttachTestRuntime returns a Runtime holding only what the worker needs,
// with the cancel its owner would hold.
func studioAttachTestRuntime(t *testing.T) (*Runtime, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &Runtime{workCtx: ctx, workCancel: cancel}, cancel
}

// studioAttachTestState is a session state with the package's temporary home.
func studioAttachTestState(t *testing.T) *session.State {
	t.Helper()
	cfg := config.Default()
	return session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
}

// studioAttachTestManager is an MCP manager with no configured servers — the
// one the build makes when only the pending retry needs it.
func studioAttachTestManager(t *testing.T) *mcp.Manager {
	t.Helper()
	cfg := config.Default()
	return mcp.NewManager(&cfg, mcp.WithManagerLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
}

// TestStudioAttachRetriesUntilConnected is the case the design exists for: the
// build's attempt loses the race to a daemon that is still starting, and the
// worker attaches and registers the built-in tools with no restart.
func TestStudioAttachRetriesUntilConnected(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, time.Second)

	f := newStudioAttachFixture(t, studioFixtureConnected)
	// Three connections are refused: the build's attempt and the first retry.
	// The second retry finds the daemon serving.
	f.serve(3)

	projectRoot := t.TempDir()
	cred := newMarshalStudioCredential(f.home, projectRoot, "session-retry")
	build := cred.enroll()
	if build.Status.State == daemon.MarshalStateConnected {
		t.Fatalf("the build-time attempt connected; the fixture was to refuse it")
	}
	if !cred.willRetry() {
		t.Fatalf("a refused attempt is retryable; state = %q", build.Status.State)
	}

	rt, _ := studioAttachTestRuntime(t)
	state := studioAttachTestState(t)
	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })

	rt.startStudioAttach(cred, mgr, reg, state)
	if rt.studioAttachJoin == nil {
		t.Fatal("no worker was started for a retryable outcome")
	}
	rt.studioAttachJoin()

	if !cred.connected() {
		t.Fatalf("the worker ended %q, want connected", cred.status().State)
	}
	if _, ok := reg.Lookup("mcp." + mcp.MarshalStudioServerName + "." + studioAttachTool); !ok {
		t.Fatal("the late attach registered no built-in tool")
	}
	if got := f.attachCount(); got != 1 {
		t.Fatalf("handshakes = %d, want exactly 1", got)
	}
	if got := f.enrollmentCount(); got != 1 {
		t.Fatalf("enrollment requests served = %d, want 1 (the refusals predate the request)", got)
	}
	accepted, refused := f.counters()
	// Each served attempt is two connections — the enrollment POST and the
	// handshake's own transport — so the three refusals plus those two are the
	// whole traffic.
	if refused != 3 || accepted != refused+2 {
		t.Fatalf("connections accepted=%d refused=%d, want %d and 3", accepted, refused, refused+2)
	}
}

// TestStudioAttachNotRetriedForDecision pins the rule that retryability is the
// error and not the state: an instance that answers is answering for good.
func TestStudioAttachNotRetriedForDecision(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{mode: studioFixtureUnsupported, want: daemon.MarshalStateUnsupported},
		{mode: studioFixtureAmbiguous, want: daemon.MarshalStateAmbiguous},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, time.Second)
			f := newStudioAttachFixture(t, tc.mode)
			f.serve(0)

			cred := newMarshalStudioCredential(f.home, t.TempDir(), "session-"+tc.mode)
			enrollment := cred.enroll()
			if enrollment.Status.State != tc.want {
				t.Fatalf("state = %q, want %q", enrollment.Status.State, tc.want)
			}
			if cred.willRetry() {
				t.Fatalf("%s must not be retried", tc.mode)
			}

			rt, _ := studioAttachTestRuntime(t)
			reg := registry.New()
			state := studioAttachTestState(t)
			mgr := studioAttachTestManager(t)
			t.Cleanup(func() { _ = mgr.Close() })
			rt.startStudioAttach(cred, mgr, reg, state)
			if rt.studioAttachJoin != nil {
				t.Fatal("a decision started a retry worker")
			}
			if got := len(reg.List()); got != 0 {
				t.Fatalf("registry holds %d tools, want none", got)
			}
			if _, ok := state.Notice(); ok {
				t.Fatal("a decision posted a notice")
			}
			if got := f.enrollmentCount(); got != 1 {
				t.Fatalf("enrollment requests = %d, want only the build attempt's", got)
			}
		})
	}
}

// TestStudioAttachNotRetriedForTokenlessConnected is design D2's case: a
// connected answer with no credential is downgraded to unavailable and looks
// exactly like a race, but the daemon answered.
func TestStudioAttachNotRetriedForTokenlessConnected(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, time.Second)
	f := newStudioAttachFixture(t, studioFixtureTokenless)
	f.serve(0)

	cred := newMarshalStudioCredential(f.home, t.TempDir(), "session-tokenless")
	enrollment := cred.enroll()
	if enrollment.Status.State != daemon.MarshalStateUnavailable {
		t.Fatalf("state = %q, want %q", enrollment.Status.State, daemon.MarshalStateUnavailable)
	}
	if cred.connected() {
		t.Fatal("a token-less answer reported a connection")
	}
	if cred.willRetry() {
		t.Fatal("a token-less connected answer must not be retried: the daemon answered")
	}

	rt, _ := studioAttachTestRuntime(t)
	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })
	rt.startStudioAttach(cred, mgr, reg, studioAttachTestState(t))
	if rt.studioAttachJoin != nil {
		t.Fatal("a token-less connected answer started a retry worker")
	}
}

// TestStudioAttachSilentWithoutSocket is design D4: a machine that runs no
// daemon is the ordinary embedded case and must not be warned about a Studio it
// never asked for.
func TestStudioAttachSilentWithoutSocket(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, 250*time.Millisecond)

	home := t.TempDir() // no daemon directory, no socket
	cred := newMarshalStudioCredential(home, t.TempDir(), "session-nodaemon")
	cred.enroll()
	if !cred.willRetry() {
		t.Fatal("a missing socket is the fast unavailable path and is retryable")
	}

	rt, _ := studioAttachTestRuntime(t)
	state := studioAttachTestState(t)
	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })
	rt.startStudioAttach(cred, mgr, reg, state)
	rt.studioAttachJoin()

	if notice, ok := state.Notice(); ok {
		t.Fatalf("a session with no daemon socket posted %+v", notice)
	}
	if got := len(reg.List()); got != 0 {
		t.Fatalf("registry holds %d tools, want none", got)
	}
}

// TestStudioAttachNoticesWhenSocketExists is the other half of D4: with a
// daemon installed, exhausted retries are visible — and name no credential.
func TestStudioAttachNoticesWhenSocketExists(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, 250*time.Millisecond)

	home := t.TempDir()
	socket := daemon.PathsFor(home).Socket
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		t.Fatalf("daemon dir: %v", err)
	}
	// A socket file nothing serves: it exists (a daemon is installed) and every
	// attempt fails with a refused connection.
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatalf("socket file: %v", err)
	}

	projectRoot := t.TempDir()
	cred := newMarshalStudioCredential(home, projectRoot, "session-notice")
	cred.enroll()

	rt, _ := studioAttachTestRuntime(t)
	state := studioAttachTestState(t)
	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })
	rt.startStudioAttach(cred, mgr, reg, state)
	if rt.studioAttachJoin == nil {
		t.Fatal("no worker was started")
	}
	rt.studioAttachJoin()

	notice, ok := state.Notice()
	if !ok {
		t.Fatal("exhausted retries with a daemon installed posted no notice")
	}
	if notice.Source != "mcp" || notice.Category != session.NoticeConfig || notice.Severity != session.SeverityWarn {
		t.Fatalf("notice = %+v, want a config warning from mcp", notice)
	}
	if !strings.Contains(notice.Message, daemon.MarshalStateUnavailable) {
		t.Fatalf("notice message %q does not name the state", notice.Message)
	}
	for _, secret := range []string{"session-notice", projectRoot, socket, "token", "credential"} {
		if strings.Contains(notice.Message, secret) {
			t.Fatalf("notice message %q carries %q", notice.Message, secret)
		}
	}
}

// TestStudioAttachJoinedByQuiesce proves the worker cannot outlive the runtime:
// Quiesce joins it, so it returns only once no goroutine is running.
func TestStudioAttachJoinedByQuiesce(t *testing.T) {
	// A schedule long enough that the worker is certainly still waiting when
	// Quiesce runs.
	setStudioAttachSchedule(t, []time.Duration{time.Minute}, time.Second)

	home := t.TempDir() // no daemon: the attempt fails fast and is retryable
	cred := newMarshalStudioCredential(home, t.TempDir(), "session-quiesce")
	cred.enroll()
	if !cred.willRetry() {
		t.Fatal("no worker would be started; the test would be vacuous")
	}

	cfg := config.Default()
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	rt, cancel := studioAttachTestRuntime(t)
	rt.State = state
	rt.Config = cfg

	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })
	rt.startStudioAttach(cred, mgr, reg, state)
	if rt.studioAttachJoin == nil {
		t.Fatal("no worker was started")
	}

	join, joined := rt.studioAttachJoin, make(chan struct{})
	rt.studioAttachJoin = func() {
		join()
		close(joined)
	}

	if err := rt.Quiesce(context.Background()); err != nil {
		t.Fatalf("Quiesce: %v", err)
	}
	select {
	case <-joined:
	default:
		t.Fatal("Quiesce returned without joining the Studio attach worker")
	}
	// The join is the worker's WaitGroup: having returned, the goroutine is
	// gone. The cancel below is the owner's, exactly as Close does it.
	cancel()
	if got := len(reg.List()); got != 0 {
		t.Fatalf("registry holds %d tools, want none", got)
	}
}

// TestStudioAttachCancelledWritesNothing proves a cancelled worker leaves the
// registry and the session untouched.
func TestStudioAttachCancelledWritesNothing(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, time.Second)

	f := newStudioAttachFixture(t, studioFixtureConnected)
	f.serve(0)

	cred := newMarshalStudioCredential(f.home, t.TempDir(), "session-cancelled")
	// Refuse the build attempt only, so the session is genuinely retryable.
	f.l.mu.Lock()
	f.l.refusals = 1
	f.l.mu.Unlock()
	cred.enroll()
	if !cred.willRetry() {
		t.Fatal("the build attempt was to fail; the test would be vacuous")
	}

	rt, cancel := studioAttachTestRuntime(t)
	cancel() // the session ends before the worker's first attempt
	state := studioAttachTestState(t)
	reg := registry.New()
	mgr := studioAttachTestManager(t)
	t.Cleanup(func() { _ = mgr.Close() })
	rt.startStudioAttach(cred, mgr, reg, state)
	rt.studioAttachJoin()

	if got := len(reg.List()); got != 0 {
		t.Fatalf("registry holds %d tools, want none", got)
	}
	if _, ok := state.Notice(); ok {
		t.Fatal("a cancelled worker posted a notice")
	}
	if cred.connected() {
		t.Fatal("a cancelled worker enrolled")
	}
	if got := f.enrollmentCount(); got != 0 {
		t.Fatalf("a cancelled worker made %d enrollment requests, want 0", got)
	}
}

// TestStudioAttachManagerGate pins design D5: a session that configures no MCP
// servers but has a retryable outcome still gets a manager, because a late
// attach needs one to attach through.
func TestStudioAttachManagerGate(t *testing.T) {
	// A configured model, so the build reaches the MCP gate instead of failing
	// earlier for want of a provider; no MCP servers, which is the case the
	// third gate term exists for.
	cfg := nativeToolAgentConfig("test-provider")
	if len(cfg.MCP.Servers) != 0 {
		t.Fatalf("this test needs a config with no MCP servers, got %d", len(cfg.MCP.Servers))
	}
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})

	studio := newMarshalStudioCredential(t.TempDir(), t.TempDir(), "session-gate")
	studio.record(daemon.MarshalEnrollment{Status: daemon.MarshalStatus{
		State: daemon.MarshalStateUnavailable,
	}}, true)
	if !studio.willRetry() {
		t.Fatal("the fixture credential is not retryable; the assertion would be vacuous")
	}

	resolver, _ := memoryAuthResolver(t)
	_, _, _, mcpMgr, _, _, _, _, _, _, _, _, err := buildAgentRunnerWithLock(
		context.Background(), cfg, state, nil, 0, nil, t.TempDir(), nil, nil, nil, nil, nil, nil, "",
		&swarm.WriteLock{}, nil, nil, studio, resolver,
	)
	if err != nil {
		t.Fatalf("buildAgentRunnerWithLock: %v", err)
	}
	if mcpMgr == nil {
		t.Fatal("a retryable outcome with no configured servers built no manager")
	}
	if err := mcpMgr.Close(); err != nil {
		t.Fatalf("manager close: %v", err)
	}
}
