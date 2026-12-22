package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// newTestServer wires a registry-mode fake child through the whole
// stack — Registry, EventLog, Attach — before Start (Attach documents
// the hooks must be installed before traffic), then builds the HTTP
// server.
func newTestServer(t *testing.T, transport ...agentTransport) (*Server, *Registry, *EventLog, *Child) {
	t.Helper()
	c := newTestChild(t, "registry")
	if len(transport) > 0 {
		c.Transport = transport[0]
	}
	r := NewRegistry(c)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	r.RootCwd = cwd
	l := NewEventLog()
	Attach(l, c, r)
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(c.Stop)
	return NewServer(r, l), r, l, c
}

// doReq issues one request against the server and records the response.
// body is JSON-marshaled when non-nil; a nil body sends ContentLength 0.
//
// The request is addressed to localhost, a name the web listener answers to
// (webguard.go, D13): httptest.NewRequest would otherwise address it to
// example.com, another site's name, and the guard would refuse it. A body is
// declared application/json, as an /api/ route requires, unless the caller's
// headers say otherwise.
func doReq(t *testing.T, s *Server, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.Host = "localhost"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// testRequest builds a request addressed to localhost, a host the web listener
// answers (webguard.go, D13). httptest.NewRequest would address it to
// example.com, another site's name, and the guard would refuse it.
func testRequest(method, path string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.Host = "localhost"
	return req
}

// testJSONRequest is testRequest with a JSON body declared as such: an /api/
// route takes nothing else (webguard.go, D13).
func testJSONRequest(method, path, body string) *http.Request {
	req := testRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
}

func TestHTTPFleetSessionRouting(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(t.Context(), "/home/u/a", SpawnOptions{Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(f)

	rec := doReq(t, s, http.MethodGet, "/api/sessions?cwd=/home/u/a", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fleet list sessions: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/"+id+"/mode", map[string]string{"mode": "auto"}, nil); rec.Code != http.StatusOK {
		t.Fatalf("fleet set mode: status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestSessionStackRoute(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     string
		rpcErr *rpcError
		status int
		body   string
	}{
		{"snapshot", "s-1", nil, http.StatusOK, testStackResult},
		{"unknown", "nope", nil, http.StatusNotFound, `{"error":"bridge: unknown session"}`},
		{"unsupported", "s-1", &rpcError{Code: -32601, Message: "method not found"}, http.StatusNotImplemented, `{"error":"stack_unsupported"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reg, _, _ := newTestServer(t, &captureTransport{stackResult: json.RawMessage(testStackResult), stackError: tc.rpcErr})
			reg.track("s-1", AgentPath("/tmp/work"))
			rec := doReq(t, s, http.MethodGet, "/api/sessions/"+tc.id+"/stack", nil, nil)
			if rec.Code != tc.status || strings.TrimSpace(rec.Body.String()) != tc.body {
				t.Fatalf("response = %d %s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.body)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Fatalf("Content-Type = %q", ct)
			}
		})
	}
}

func TestHTTPListSessions(t *testing.T) {
	s, _, _, _ := newTestServer(t)

	rec := doReq(t, s, http.MethodGet, "/api/sessions", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing cwd: status = %d, want 400", rec.Code)
	}

	rec = doReq(t, s, http.MethodGet, "/api/sessions?cwd=/tmp/work&cursor=abc", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	// The fake child's default reply is an empty object; the endpoint
	// proxies it verbatim.
	if got := strings.TrimSpace(rec.Body.String()); got != "{}" {
		t.Errorf("body = %q, want {}", got)
	}
}

func TestHTTPNewSession(t *testing.T) {
	s, r, _, _ := newTestServer(t)

	rec := doReq(t, s, http.MethodPost, "/api/sessions", map[string]string{}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing cwd: status = %d, want 400", rec.Code)
	}

	req := testJSONRequest(http.MethodPost, "/api/sessions", "{not json")
	bad := httptest.NewRecorder()
	s.ServeHTTP(bad, req)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON: status = %d, want 400", bad.Code)
	}

	rec = doReq(t, s, http.MethodPost, "/api/sessions", map[string]string{"cwd": "/tmp/work"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	decodeBody(t, rec, &out)
	if out.SessionID != "s-1" {
		t.Fatalf("sessionId = %q, want s-1", out.SessionID)
	}
	if _, ok := r.Sessions()["s-1"]; !ok {
		t.Fatal("session not tracked after POST /api/sessions")
	}
}

func TestHTTPSessionLifecycle(t *testing.T) {
	s, r, l, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	// Unknown-session routes map to 404.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodDelete, "/api/sessions/nope", nil},
		{http.MethodPost, "/api/sessions/nope/prompt", map[string]string{"text": "hi"}},
		{http.MethodPost, "/api/sessions/nope/cancel", nil},
		{http.MethodPost, "/api/sessions/nope/steer", map[string]string{"text": "x"}},
		{http.MethodPost, "/api/sessions/nope/mode", map[string]string{"mode": "auto"}},
	} {
		if rec := doReq(t, s, tc.method, tc.path, tc.body, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", tc.method, tc.path, rec.Code)
		}
	}

	// Happy paths for the turn-control routes.
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/cancel", nil, nil); rec.Code != http.StatusOK {
		t.Errorf("cancel: status = %d, want 200", rec.Code)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/steer", map[string]string{"text": "actually"}, nil); rec.Code != http.StatusOK {
		t.Errorf("steer: status = %d, want 200", rec.Code)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/mode", map[string]string{"mode": "auto"}, nil); rec.Code != http.StatusOK {
		t.Errorf("mode: status = %d, want 200", rec.Code)
	}
	// A 200 means the request was dispatched to the child, not that the child
	// has processed and logged it — so poll rather than reading the log once.
	// Checking immediately raced the child's stderr write and failed roughly
	// one run in ten, printing a "never saw it" message whose own log dump
	// contained the line.
	for _, m := range []string{"session/steer", "session/set_mode"} {
		waitFor(t, 2*time.Second, "child to see "+m, func() bool {
			return strings.Contains(c.StderrLog(), "helper saw request "+m)
		})
	}

	// Prompt validation: empty text and malformed JSON both 400.
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", map[string]string{"text": ""}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty text: status = %d, want 400", rec.Code)
	}
	req := testJSONRequest(http.MethodPost, "/api/sessions/s-1/prompt", "{bad")
	bad := httptest.NewRecorder()
	s.ServeHTTP(bad, req)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON: status = %d, want 400", bad.Code)
	}

	// Prompt accepted → 202; the turn runs on its own goroutine and the
	// bridge-side turn_end event lands in the log once the fake child
	// answers (200 ms hold).
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", map[string]string{"text": "hello"}, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("prompt: status = %d, want 202", rec.Code)
	}
	waitFor(t, 2*time.Second, "turn_end event in log", func() bool {
		for _, ev := range l.Tail("s-1") {
			if strings.Contains(string(ev.Data), "turn_end") {
				return true
			}
		}
		return false
	})

	// Delete: 200, then 404 once untracked.
	if rec := doReq(t, s, http.MethodDelete, "/api/sessions/s-1", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete: status = %d, want 200", rec.Code)
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/sessions/s-1", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("re-delete: status = %d, want 404", rec.Code)
	}
}

func TestHTTPLoadSession(t *testing.T) {
	s, r, l, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()

	// Clear the helper's default root so we can test the no-cwd rejection.
	r.RootCwd = ""

	// Without a configured root and no body cwd, load rejects.
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/load", nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("no cwd: status = %d, want 400", rec.Code)
	}
	r.RootCwd = "/tmp/root"

	// Put one event in the ring so the load response carries a tail.
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := c.Request(ctx, "test/emit_update", nil); err != nil {
		t.Fatalf("emit_update: %v", err)
	}
	waitFor(t, 2*time.Second, "event in ring", func() bool {
		return len(l.Tail("s-1")) > 0
	})

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/load", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("load: status = %d, want 200", rec.Code)
	}
	var out struct {
		SessionID string  `json:"sessionId"`
		Events    []Event `json:"events"`
	}
	decodeBody(t, rec, &out)
	if out.SessionID != "s-1" {
		t.Errorf("sessionId = %q, want s-1", out.SessionID)
	}
	if len(out.Events) == 0 || !strings.Contains(string(out.Events[0].Data), "agent_message_chunk") {
		t.Errorf("events tail missing the emitted update: %+v", out.Events)
	}

	// An explicit body cwd overrides the root.
	rec = doReq(t, s, http.MethodPost, "/api/sessions/s-2/load", map[string]string{"cwd": "/tmp/other"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("load with body cwd: status = %d, want 200", rec.Code)
	}
	if info, ok := r.Sessions()["s-2"]; !ok || info.Cwd != "/tmp/other" {
		t.Errorf("s-2 not tracked under body cwd: %+v", r.Sessions())
	}
}

func TestHTTPConfig(t *testing.T) {
	s, _, _, _ := newTestServer(t)
	rec := doReq(t, s, http.MethodGet, "/api/config", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("config: status = %d, want 200", rec.Code)
	}
	var out struct {
		CwdRoot string `json:"cwdRoot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if out.CwdRoot == "" {
		t.Fatalf("config returned empty cwdRoot")
	}
}

func TestHTTPMethodMismatch(t *testing.T) {
	s, _, _, _ := newTestServer(t)
	// Go 1.22 mux method patterns reject the wrong verb with 405.
	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/prompt", nil, nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET on POST route: status = %d, want 405", rec.Code)
	}
}

func TestHTTPChildErrorMaps502(t *testing.T) {
	s, _, _, c := newTestServer(t)
	// Kill the child so requests fail at the transport layer; the
	// writeErr default branch must map that to 502.
	c.Stop()
	rec := doReq(t, s, http.MethodGet, "/api/sessions?cwd=/tmp", nil, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("child down: status = %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
}

func TestHTTPValidationRejections(t *testing.T) {
	s, r, _, _ := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	// Empty steer text / mode are rejected at the HTTP layer.
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/steer", map[string]string{"text": ""}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty steer: status = %d, want 400", rec.Code)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/mode", map[string]string{"mode": ""}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty mode: status = %d, want 400", rec.Code)
	}
	// Trailing garbage after the JSON value is rejected.
	req := testJSONRequest(http.MethodPost, "/api/sessions/s-1/steer", `{"text":"x"} garbage`)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("trailing data: status = %d, want 400", rec.Code)
	}
}

func TestHTTPPromptBusyConflict(t *testing.T) {
	s, r, _, _ := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	// The fake child holds session/prompt for 200 ms; start a turn and
	// confirm a second prompt 409s while the first is in flight.
	go func() { _ = r.Prompt(ctx, "s-1", "first") }()
	waitFor(t, 2*time.Second, "busy", func() bool { return r.Sessions()["s-1"].Busy })
	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", map[string]string{"text": "second"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("prompt while busy: status = %d, want 409", rec.Code)
	}
	waitFor(t, 2*time.Second, "turn end", func() bool { return !r.Sessions()["s-1"].Busy })
}

func TestEventLogTailOrdering(t *testing.T) {
	l := NewEventLog()
	// Overflow the ring so head advances; Tail must still return
	// events oldest-first by id.
	total := ringCap + 10
	for i := 1; i <= total; i++ {
		if _, err := l.Append("s", map[string]int{"n": i}); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}
	tail := l.Tail("s")
	if len(tail) != ringCap {
		t.Fatalf("Tail len = %d, want %d", len(tail), ringCap)
	}
	for i, ev := range tail {
		want := int64(total - ringCap + 1 + i)
		if ev.ID != want {
			t.Fatalf("tail[%d].ID = %d, want %d", i, ev.ID, want)
		}
	}
	if got := l.Tail("never-seen"); got != nil {
		t.Errorf("Tail on unknown session = %v, want nil", got)
	}
}

func TestHTTPResolvePermission(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := c.Request(ctx, "test/ask_permission", nil); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "pending permission", func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[pk(r.permissions, "tc-1")]
		return ok
	})

	rec := doReq(t, s, http.MethodPost, "/api/permissions/tc-1", Decision{Approved: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve: status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	// Duplicate resolve: the pending entry is gone → 410.
	rec = doReq(t, s, http.MethodPost, "/api/permissions/tc-1", Decision{Approved: true}, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("duplicate resolve: status = %d, want 410", rec.Code)
	}
	// Never-pending id also 410s.
	rec = doReq(t, s, http.MethodPost, "/api/permissions/nope", Decision{Approved: false}, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("unknown toolCallId: status = %d, want 410", rec.Code)
	}
}

func TestHTTPMergeRefusalMapsTo409(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, filepath.Join(t.TempDir(), "a"), SpawnOptions{Name: "x", Isolated: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(f)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, testJSONRequest("POST", "/api/agents/"+id+"/merge", `{}`))
	// The fake child answers session/merge with a refusal shape; a refusal
	// is a 409 so the UI can branch on a code rather than parse prose.
	if rec.Code != http.StatusConflict && rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 or 409; body = %s", rec.Code, rec.Body)
	}
	if rec.Code == http.StatusConflict && !strings.Contains(rec.Body.String(), "reason") {
		t.Errorf("a 409 must carry the reason: %s", rec.Body)
	}
}

func TestHTTPDiffRoutesThrough(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, filepath.Join(t.TempDir(), "a"), SpawnOptions{Name: "x", Isolated: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(f)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, testRequest("GET", "/api/agents/"+id+"/diff", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

func TestHTTPExitRoutesThrough(t *testing.T) {
	f := testFleetWithGate(t, gateResult{OK: false, FailedCommand: "go test ./..."})
	id := spawnGitAgent(t, f)
	srv := NewServer(f)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, testJSONRequest("POST", "/api/agents/"+id+"/exit", `{"commitMessage":"work"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	var out ExitResult
	decodeBody(t, rec, &out)
	if !out.Blocked {
		t.Fatalf("a failing gate must block: %+v", out)
	}
}

func TestHTTPPatchRoutesThrough(t *testing.T) {
	f := testFleetWithGate(t, gateResult{OK: true})
	id := spawnGitAgent(t, f)
	srv := NewServer(f)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, testRequest("GET", "/api/agents/"+id+"/patch", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/x-patch" {
		t.Errorf("Content-Type = %q, want text/x-patch", ct)
	}
}

func TestHTTPResolveQuestion(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()

	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := c.Request(ctx, "test/ask_question", nil); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	waitFor(t, 2*time.Second, "pending question", func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[pk(r.questions, "q-1")]
		return ok
	})

	body := Answers{Answers: []Answer{{Question: "proceed?", Answer: "yes"}}}
	if rec := doReq(t, s, http.MethodPost, "/api/questions/q-1", body, nil); rec.Code != http.StatusOK {
		t.Fatalf("resolve: status = %d, want 200", rec.Code)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/questions/q-1", body, nil); rec.Code != http.StatusGone {
		t.Fatalf("duplicate resolve: status = %d, want 410", rec.Code)
	}
}

func TestCreateClientReturnsTheTokenExactlyOnce(t *testing.T) {
	s := testServer(t)
	created := postJSON(t, s, "/api/clients", `{"name":"claude-code"}`)
	token, _ := created["token"].(string)
	if token == "" {
		t.Fatal("client creation did not return a token")
	}

	// Listing must never expose it again — that is the point of hashing.
	list := getJSON(t, s, "/api/clients")
	if strings.Contains(list, token) {
		t.Fatal("the plaintext token is retrievable from the client list")
	}
	if strings.Contains(list, "tokenHash") {
		t.Fatal("the token hash is exposed to the UI; it has no business there")
	}
}

func postJSON(t *testing.T, s *Server, path, body string) map[string]any {
	t.Helper()
	req := testJSONRequest("POST", path, body)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("POST %s: status %d, body %s", path, rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body)
	}
	return out
}

func getJSON(t *testing.T, s *Server, path string) string {
	t.Helper()
	rec := doReq(t, s, "GET", path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d, body %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func testServerWithAudit(t *testing.T) *Server {
	t.Helper()
	f := testFleet(t)
	f.audit = NewAuditLog(t.TempDir())
	return NewServer(f)
}

func TestAuditEndpointBoundsTheLimit(t *testing.T) {
	s := testServerWithAudit(t)
	body := getJSON(t, s, "/api/audit/events?limit=100000")
	var out []AuditEvent
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) > maxAuditTail {
		t.Fatalf("returned %d records, want at most %d", len(out), maxAuditTail)
	}
}

func TestSessionProxyRoutes(t *testing.T) {
	routes := []struct {
		path    string
		method  string
		feature string
	}{
		{"/api/sessions/%s/stack?subagent=3", "session/stack", "stack"},
		{"/api/sessions/%s/nodes/tool%%3A40%%3Acall_1", "session/stack_node", "stack_node"},
		{"/api/sessions/%s/last-request", "session/last_request", "last_request"},
		{"/api/sessions/%s/step-diffs", "session/step_diffs", "step_diffs"},
	}
	for _, rt := range routes {
		t.Run(rt.feature, func(t *testing.T) {
			const body = `{"ok":true}`
			s, reg, _, _ := newTestServer(t, &captureTransport{results: map[string]json.RawMessage{rt.method: json.RawMessage(body)}})
			reg.track("s-1", AgentPath("/tmp/work"))
			if rec := doReq(t, s, http.MethodGet, fmt.Sprintf(rt.path, "s-1"), nil, nil); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != body {
				t.Fatalf("ok: %d %s", rec.Code, rec.Body.String())
			}
			if rec := doReq(t, s, http.MethodGet, fmt.Sprintf(rt.path, "nope"), nil, nil); rec.Code != http.StatusNotFound {
				t.Fatalf("unknown: %d", rec.Code)
			}
			s, reg, _, _ = newTestServer(t, &captureTransport{errs: map[string]*rpcError{rt.method: {Code: -32601, Message: "method not found"}}})
			reg.track("s-1", AgentPath("/tmp/work"))
			rec := doReq(t, s, http.MethodGet, fmt.Sprintf(rt.path, "s-1"), nil, nil)
			if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), rt.feature+"_unsupported") {
				t.Fatalf("unsupported: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSessionNodeIDSurvivesRoundTrip(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{"session/stack_node": json.RawMessage(`{}`)}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))
	doReq(t, s, http.MethodGet, "/api/sessions/s-1/nodes/tool%3A40%3Acall_1", nil, nil)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	last := tr.seen[len(tr.seen)-1]
	if !strings.Contains(last.params, `"nodeId":"tool:40:call_1"`) {
		t.Fatalf("params = %s", last.params)
	}
}

func TestSessionStackBadSubagent(t *testing.T) {
	s, reg, _, _ := newTestServer(t, &captureTransport{})
	reg.track("s-1", AgentPath("/tmp/work"))
	if rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/stack?subagent=abc", nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

// TestRecallRoutesProxyTheChild pins the three recall routes: each resolves
// the child method with its params and returns the agent's JSON unchanged,
// and a GET with an empty q answers 400 without calling the child.
func TestRecallRoutesProxyTheChild(t *testing.T) {
	const (
		recallBody  = `{"hits":[{"ref":{"sessionId":"s-1","turnSeq":1,"role":"user","createdAt":"2026-12-21T10:00:00Z","live":true},"snippet":{"match":"phrase"},"score":1}],"total":1}`
		contextBody = `{"ref":{"sessionId":"s-1","turnSeq":1,"role":"user","createdAt":"2026-12-21T10:00:00Z","live":true},"turns":[{"ref":{"sessionId":"s-1","turnSeq":1,"role":"user","createdAt":"2026-12-21T10:00:00Z","live":true},"content":"phrase","matched":true}]}`
		quoteBody   = `{"text":"draft\n\n[quote]","truncated":true,"omitted":1}`
	)
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/recall":         json.RawMessage(recallBody),
		"session/recall_context": json.RawMessage(contextBody),
		"session/recall_quote":   json.RawMessage(quoteBody),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	// GET /api/sessions/{id}/recall?q=&cursor=
	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/recall?q=my+phrase&cursor=cur-1", nil, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != recallBody {
		t.Fatalf("recall route: %d %s", rec.Code, rec.Body.String())
	}
	// POST /api/sessions/{id}/recall/context
	rec = doReq(t, s, http.MethodPost, "/api/sessions/s-1/recall/context", map[string]any{
		"ref":      map[string]any{"sessionId": "s-1", "turnSeq": 1, "role": "user", "createdAt": "2026-12-21T10:00:00Z", "live": true},
		"loadMore": "after",
	}, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != contextBody {
		t.Fatalf("recall context route: %d %s", rec.Code, rec.Body.String())
	}
	// POST /api/sessions/{id}/recall/quote
	rec = doReq(t, s, http.MethodPost, "/api/sessions/s-1/recall/quote", map[string]any{
		"refs":          []map[string]any{{"sessionId": "s-1", "turnSeq": 1, "role": "user", "createdAt": "2026-12-21T10:00:00Z", "live": true}},
		"existingDraft": "draft",
	}, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != quoteBody {
		t.Fatalf("recall quote route: %d %s", rec.Code, rec.Body.String())
	}

	tr.mu.Lock()
	seen := map[string]string{}
	for _, f := range tr.seen {
		seen[f.method] = f.params
	}
	tr.mu.Unlock()
	if p := seen["session/recall"]; !strings.Contains(p, `"sessionId":"s-1"`) || !strings.Contains(p, `"query":"my phrase"`) || !strings.Contains(p, `"cursor":"cur-1"`) {
		t.Errorf("session/recall params = %s", p)
	}
	if p := seen["session/recall_context"]; !strings.Contains(p, `"sessionId":"s-1"`) || !strings.Contains(p, `"loadMore":"after"`) || !strings.Contains(p, `"ref"`) {
		t.Errorf("session/recall_context params = %s", p)
	}
	if p := seen["session/recall_quote"]; !strings.Contains(p, `"sessionId":"s-1"`) || !strings.Contains(p, `"existingDraft":"draft"`) || !strings.Contains(p, `"refs"`) {
		t.Errorf("session/recall_quote params = %s", p)
	}

	// An empty or whitespace q answers 400 and calls the child at all.
	before := len(tr.seen)
	for _, q := range []string{"", "   "} {
		rec = doReq(t, s, http.MethodGet, "/api/sessions/s-1/recall?q="+strings.ReplaceAll(q, " ", "%20"), nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("recall route with q=%q: status %d, want 400", q, rec.Code)
		}
	}
	tr.mu.Lock()
	after := len(tr.seen)
	tr.mu.Unlock()
	if after != before {
		t.Errorf("an empty q called the child %d times", after-before)
	}

	// The unsupported-child mapping still applies.
	s, reg, _, _ = newTestServer(t, &captureTransport{errs: map[string]*rpcError{
		"session/recall": {Code: -32601, Message: "method not found"},
	}})
	reg.track("s-1", AgentPath("/tmp/work"))
	rec = doReq(t, s, http.MethodGet, "/api/sessions/s-1/recall?q=phrase", nil, nil)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "recall_unsupported") {
		t.Fatalf("unsupported: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodGet, "/api/sessions/nope/recall?q=phrase", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session: %d %s", rec.Code, rec.Body.String())
	}
}

const testRosterResult = `{"roles":[{"role":"implementer","preset":"fast","model":"m"}]}`

func TestSessionRosterRoute(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     string
		rpcErr *rpcError
		status int
		body   string
	}{
		{"passthrough", "s-1", nil, http.StatusOK, testRosterResult},
		{"unknown", "nope", nil, http.StatusNotFound, `{"error":"bridge: unknown session"}`},
		{"unsupported", "s-1", &rpcError{Code: -32601, Message: "method not found"}, http.StatusNotImplemented, `{"error":"roster_unsupported"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ct := &captureTransport{results: map[string]json.RawMessage{"session/agents_roster": json.RawMessage(testRosterResult)}}
			if tc.rpcErr != nil {
				ct.errs = map[string]*rpcError{"session/agents_roster": tc.rpcErr}
			}
			s, reg, _, _ := newTestServer(t, ct)
			reg.track("s-1", AgentPath("/tmp/work"))
			rec := doReq(t, s, http.MethodGet, "/api/sessions/"+tc.id+"/roster", nil, nil)
			if rec.Code != tc.status || strings.TrimSpace(rec.Body.String()) != tc.body {
				t.Fatalf("response = %d %s, want %d %s", rec.Code, rec.Body.String(), tc.status, tc.body)
			}
		})
	}
}

// TestAccessRouteReadsFullState pins the authoritative read: GET /access
// proxies session/access_state and returns every field, including an explicit
// false, so a client never has to infer privileges from defaults.
func TestAccessRouteReadsFullState(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/access_state": json.RawMessage(`{"mode":"act","auto":true,"system_access":false,"access_revision":9}`),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/access", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var st AccessState
	decodeBody(t, rec, &st)
	if want := (AccessState{Mode: "act", Auto: true, System: false, Revision: 9}); st != want {
		t.Fatalf("state = %+v, want %+v", st, want)
	}
	body := rec.Body.String()
	for _, want := range []string{`"mode":"act"`, `"auto":true`, `"system_access":false`, `"access_revision":9`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s missing %s", body, want)
		}
	}

	// An untracked session is a 404, not an empty state.
	if rec := doReq(t, s, http.MethodGet, "/api/sessions/nope/access", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session: status = %d, want 404", rec.Code)
	}
}

// TestAccessRouteForwardsPatch pins the write half of the route: a valid
// atomic patch reaches session/set_mode with its explicit false intact, and
// the response is the full committed state.
func TestAccessRouteForwardsPatch(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/set_mode": json.RawMessage(`{"mode":"act","auto":false,"system_access":false,"access_revision":5}`),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPatch, "/api/sessions/s-1/access", map[string]any{"auto": false}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var st AccessState
	decodeBody(t, rec, &st)
	if want := (AccessState{Mode: "act", Auto: false, System: false, Revision: 5}); st != want {
		t.Fatalf("state = %+v, want %+v", st, want)
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()
	var frame capturedFrame
	for _, f := range tr.seen {
		if f.method == "session/set_mode" {
			frame = f
		}
	}
	if frame.method == "" {
		t.Fatalf("no session/set_mode frame; got %+v", tr.seen)
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(frame.params), &params); err != nil {
		t.Fatalf("decode set_mode params %s: %v", frame.params, err)
	}
	if v, ok := params["auto"]; !ok || v != false {
		t.Fatalf("auto = %#v (present %v) in %s; an explicit false must be forwarded", v, ok, frame.params)
	}
}

// TestAccessRouteRejectsNullPatch pins strict client-side validation: a null,
// unknown, wrong-typed or empty patch is rejected before it is forwarded, so a
// client that misspells a field is never told its patch was applied.
func TestAccessRouteRejectsNullPatch(t *testing.T) {
	tr := &captureTransport{}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	for _, tc := range []struct{ name, body string }{
		{"null", `null`},
		{"empty object", `{}`},
		{"unknown field", `{"mode":"act","yolo":true}`},
		{"null field", `{"auto":null}`},
		{"wrong type", `{"system_access":"yes"}`},
		{"unknown mode", `{"mode":"yolo"}`},
		{"array", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := testJSONRequest(http.MethodPatch, "/api/sessions/s-1/access", tc.body)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
		})
	}

	// Nothing was forwarded: a rejected patch must not reach the agent.
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, f := range tr.seen {
		if f.method == "session/set_mode" {
			t.Fatalf("rejected patch was forwarded: %s", f.params)
		}
	}
}

// subagentFrames returns every frame the fake child received for one method.
func subagentFrames(t *testing.T, tr *captureTransport, method string) []capturedFrame {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []capturedFrame
	for _, f := range tr.seen {
		if f.method == method {
			out = append(out, f)
		}
	}
	return out
}

// silentTransport answers every method but one, which it receives and never
// answers: what the bridge sees when the child died, or lost the reply, after
// taking the request. sent counts what it took, since a swallowed frame never
// reaches the fake child's recorder.
type silentTransport struct {
	*captureTransport
	method string
	sent   *atomic.Int64
}

func (s silentTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	stdin, stdout, stderr, err := s.captureTransport.Open()
	if err != nil {
		return nil, nil, nil, err
	}
	return silentWriter{next: stdin, method: s.method, sent: s.sent}, stdout, stderr, nil
}

type silentWriter struct {
	next   io.WriteCloser
	method string
	sent   *atomic.Int64
}

func (w silentWriter) Write(p []byte) (int, error) {
	var frame struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(bytes.TrimSpace(p), &frame) == nil && frame.Method == w.method {
		// Taken, never answered: the frame is not forwarded to the fake child.
		w.sent.Add(1)
		return len(p), nil
	}
	return w.next.Write(p)
}

func (w silentWriter) Close() error { return w.next.Close() }

// TestSubagentSteerRouteForwards pins the route's shape: the session and the
// child come from the URL, the body carries only the request and its text, the
// forwarded frame names the owning session, and the answer is the session's
// acceptance — never a claim that the child read it.
func TestSubagentSteerRouteForwards(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/subagent_steer": json.RawMessage(`{"requestId":"req-1","status":"accepted"}`),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/subagents/7/steer",
		map[string]any{"requestId": "req-1", "message": "wrap up and report"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		RequestID string `json:"requestId"`
		Status    string `json:"status"`
	}
	decodeBody(t, rec, &out)
	if out.RequestID != "req-1" || out.Status != "accepted" {
		t.Fatalf("result = %+v, want request req-1 accepted", out)
	}
	// Acceptance is not consumption: the body says no more than the session did.
	if body := rec.Body.String(); strings.Contains(body, "consumed") || strings.Contains(body, "applied") {
		t.Fatalf("body %s claims delivery or consumption", body)
	}

	frames := subagentFrames(t, tr, "session/subagent_steer")
	if len(frames) != 1 {
		t.Fatalf("session/subagent_steer frames = %d, want 1", len(frames))
	}
	var params struct {
		SessionID  string `json:"sessionId"`
		SubagentID int64  `json:"subagentId"`
		RequestID  string `json:"requestId"`
		Message    string `json:"message"`
	}
	if err := json.Unmarshal([]byte(frames[0].params), &params); err != nil {
		t.Fatalf("decode params %s: %v", frames[0].params, err)
	}
	if params.SessionID != "s-1" || params.SubagentID != 7 || params.RequestID != "req-1" || params.Message != "wrap up and report" {
		t.Fatalf("params = %+v, want the route's session and child with the body's request", params)
	}
}

// TestSubagentCancelRouteUsesTheExistingControl pins the cancel half: it is a
// route onto session/subagent_cancel, not a second cancellation mechanism, and
// its answer is an acknowledgement rather than a stopped child.
func TestSubagentCancelRouteUsesTheExistingControl(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/subagent_cancel": json.RawMessage(`{"cancelled":true}`),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/subagents/3/cancel", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Cancelled bool `json:"cancelled"`
	}
	decodeBody(t, rec, &out)
	if !out.Cancelled {
		t.Fatalf("cancelled = false, want the session's acknowledgement")
	}

	frames := subagentFrames(t, tr, "session/subagent_cancel")
	if len(frames) != 1 {
		t.Fatalf("session/subagent_cancel frames = %d, want 1", len(frames))
	}
	var params struct {
		SessionID  string `json:"sessionId"`
		SubagentID int64  `json:"subagentId"`
	}
	if err := json.Unmarshal([]byte(frames[0].params), &params); err != nil {
		t.Fatalf("decode params %s: %v", frames[0].params, err)
	}
	if params.SessionID != "s-1" || params.SubagentID != 3 {
		t.Fatalf("params = %+v, want s-1's child 3", params)
	}

	// No turn-level cancel rides along: the child's stop is the only one asked
	// for, through the one control that exists for it.
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, f := range tr.seen {
		if strings.Contains(f.method, "cancel") && f.method != "session/subagent_cancel" {
			t.Fatalf("cancel route sent %s: a second cancellation mechanism", f.method)
		}
	}
}

// TestSubagentRoutesRejectMalformedIDs keeps a typo out of the agent: a child
// ID that is not a positive integer, or a body missing its request or text, is
// refused here and never forwarded.
func TestSubagentRoutesRejectMalformedIDs(t *testing.T) {
	s, reg, _, _ := newTestServer(t, &captureTransport{})
	reg.track("s-1", AgentPath("/tmp/work"))

	for _, tc := range []struct{ name, path, body, code string }{
		{"child id is not a number", "/api/sessions/s-1/subagents/child-1/steer", `{"requestId":"r","message":"hi"}`, "invalid"},
		{"child id is zero", "/api/sessions/s-1/subagents/0/steer", `{"requestId":"r","message":"hi"}`, "invalid"},
		{"child id is negative", "/api/sessions/s-1/subagents/-2/steer", `{"requestId":"r","message":"hi"}`, "invalid"},
		{"child id is fractional", "/api/sessions/s-1/subagents/1.5/steer", `{"requestId":"r","message":"hi"}`, "invalid"},
		{"cancel child id is not a number", "/api/sessions/s-1/subagents/child-1/cancel", ``, "invalid"},
		{"missing request id", "/api/sessions/s-1/subagents/1/steer", `{"message":"hi"}`, "invalid"},
		{"blank request id", "/api/sessions/s-1/subagents/1/steer", `{"requestId":"  ","message":"hi"}`, "invalid"},
		{"missing message", "/api/sessions/s-1/subagents/1/steer", `{"requestId":"r"}`, "invalid"},
		{"blank message", "/api/sessions/s-1/subagents/1/steer", `{"requestId":"r","message":"  "}`, "invalid"},
		// A body that is not one JSON value is refused by the decoder itself.
		{"trailing value", "/api/sessions/s-1/subagents/1/steer", `{"requestId":"r","message":"hi"}{}`, ""},
		{"null body", "/api/sessions/s-1/subagents/1/steer", `null`, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := testJSONRequest(http.MethodPost, tc.path, tc.body)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
			}
			if tc.code == "" {
				return
			}
			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			decodeBody(t, rec, &body)
			if body.Code != tc.code {
				t.Fatalf("code = %q, want %q (body %s)", body.Code, tc.code, rec.Body.String())
			}
		})
	}
}

// TestSubagentRoutesAreAuthorizedAndSessionScoped pins the two refusals around
// the controls — no token, no such session — and the rule that makes a child ID
// safe to route on: it is session-local, so two sessions holding child 1 each
// reach only their own.
func TestSubagentRoutesAreAuthorizedAndSessionScoped(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/subagent_steer":  json.RawMessage(`{"requestId":"r","status":"accepted"}`),
		"session/subagent_cancel": json.RawMessage(`{"cancelled":true}`),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/one"))
	reg.track("s-2", AgentPath("/tmp/two"))
	auth := map[string]string{"Authorization": "Bearer tok"}

	// A session this bridge does not serve: 404, with nothing forwarded.
	rec := doReq(t, s, http.MethodPost, "/api/sessions/nope/subagents/1/steer",
		map[string]any{"requestId": "r", "message": "hi"}, auth)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session: status = %d, want 404 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	decodeBody(t, rec, &body)
	if body.Code != "unknown_session" {
		t.Fatalf("unknown session code = %q, want unknown_session", body.Code)
	}
	if got := len(subagentFrames(t, tr, "session/subagent_steer")); got != 0 {
		t.Fatalf("refused requests were forwarded: %d frames", got)
	}

	// Two sessions, the same child ID: each request reaches its own session.
	for _, session := range []string{"s-1", "s-2"} {
		rec := doReq(t, s, http.MethodPost, "/api/sessions/"+session+"/subagents/1/steer",
			map[string]any{"requestId": "req-" + session, "message": "hi"}, auth)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (body %s)", session, rec.Code, rec.Body.String())
		}
	}
	frames := subagentFrames(t, tr, "session/subagent_steer")
	if len(frames) != 2 {
		t.Fatalf("session/subagent_steer frames = %d, want 2", len(frames))
	}
	for i, session := range []string{"s-1", "s-2"} {
		var params struct {
			SessionID  string `json:"sessionId"`
			SubagentID int64  `json:"subagentId"`
			RequestID  string `json:"requestId"`
		}
		if err := json.Unmarshal([]byte(frames[i].params), &params); err != nil {
			t.Fatalf("decode params %s: %v", frames[i].params, err)
		}
		if params.SessionID != session || params.SubagentID != 1 || params.RequestID != "req-"+session {
			t.Fatalf("frame %d = %+v, want child 1 of %s carrying its own request", i, params, session)
		}
	}
}

// TestSubagentSteerUnsupportedIsNotAConflict pins an older agent's answer: a
// missing session/subagent_steer is 501 unsupported, never the session's 409.
func TestSubagentSteerUnsupportedIsNotAConflict(t *testing.T) {
	tr := &captureTransport{errs: map[string]*rpcError{
		"session/subagent_steer": {Code: rpcMethodNotFound, Message: "method not found: session/subagent_steer"},
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/subagents/9/steer",
		map[string]any{"requestId": "req-1", "message": "hi"}, nil)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	decodeBody(t, rec, &body)
	if body.Code != "unsupported" {
		t.Fatalf("code = %q, want unsupported", body.Code)
	}
	if !strings.Contains(body.Error, "subagent_steer") {
		t.Fatalf("error = %q, want the method named as unsupported", body.Error)
	}
}

// TestSubagentSteerRefusalsAreDistinct pins the session's own refusals: a
// request ID reused for something else is a conflict, a child that is unknown
// or no longer live is an unknown delivery, and anything the bridge does not
// recognise stays a plain refusal instead of being guessed into a conflict.
func TestSubagentSteerRefusalsAreDistinct(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
		status  int
		code    string
	}{
		{
			"reused request id",
			`session: subagent steer request "req-1" was already used for a different child or instruction`,
			http.StatusConflict, "conflict",
		},
		{
			"unknown child",
			`session: unknown subagent id 9`,
			http.StatusNotFound, "unknown_delivery",
		},
		{
			"finished child",
			`session: subagent 9 is no longer running; a message cannot reach a finished subagent`,
			http.StatusNotFound, "unknown_delivery",
		},
		{
			"child with no live session",
			`session: subagent 9 has no live session to steer`,
			http.StatusNotFound, "unknown_delivery",
		},
		{
			"unrecognised refusal",
			`session: this session refuses for its own reason`,
			http.StatusConflict, "refused",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &captureTransport{errs: map[string]*rpcError{
				"session/subagent_steer": {Code: rpcServerError, Message: tc.message},
			}}
			s, reg, _, _ := newTestServer(t, tr)
			reg.track("s-1", AgentPath("/tmp/work"))

			rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/subagents/9/steer",
				map[string]any{"requestId": "req-1", "message": "hi"}, nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body.String())
			}
			var body struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			decodeBody(t, rec, &body)
			if body.Code != tc.code {
				t.Fatalf("code = %q, want %q", body.Code, tc.code)
			}
			if body.Error != tc.message {
				t.Fatalf("error = %q, want the session's own sentence %q", body.Error, tc.message)
			}
		})
	}
}

// TestSubagentSteerLostReplyIsConnectionLoss pins the one outcome a retry must
// treat differently: the request reached the child and no answer came back, so
// whether it was accepted is unknown and the answer says so.
func TestSubagentSteerLostReplyIsConnectionLoss(t *testing.T) {
	var sent atomic.Int64
	tr := silentTransport{captureTransport: &captureTransport{}, method: "session/subagent_steer", sent: &sent}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req := testJSONRequest(http.MethodPost, "/api/sessions/s-1/subagents/5/steer",
		`{"requestId":"req-1","message":"wrap up"}`).WithContext(ctx)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	decodeBody(t, rec, &body)
	if body.Code != "connection_lost" {
		t.Fatalf("code = %q, want connection_lost", body.Code)
	}
	// The frame was written, which is exactly why the outcome is unknown.
	if got := sent.Load(); got != 1 {
		t.Fatalf("swallowed frames = %d, want the request to have been sent once", got)
	}
}

// TestSubagentSteerWithoutAnAcceptanceIsNotSuccess pins a reply that arrives
// but carries no acceptance: it is not reported as one.
func TestSubagentSteerWithoutAnAcceptanceIsNotSuccess(t *testing.T) {
	// The fake child's default answer to an unknown method is an empty object.
	s, reg, _, _ := newTestServer(t, &captureTransport{})
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/subagents/5/steer",
		map[string]any{"requestId": "req-1", "message": "wrap up"}, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
	}
	decodeBody(t, rec, &body)
	if body.Code != "connection_lost" {
		t.Fatalf("code = %q, want connection_lost", body.Code)
	}
}

// ---------------------------------------------------------------------------
// Receipted sends: an ordinary prompt or steer admitted under a request ID and
// answered afterwards (remote Studio F12, plan 3 task 3).

// postConcurrently issues every request at once and answers the responses in
// order, so a test races two clients on one session deterministically. Every
// request is built first: nothing in a goroutine touches *testing.T.
func postConcurrently(s *Server, method, path string, bodies ...any) []*httptest.ResponseRecorder {
	reqs := make([]*http.Request, len(bodies))
	recs := make([]*httptest.ResponseRecorder, len(bodies))
	for i, body := range bodies {
		data, err := json.Marshal(body)
		if err != nil {
			panic(err)
		}
		reqs[i] = testJSONRequest(method, path, string(data))
		recs[i] = httptest.NewRecorder()
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range reqs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			s.ServeHTTP(recs[i], reqs[i])
		}(i)
	}
	close(start)
	wg.Wait()
	return recs
}

// promptsSeen counts the session/prompt frames the fake child actually
// received, which is how a test says how many turns a bridge started.
func promptsSeen(c *Child) int {
	return strings.Count(c.StderrLog(), "helper saw request session/prompt")
}

// steersSeen counts the session/steer frames a capture transport received.
func steersSeen(tr *captureTransport) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, f := range tr.seen {
		if f.method == "session/steer" {
			n++
		}
	}
	return n
}

// receiptOf reads one send's receipt through the lookup route a reconnecting
// client uses.
func receiptOf(t *testing.T, s *Server, session string, op contract.SendOperation, requestID string) (contract.SendReceipt, int) {
	t.Helper()
	rec := doReq(t, s, http.MethodGet,
		"/api/sessions/"+session+"/receipts?operation="+string(op)+"&requestId="+requestID, nil, nil)
	if rec.Code != http.StatusOK {
		return contract.SendReceipt{}, rec.Code
	}
	var out contract.SendReceipt
	decodeBody(t, rec, &out)
	return out, rec.Code
}

// waitForReceiptState waits for one send to reach want and answers it.
func waitForReceiptState(t *testing.T, s *Server, session string, op contract.SendOperation, requestID string, want contract.SendReceiptState) contract.SendReceipt {
	t.Helper()
	var got contract.SendReceipt
	waitFor(t, 3*time.Second, "receipt "+requestID+" to reach "+string(want), func() bool {
		rec, code := receiptOf(t, s, session, op, requestID)
		if code != http.StatusOK || rec.State != want {
			return false
		}
		got = rec
		return true
	})
	return got
}

// seedSend leaves one send in dir as a previous process of the daemon would
// have left it, so a test can restart the bridge over it.
func seedSend(t *testing.T, dir string, want contract.SendReceipt) {
	t.Helper()
	store := newSendReceipts(dir)
	if _, created, err := store.admit(want.SessionID, want.Operation, want.RequestID, want.Fingerprint, want.Actor); err != nil || !created {
		t.Fatalf("seed send: created=%v err=%v", created, err)
	}
	if want.State == contract.SendAccepted {
		return
	}
	if err := store.mark(want.SessionID, want.Operation, want.RequestID, want.State, want.Reason, want.StopReason, want.Runtime); err != nil {
		t.Fatalf("seed send state: %v", err)
	}
}

// TestTwoClientsRacingAnIdleSessionAdmitOneSend: two devices pressing Send at
// the same moment on one idle session produce one turn, and the second is told
// the turn is taken rather than starting a second one beside it.
func TestTwoClientsRacingAnIdleSessionAdmitOneSend(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	recs := postConcurrently(s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": "from the laptop", "requestId": "laptop-1"},
		map[string]string{"text": "from the phone", "requestId": "phone-1"})

	accepted, refused := 0, 0
	for _, rec := range recs {
		switch rec.Code {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			refused++
			var body struct {
				Code string `json:"code"`
			}
			decodeBody(t, rec, &body)
			if body.Code != sendCodeTurnInFlight {
				t.Errorf("refusal code = %q, want %q", body.Code, sendCodeTurnInFlight)
			}
		default:
			t.Errorf("unexpected status %d: %s", rec.Code, rec.Body.String())
		}
	}
	if accepted != 1 || refused != 1 {
		t.Fatalf("accepted = %d, refused = %d, want one of each", accepted, refused)
	}

	waitFor(t, 3*time.Second, "the admitted turn to be dispatched", func() bool {
		return promptsSeen(c) == 1
	})
	if got := promptsSeen(c); got != 1 {
		t.Fatalf("the child received %d session/prompt frames, want 1", got)
	}
}

// TestOneRequestIDAdmitsOneSendAcrossADroppedAnswer: the answer never reaches
// the caller, so it retries under the same request ID. The retry resolves the
// send already made instead of starting a second turn.
func TestOneRequestIDAdmitsOneSendAcrossADroppedAnswer(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	// Both submissions carry one request ID: the second is the retry whose
	// first answer was lost.
	recs := postConcurrently(s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": "fix the login bug", "requestId": "req-lost"},
		map[string]string{"text": "fix the login bug", "requestId": "req-lost"})

	for i, rec := range recs {
		if rec.Code != http.StatusAccepted {
			t.Fatalf("submission %d: status = %d, want 202 (body %s)", i, rec.Code, rec.Body.String())
		}
		var answer contract.SendAnswer
		decodeBody(t, rec, &answer)
		if answer.Receipt.RequestID != "req-lost" {
			t.Fatalf("submission %d answered request id %q", i, answer.Receipt.RequestID)
		}
	}

	done := waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "req-lost", contract.SendCompleted)
	if done.StopReason != "end_turn" {
		t.Errorf("stopReason = %q, want end_turn", done.StopReason)
	}
	if done.Runtime != runtimePrompt {
		t.Errorf("runtime = %q, want %q", done.Runtime, runtimePrompt)
	}
	if got := promptsSeen(c); got != 1 {
		t.Fatalf("the child received %d session/prompt frames, want exactly one", got)
	}
}

// TestARepeatAfterCompletionReplaysTheReceipt: once the turn has ended, the
// same request ID answers the recorded outcome and dispatches nothing.
func TestARepeatAfterCompletionReplaysTheReceipt(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	body := map[string]string{"text": "run the tests", "requestId": "req-done"}
	first := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", body, nil)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first send: status = %d, want 202", first.Code)
	}
	waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "req-done", contract.SendCompleted)

	replay := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", body, nil)
	if replay.Code != http.StatusOK {
		t.Fatalf("replay: status = %d, want 200 (body %s)", replay.Code, replay.Body.String())
	}
	var answer contract.SendAnswer
	decodeBody(t, replay, &answer)
	if !answer.Replay {
		t.Error("a repeated request ID did not report itself as a replay")
	}
	if answer.Receipt.State != contract.SendCompleted || answer.Receipt.StopReason != "end_turn" {
		t.Errorf("replay answered %+v, want the recorded completed turn", answer.Receipt)
	}
	if got := promptsSeen(c); got != 1 {
		t.Fatalf("the child received %d session/prompt frames, want 1", got)
	}
}

// TestOneRequestIDWithDifferentTextIsAConflict: one ID means one send, so
// reusing it for other text is refused rather than sent again.
func TestOneRequestIDWithDifferentTextIsAConflict(t *testing.T) {
	s, r, _, c := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": "the first text", "requestId": "req-conflict"}, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("first send: status = %d, want 202", rec.Code)
	}
	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": "a different text", "requestId": "req-conflict"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("changed text: status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Code    string               `json:"code"`
		Receipt contract.SendReceipt `json:"receipt"`
	}
	decodeBody(t, rec, &body)
	if body.Code != sendCodeConflict {
		t.Errorf("code = %q, want %q", body.Code, sendCodeConflict)
	}
	if body.Receipt.RequestID != "req-conflict" {
		t.Errorf("the conflict answered request id %q", body.Receipt.RequestID)
	}
	waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "req-conflict", contract.SendCompleted)
	if got := promptsSeen(c); got != 1 {
		t.Fatalf("the child received %d session/prompt frames, want 1", got)
	}
}

// TestARestartBetweenAdmissionAndDispatchResumesOnce: the daemon recorded the
// admission and died before dispatching it. Nothing reached the agent, which is
// provable — the dispatch mark is written before the hand-off — so the retry
// under the same request ID makes the send's one dispatch.
func TestARestartBetweenAdmissionAndDispatchResumesOnce(t *testing.T) {
	dir := t.TempDir()
	const text = "fix the login bug"
	seedSend(t, dir, contract.SendReceipt{
		SessionID:   "s-1",
		Operation:   contract.SendOperationPrompt,
		RequestID:   "req-restart",
		Fingerprint: sendFingerprint(contract.SendOperationPrompt, contract.PromptRequest{Text: text}),
		State:       contract.SendAccepted,
	})

	s, r, _, c := newTestServer(t)
	s.receipts = newSendReceipts(dir)
	r.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": text, "requestId": "req-restart"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("resumed send: status = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}
	var answer contract.SendAnswer
	decodeBody(t, rec, &answer)
	if !answer.Replay {
		t.Error("the resumed send did not report itself as a replay")
	}
	waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "req-restart", contract.SendCompleted)
	if got := promptsSeen(c); got != 1 {
		t.Fatalf("the child received %d session/prompt frames, want exactly one dispatch", got)
	}
}

// TestARestartAfterDispatchIsUnknown: the daemon died after recording the
// hand-off, so whether the agent took the send cannot be proved. The bridge
// says so rather than retrying blind or claiming delivery.
func TestARestartAfterDispatchIsUnknown(t *testing.T) {
	dir := t.TempDir()
	const text = "fix the login bug"
	seedSend(t, dir, contract.SendReceipt{
		SessionID:   "s-1",
		Operation:   contract.SendOperationPrompt,
		RequestID:   "req-unproved",
		Fingerprint: sendFingerprint(contract.SendOperationPrompt, contract.PromptRequest{Text: text}),
		State:       contract.SendDispatched,
	})

	s, r, _, c := newTestServer(t)
	s.receipts = newSendReceipts(dir)
	r.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": text, "requestId": "req-unproved"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("retry of an unproved send: status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Code    string               `json:"code"`
		Receipt contract.SendReceipt `json:"receipt"`
	}
	decodeBody(t, rec, &body)
	if body.Code != sendCodeUnknown {
		t.Errorf("code = %q, want %q", body.Code, sendCodeUnknown)
	}
	if body.Receipt.State != contract.SendUnknown {
		t.Errorf("state = %q, want unknown", body.Receipt.State)
	}
	if body.Receipt.Reason == "" {
		t.Error("an unknown outcome was reported with no reason")
	}
	// Give the dispatch goroutine a moment it must not use.
	time.Sleep(50 * time.Millisecond)
	if got := promptsSeen(c); got != 0 {
		t.Fatalf("the child received %d session/prompt frames, want none: an unproved send is not retried", got)
	}
}

// TestASteerWhoseTurnEndedIsRefused: a steer admitted as the turn completes is
// answered by the agent with a refusal, and that refusal is the receipt — a
// retry replays it instead of queueing the instruction a second time.
func TestASteerWhoseTurnEndedIsRefused(t *testing.T) {
	tr := &captureTransport{
		results: map[string]json.RawMessage{"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`)},
		errs: map[string]*rpcError{
			"session/steer": {Code: rpcServerError, Message: "session s-1 has no active turn; send session/prompt instead"},
		},
	}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	body := map[string]string{"text": "actually, use the store", "requestId": "steer-crossing"}
	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/steer", body, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("refused steer: status = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	var refused struct {
		Code    string               `json:"code"`
		Receipt contract.SendReceipt `json:"receipt"`
	}
	decodeBody(t, rec, &refused)
	if refused.Code != sendCodeRefused {
		t.Errorf("code = %q, want %q", refused.Code, sendCodeRefused)
	}
	if refused.Receipt.State != contract.SendRefused || refused.Receipt.Operation != contract.SendOperationSteer {
		t.Errorf("receipt = %+v, want a refused steer", refused.Receipt)
	}

	// The retry replays the refusal: nothing is applied twice.
	again := doReq(t, s, http.MethodPost, "/api/sessions/s-1/steer", body, nil)
	if again.Code != http.StatusConflict {
		t.Fatalf("replayed steer: status = %d, want 409", again.Code)
	}
	var replayed struct {
		Code    string               `json:"code"`
		Receipt contract.SendReceipt `json:"receipt"`
	}
	decodeBody(t, again, &replayed)
	if replayed.Receipt.State != contract.SendRefused {
		t.Errorf("replayed state = %q, want refused", replayed.Receipt.State)
	}
	if got := steersSeen(tr); got != 1 {
		t.Fatalf("the agent received %d session/steer frames, want exactly one", got)
	}
}

// TestASendWithoutARequestIDKeepsItsOldAnswer: every existing client omits the
// ID, and the answers it has always received are unchanged.
func TestASendWithoutARequestIDKeepsItsOldAnswer(t *testing.T) {
	s, r, _, _ := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	prompt := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", map[string]string{"text": "hello"}, nil)
	if prompt.Code != http.StatusAccepted {
		t.Fatalf("prompt: status = %d, want 202", prompt.Code)
	}
	if got := strings.TrimSpace(prompt.Body.String()); got != `{"status":"started"}` {
		t.Errorf("prompt body = %s, want {\"status\":\"started\"}", got)
	}
	waitFor(t, 3*time.Second, "turn end", func() bool { return !r.Sessions()["s-1"].Busy })

	steer := doReq(t, s, http.MethodPost, "/api/sessions/s-1/steer", map[string]string{"text": "keep going"}, nil)
	if steer.Code != http.StatusOK {
		t.Fatalf("steer: status = %d, want 200", steer.Code)
	}
	if got := strings.TrimSpace(steer.Body.String()); got != `{"status":"steered"}` {
		t.Errorf("steer body = %s, want {\"status\":\"steered\"}", got)
	}
}

// TestReceiptLookupIsScopedToSessionAndOperation: the receipt a reconnect reads
// is the one send's, and a prompt and a steer sharing a request ID do not
// answer for each other.
func TestReceiptLookupIsScopedToSessionAndOperation(t *testing.T) {
	s, r, _, _ := newTestServer(t)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": "hello", "requestId": "shared-id"}, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("prompt: status = %d, want 202", rec.Code)
	}
	waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "shared-id", contract.SendCompleted)

	if _, code := receiptOf(t, s, "s-1", contract.SendOperationSteer, "shared-id"); code != http.StatusNotFound {
		t.Errorf("a steer receipt for a prompt's request id answered %d, want 404", code)
	}
	if _, code := receiptOf(t, s, "s-1", contract.SendOperationPrompt, "never-sent"); code != http.StatusNotFound {
		t.Errorf("an unknown request id answered %d, want 404", code)
	}
	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/receipts?operation=prompt&requestId=shared-id", nil, nil)
	var absent struct {
		Code string `json:"code"`
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("lookup: status = %d, want 200", rec.Code)
	}
	rec = doReq(t, s, http.MethodGet, "/api/sessions/s-1/receipts?operation=prompt", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a lookup naming no request id answered %d, want 400", rec.Code)
	}
	decodeBody(t, rec, &absent)
	if absent.Code == "" {
		t.Error("a lookup naming no request id answered no code")
	}
}

// TestARecordedSendKeepsItsTextPrivate: a receipt carries the payload's
// fingerprint, never the text the operator typed.
func TestARecordedSendKeepsItsTextPrivate(t *testing.T) {
	dir := t.TempDir()
	s, r, _, _ := newTestServer(t)
	s.receipts = newSendReceipts(dir)
	ctx, cancel := testContext(t)
	defer cancel()
	if _, err := r.New(ctx, AgentPath("/tmp/work"), ""); err != nil {
		t.Fatalf("New: %v", err)
	}

	const secret = "the API key is hunter2"
	if rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt",
		map[string]string{"text": secret, "requestId": "req-private"}, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("prompt: status = %d, want 202", rec.Code)
	}
	waitForReceiptState(t, s, "s-1", contract.SendOperationPrompt, "req-private", contract.SendCompleted)

	stored, err := os.ReadFile(filepath.Join(dir, sendReceiptsName))
	if err != nil {
		t.Fatalf("read the receipts document: %v", err)
	}
	if bytes.Contains(stored, []byte(secret)) {
		t.Error("the receipts document holds the text the operator sent")
	}
	if !bytes.Contains(stored, []byte("req-private")) {
		t.Error("the receipts document does not hold the request id")
	}
}
