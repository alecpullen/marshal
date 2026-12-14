package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// startupFixture is a whole bridge behind a recovery barrier. It uses the real
// route registration and the real factory health route; only the Studio files
// and the channel are test-owned.
type startupFixture struct {
	s         *Server
	fleet     *Fleet
	gate      chan struct{}
	studioDir string
	once      sync.Once
}

func (fx *startupFixture) release() {
	if fx.gate != nil {
		fx.once.Do(func() { close(fx.gate) })
	}
}

func newStartupFixture(t *testing.T, gated bool) *startupFixture {
	t.Helper()
	fleet := testFleet(t)
	dir := filepath.Join(t.TempDir(), "studio")
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeIndex(t, dir, studioIndex)
	if err := os.WriteFile(filepath.Join(dir, "main.dart.js"), []byte("// recovery engine"), 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	controller := NewFactoryController(store, &loopEffects{store: store}, time.Now)
	api := NewFactoryAPI(store, controller, fleet)

	var gate chan struct{}
	args := []any{"https://studio.example.com"}
	if gated {
		gate = make(chan struct{})
		args = append(args, StartupBarrier(gate))
	}
	args = append(args, api)
	s := NewServer(fleet, args...)
	s.SetStudioDir(dir, []string{dir})
	s.SetDaemonInfo(DaemonInfo{Version: "test", Profile: "local", PID: 4242, StartedAt: 1700000000000})

	fx := &startupFixture{s: s, fleet: fleet, gate: gate, studioDir: dir}
	t.Cleanup(fx.release)
	return fx
}

func (fx *startupFixture) sentinel() *atomic.Int32 {
	var hits atomic.Int32
	fx.s.mux.HandleFunc("GET /api/startup-sentinel", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
	})
	return &hits
}

func assertStartupRecovery(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s, want 503", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != startupRecoveryBody {
		t.Fatalf("body = %s, want %s", got, startupRecoveryBody)
	}
}

func assertNotStartupRecovery(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code == http.StatusServiceUnavailable && strings.TrimSpace(rec.Body.String()) == startupRecoveryBody {
		t.Fatalf("request reached the startup gate: %d %s", rec.Code, rec.Body.String())
	}
}

// cancelOnFlushRecorder bounds a stream assertion without starting from a
// canceled request: an already-canceled stream ends before it can write the
// handshake that proves the released request reached its handler. The first
// flush is the handshake, so that is the point where the read can stop.
type cancelOnFlushRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	once   sync.Once
}

func (r *cancelOnFlushRecorder) Flush() {
	r.ResponseRecorder.Flush()
	r.once.Do(r.cancel)
}

// TestStartupBarrierServesLocalStatus proves the small local-read set works
// while recovery holds the bridge, on both listeners, and that a released
// request reaches the handler it would have used before the barrier existed.
func TestStartupBarrierServesLocalStatus(t *testing.T) {
	fx := newStartupFixture(t, true)
	hits := fx.sentinel()

	type check struct {
		path string
		code int
		body string
	}
	checks := []check{
		{"/", http.StatusOK, studioIndex},
		{"/inbox", http.StatusOK, studioIndex},
		{"/main.dart.js", http.StatusOK, "// recovery engine"},
		{"/next/inbox", http.StatusPermanentRedirect, ""},
		{"/api/daemon", http.StatusOK, `"version":"test"`},
		{"/api/agents", http.StatusOK, ""},
		{"/api/projects", http.StatusOK, ""},
		{"/api/inbox", http.StatusOK, ""},
		{hostsPath, http.StatusOK, ""},
		{"/api/factory/items", http.StatusOK, ""},
		{"/api/factory/health", http.StatusOK, ""},
	}
	for _, tc := range checks {
		web := doReq(t, fx.s, http.MethodGet, tc.path, nil, nil)
		if web.Code != tc.code {
			t.Fatalf("web GET %s = %d %s, want %d", tc.path, web.Code, web.Body.String(), tc.code)
		}
		if tc.body != "" && !strings.Contains(web.Body.String(), tc.body) {
			t.Fatalf("web GET %s = %s, want it to contain %q", tc.path, web.Body.String(), tc.body)
		}
		sock := doSocketReq(t, fx.s, http.MethodGet, tc.path, nil, nil)
		if sock.Code != tc.code {
			t.Fatalf("socket GET %s = %d %s, want %d", tc.path, sock.Code, sock.Body.String(), tc.code)
		}
		if tc.body != "" && !strings.Contains(sock.Body.String(), tc.body) {
			t.Fatalf("socket GET %s = %s, want it to contain %q", tc.path, sock.Body.String(), tc.body)
		}
	}
	if rec := doReq(t, fx.s, http.MethodHead, "/api/daemon", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("web HEAD /api/daemon = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// The sentinel is a real mux route. A gated request must not enter the mux.
	if rec := doReq(t, fx.s, http.MethodGet, "/api/startup-sentinel", nil, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("held sentinel = %d %s, want 503", rec.Code, rec.Body.String())
	}
	assertStartupRecovery(t, doReq(t, fx.s, http.MethodGet, "/api/startup-sentinel", nil, nil))
	if got := hits.Load(); got != 0 {
		t.Fatalf("held request entered the mux %d times", got)
	}

	fx.release()

	rec := doReq(t, fx.s, http.MethodGet, "/api/startup-sentinel", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":"true"`) {
		t.Fatalf("released sentinel = %d %s, want the original handler", rec.Code, rec.Body.String())
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("released request reached the mux %d times, want 1", got)
	}
}

// TestStartupBarrierDefersWork covers the operations that must not run during
// recovery: writes, forwarding, session loads, hooks, MCP, fleet streams and
// every socket-only route except the tunnel helper's report.
func TestStartupBarrierDefersWork(t *testing.T) {
	fx := newStartupFixture(t, true)
	fx.sentinel()
	s := fx.s

	gated := []struct {
		name   string
		web    bool
		method string
		path   string
		body   any
		header map[string]string
	}{
		{"factory mutation", true, http.MethodPost, "/api/factory/items", map[string]any{}, nil},
		{"session load", true, http.MethodGet, "/api/sessions/s1/stack", nil, nil},
		{"fleet stream", true, http.MethodGet, "/api/events?stream=fleet", nil, nil},
		{"socket-only attach on web", true, http.MethodPost, attachPath, map[string]any{}, nil},
		{"hook", true, http.MethodPost, hooksPrefix + "r1", map[string]any{}, nil},
		{"mcp", true, http.MethodPost, "/mcp", map[string]any{}, nil},
		{"status link", true, http.MethodGet, statusPrefix + "tok", nil, nil},
		{"preview", true, http.MethodGet, previewPrefix + "a1/1/", nil, nil},
		{"forward", true, http.MethodGet, hostForwardPrefix + "box/api/agents", nil, nil},
		{"project attach", false, http.MethodPost, attachPath, map[string]any{}, nil},
		{"agent attach", false, http.MethodGet, agentAttachPrefix + "a1" + agentAttachSuffix, nil, nil},
		{"pin", false, http.MethodPost, pinPath, map[string]any{}, nil},
		{"restart", false, http.MethodPost, daemonRestartPath, nil, nil},
		{"drain start", false, http.MethodPost, daemonDrainStartPath, nil, nil},
		{"drain withdraw", false, http.MethodPost, daemonDrainWithdrawPath, nil, nil},
		{"coordinator peer", false, http.MethodGet, coordinatorPeerGrantsPath, nil, nil},
		{"session load on socket", false, http.MethodGet, "/api/sessions/s1/stack", nil, nil},
	}
	for _, tc := range gated {
		var rec *httptest.ResponseRecorder
		if tc.web {
			rec = doReq(t, s, tc.method, tc.path, tc.body, tc.header)
		} else {
			rec = doSocketReq(t, s, tc.method, tc.path, tc.body, tc.header)
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s = %d %s, want 503", tc.name, rec.Code, rec.Body.String())
			continue
		}
		assertStartupRecovery(t, rec)
	}

	// The web guard runs before the recovery check; neither a cross-site write
	// nor a request from another host changes into a recovery 503.
	cross := webRequest(t, s, http.MethodPost, "/api/agents", `{}`, "localhost:7700", map[string]string{
		"Content-Type":   "application/json",
		"Sec-Fetch-Site": "cross-site",
	})
	if cross.Code != http.StatusForbidden || !strings.Contains(cross.Body.String(), "cross-site request refused") {
		t.Fatalf("cross-site write = %d %s, want the web guard's 403", cross.Code, cross.Body.String())
	}
	wrongHost := webRequest(t, s, http.MethodGet, "/api/agents", "", "evil.example:7700", nil)
	if wrongHost.Code != http.StatusForbidden {
		t.Fatalf("wrong host = %d %s, want 403", wrongHost.Code, wrongHost.Body.String())
	}

	// Host forwarding stays gated, but the tunnel helper's report is the one
	// socket write the gate admits and it reaches reportHosts.
	if rec := doReq(t, s, http.MethodGet, hostForwardPrefix+"box/api/agents", nil, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("held forward = %d %s, want 503", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, s, http.MethodPut, daemonHostsPath, map[string]any{"hosts": []any{}}, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("web hosts report = %d %s, want 503", rec.Code, rec.Body.String())
	}
	if rec := doSocketReq(t, s, http.MethodPut, daemonHostsPath, map[string]any{"hosts": []any{}}, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("socket hosts report = %d %s, want 204", rec.Code, rec.Body.String())
	}

	// Concurrent Studio reads under the barrier must copy the orphan map and
	// its slices while the lock is held, not read them after unlocking.
	root := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fx.fleet.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	fx.fleet.mu.Lock()
	if fx.fleet.orphans == nil {
		fx.fleet.orphans = make(map[string][]string)
	}
	fx.fleet.orphans[root] = []string{"w0"}
	fx.fleet.mu.Unlock()

	errs := make(chan error, 16)
	stop := make(chan struct{})
	var mut sync.WaitGroup
	mut.Add(1)
	go func() {
		defer mut.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			fx.fleet.mu.Lock()
			fx.fleet.orphans[root] = []string{fmt.Sprintf("w%d", i)}
			fx.fleet.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	var readers sync.WaitGroup
	for g := 0; g < 8; g++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for i := 0; i < 20; i++ {
				for _, handler := range []bool{false, true} {
					var rec *httptest.ResponseRecorder
					if handler {
						rec = doReq(t, s, http.MethodGet, "/api/projects", nil, nil)
					} else {
						rec = doSocketReq(t, s, http.MethodGet, "/api/projects", nil, nil)
					}
					if rec.Code != http.StatusOK {
						errs <- fmt.Errorf("GET /api/projects = %d %s", rec.Code, rec.Body.String())
						return
					}
					var got []ProjectStatus
					if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
						errs <- err
						return
					}
					found := false
					for _, st := range got {
						if st.Root == root && len(st.OrphanWorktrees) == 1 {
							found = true
						}
					}
					if !found {
						errs <- fmt.Errorf("projects response lost the copied orphan list: %s", rec.Body.String())
						return
					}
				}
			}
		}()
	}
	readers.Wait()
	close(stop)
	mut.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	fx.release()

	// The release reaches the original handlers on the same server.
	if rec := doReq(t, s, http.MethodPost, attachPath, map[string]any{}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("ungated web attach = %d %s, want the mux's 404", rec.Code, rec.Body.String())
	}
	if rec := doSocketReq(t, s, http.MethodPost, attachPath, map[string]any{}, nil); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), attachProtocol) {
		t.Fatalf("ungated socket attach = %d %s, want the handler's 400", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, s, http.MethodPost, hooksPrefix+"r1", map[string]any{}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("ungated hook = %d %s, want 401", rec.Code, rec.Body.String())
	}
	rec := doReq(t, s, http.MethodPost, "/mcp", map[string]any{}, nil)
	assertNotStartupRecovery(t, rec)
	if rec.Code == http.StatusServiceUnavailable {
		t.Fatalf("ungated MCP = %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/factory/items", map[string]any{}, nil)
	assertNotStartupRecovery(t, rec)
	if rec.Code == http.StatusServiceUnavailable {
		t.Fatalf("ungated factory mutation = %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodGet, "/api/sessions/s1/stack", nil, nil)
	assertNotStartupRecovery(t, rec)
	if rec.Code == http.StatusServiceUnavailable {
		t.Fatalf("ungated session load = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, s, http.MethodGet, previewPrefix+"a1/1/", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("ungated preview on web = %d %s, want 404", rec.Code, rec.Body.String())
	}

	// The fleet SSE handshake reaches the real event handler only after the
	// barrier opens. Canceling on the handshake keeps this recorder bounded.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/events?stream=fleet", nil).WithContext(ctx)
	req.Host = "localhost"
	streamRec := &cancelOnFlushRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	s.ServeHTTP(streamRec, req)
	rec = streamRec.ResponseRecorder
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ": connected") {
		t.Fatalf("released fleet stream = %d %s, want the SSE handshake", rec.Code, rec.Body.String())
	}

	// A server with no barrier keeps every original routing rule.
	plain := newStartupFixture(t, false)
	if rec := doReq(t, plain.s, http.MethodPost, "/api/agents", map[string]any{}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("ungated spawn = %d %s, want the route's 400", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, plain.s, http.MethodPost, attachPath, map[string]any{}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("ungated web attach = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := doSocketReq(t, plain.s, http.MethodPost, attachPath, map[string]any{}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("ungated socket attach = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, plain.s, http.MethodPost, hooksPrefix+"r1", map[string]any{}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("ungated hook = %d %s, want 401", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, plain.s, http.MethodGet, "/api/daemon", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("ungated daemon status = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// TestStartupBarrierHoldsCoordinatorWorker proves the durable worker does not
// take its first pass while recovery holds the bridge, queues a wake from a
// host report, and stops without a pass when the fleet closes first.
func TestStartupBarrierHoldsCoordinatorWorker(t *testing.T) {
	t.Run("held then released", func(t *testing.T) {
		fx := newStartupFixture(t, true)
		var passes atomic.Int32
		fx.s.coordinator.mu.Lock()
		worker := fx.s.coordinator.worker
		if worker == nil {
			fx.s.coordinator.mu.Unlock()
			t.Fatal("the coordinator worker was not started")
		}
		worker.observe = func(context.Context) { passes.Add(1) }
		fx.s.coordinator.mu.Unlock()

		time.Sleep(80 * time.Millisecond)
		if got := passes.Load(); got != 0 {
			t.Fatalf("worker took %d passes while held", got)
		}
		fx.s.coordinatorWake()
		time.Sleep(80 * time.Millisecond)
		if got := passes.Load(); got != 0 {
			t.Fatalf("worker took %d passes while held after a wake", got)
		}
		fx.release()
		waitFor(t, 2*time.Second, "coordinator passes after release", func() bool { return passes.Load() >= 2 })
	})

	t.Run("fleet closes first", func(t *testing.T) {
		fx := newStartupFixture(t, true)
		var passes atomic.Int32
		fx.s.coordinator.mu.Lock()
		worker := fx.s.coordinator.worker
		if worker == nil {
			fx.s.coordinator.mu.Unlock()
			t.Fatal("the coordinator worker was not started")
		}
		worker.observe = func(context.Context) { passes.Add(1) }
		fx.s.coordinator.mu.Unlock()

		fx.fleet.Close()
		fx.release()
		time.Sleep(80 * time.Millisecond)
		if got := passes.Load(); got != 0 {
			t.Fatalf("worker took %d passes after the fleet closed", got)
		}
	})
}

// TestStartupBarrierOpensChecksFleetClosure proves that a worker released
// while its fleet is closing cannot take a pass. When both channels are ready,
// a bare select is a coin flip; the helper must re-check done after the
// barrier opens and refuse the pass.
func TestStartupBarrierOpensChecksFleetClosure(t *testing.T) {
	const attempts = 64
	for i := 0; i < attempts; i++ {
		barrier := make(chan struct{})
		done := make(chan struct{})
		close(barrier)
		close(done)
		if startupBarrierOpens(barrier, done) {
			t.Fatalf("attempt %d: released barrier allowed a pass after the fleet closed", i)
		}
	}
}
