package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// hooksAgentServer builds a fleet whose agent alias "agent-1" resolves to
// session "s-1" on a scripted child. The returned fake records every frame
// the bridge sends.
func hooksAgentServer(t *testing.T) (*Server, *Fleet, *fakeAgent) {
	t.Helper()
	f := testFleet(t)
	fake := newFakeAgent()
	child := &Child{Transport: fake}
	if err := child.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(child.Stop)
	root := t.TempDir()
	reg := NewRegistry(child)
	reg.track("s-1", AgentPath(root))
	log := newBootEventLog()
	Attach(log, child, reg)
	f.mu.Lock()
	f.runtimes["agent-1"] = &agentRuntime{
		id: "agent-1", root: root, child: child, reg: reg, log: log, sessionID: "s-1",
	}
	f.mu.Unlock()
	s := NewServer(f)
	// Owner actions reach a network listener only when provisioning enabled
	// the owner action, as project trust does.
	s.SetTrustOwnerAction(true)
	return s, f, fake
}

// TestAgentHooksForward: every management action reaches the owning session
// once, under the resolved session id rather than a body-supplied one, with a
// typed request carrying nothing from the body that is not part of it, and
// the agent's reply (a blocked completion included) comes back unchanged.
func TestAgentHooksForward(t *testing.T) {
	s, _, fake := hooksAgentServer(t)
	reply := map[string]any{
		"enabled":          true,
		"maxContinuations": 1,
		"blockedCompletion": map[string]any{
			"turnId": "turn-4", "cause": "hook blocked completion", "draft": "DRAFT",
			"failed":       []any{map[string]any{"source": "project", "id": "fmt", "fingerprint": "fp-1"}},
			"changesKnown": true,
			"canRetry":     true,
		},
	}
	fake.results["session/hooks"] = reply

	actions := []string{"list", "inspect", "validate", "save", "toggle", "review", "preview", "test", "activity", "retry"}
	for _, action := range actions {
		rec := doReq(t, s, http.MethodPost, "/api/agents/agent-1/hooks", map[string]any{
			"action": action, "source": "project", "id": "fmt",
			// These are never accepted from the body.
			"sessionId": "spoofed", "root": "/etc", "workDir": "/tmp",
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: code = %d %s", action, rec.Code, rec.Body)
		}
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: decode: %v", action, err)
		}
		var want map[string]any
		raw, _ := json.Marshal(reply)
		_ = json.Unmarshal(raw, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: reply = %s, want blocked reply unchanged", action, rec.Body)
		}
	}

	calls := fake.calls("session/hooks")
	if len(calls) != len(actions) {
		t.Fatalf("session/hooks called %d times, want %d", len(calls), len(actions))
	}
	for i, params := range calls {
		var p struct {
			SessionID string          `json:"sessionId"`
			Request   json.RawMessage `json:"request"`
		}
		if err := json.Unmarshal([]byte(params), &p); err != nil {
			t.Fatalf("call %d params: %v (%s)", i, err, params)
		}
		if p.SessionID != "s-1" {
			t.Fatalf("call %d sessionId = %q, want resolved s-1", i, p.SessionID)
		}
		var req map[string]any
		if err := json.Unmarshal(p.Request, &req); err != nil {
			t.Fatalf("call %d request: %v", i, err)
		}
		if req["action"] != actions[i] || req["source"] != "project" || req["id"] != "fmt" {
			t.Fatalf("call %d request = %v", i, req)
		}
		for _, banned := range []string{"sessionId", "root", "workDir"} {
			if _, ok := req[banned]; ok {
				t.Fatalf("call %d forwarded body field %q: %s", i, banned, p.Request)
			}
		}
		var top map[string]any
		if err := json.Unmarshal([]byte(params), &top); err != nil {
			t.Fatal(err)
		}
		if len(top) != 2 {
			t.Fatalf("call %d params keys = %v, want sessionId and request", i, top)
		}
	}

	// A structured failure is a successful HTTP answer carrying the agent's
	// own structured reply, not an HTTP error.
	fake.results["session/hooks"] = map[string]any{
		"enabled": true, "maxContinuations": 1,
		"errorCode": "denied", "reason": "a containerized agent cannot manage hooks",
	}
	rec := doReq(t, s, http.MethodPost, "/api/agents/agent-1/hooks", map[string]any{"action": "list"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("structured error code = %d %s", rec.Code, rec.Body)
	}
	var structured struct {
		ErrorCode string `json:"errorCode"`
		Reason    string `json:"reason"`
	}
	decodeBody(t, rec, &structured)
	if structured.ErrorCode != "denied" || structured.Reason == "" {
		t.Fatalf("structured reply = %+v", structured)
	}
}

// TestAgentHooksErrors: bad input, the absent owner action, a restricted
// container viewer, cancellation and an unsupported method are all refused
// without replaying the call.
func TestAgentHooksErrors(t *testing.T) {
	s, _, fake := hooksAgentServer(t)
	s.SetTrustOwnerAction(false)

	// Malformed JSON.
	req := testJSONRequest(http.MethodPost, "/api/agents/agent-1/hooks", "{")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed body = %d, want 400", rec.Code)
	}

	// Oversized body.
	big := `{"action":"list","pad":"` + strings.Repeat("x", maxBodyBytes+1) + `"}`
	req = testJSONRequest(http.MethodPost, "/api/agents/agent-1/hooks", big)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized body = %d, want 400", rec.Code)
	}

	// Owner-sensitive actions are refused on a network listener while the
	// owner action is off, before anything is forwarded.
	for _, action := range []string{"save", "toggle", "review", "test", "retry"} {
		rec = doReq(t, s, http.MethodPost, "/api/agents/agent-1/hooks", map[string]any{
			"action": action, "source": "project", "id": "fmt",
		}, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s without owner action = %d, want 403", action, rec.Code)
		}
	}
	if calls := fake.calls("session/hooks"); len(calls) != 0 {
		t.Fatalf("refused requests forwarded %d calls", len(calls))
	}
	// Read-only actions are still served.
	doReq(t, s, http.MethodPost, "/api/agents/agent-1/hooks", map[string]any{"action": "list"}, nil)
	if calls := fake.calls("session/hooks"); len(calls) != 1 {
		t.Fatalf("read action without owner action forwarded %d calls, want 1", len(calls))
	}

	// A restricted container viewer never reaches session/hooks (it is not in
	// the viewer allowlist), and the child reads nothing.
	for _, m := range contract.ContainerViewerMethods {
		if m == "session/hooks" {
			t.Fatal("session/hooks entered ContainerViewerMethods")
		}
	}
	p := newRelayPair(t, "s-1")
	p.restricted()
	p.start(nil)
	relayWrite(t, p.client, `{"jsonrpc":"2.0","id":31,"method":"session/hooks","params":{"sessionId":"s-1","request":{"action":"list"}}}`+"\n")
	answer := readLine(t, bufio.NewReader(p.client))
	checkRefusalAnswer(t, answer, "31", "session/hooks is not available for a containerized agent")
	readsNothing(t, p.agent)

	// An unknown session is a 404 and calls nothing.
	before := len(fake.calls("session/hooks"))
	rec = doReq(t, s, http.MethodPost, "/api/agents/unknown/hooks", map[string]any{"action": "list"}, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", rec.Code)
	}
	if len(fake.calls("session/hooks")) != before {
		t.Fatal("an unknown session was forwarded")
	}

	// A child that does not know session/hooks answers 501 without a replay.
	fake.refusals = map[string]*childError{
		"session/hooks": {Code: -32601, Message: "method not found"},
	}
	rec = doReq(t, s, http.MethodPost, "/api/agents/agent-1/hooks", map[string]any{"action": "list"}, nil)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "hooks_unsupported") {
		t.Fatalf("method not found = %d %s", rec.Code, rec.Body)
	}
	if calls := fake.calls("session/hooks"); len(calls) != before+1 {
		t.Fatalf("method not found replayed: %d calls, want %d", len(calls), before+1)
	}

	// Cancellation is preserved and not replayed: the child leaves the call
	// unanswered, and the request's context ends it.
	fake.refusals = nil
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fake.hold = func(method string, params json.RawMessage) <-chan struct{} {
		if method == "session/hooks" {
			return release
		}
		return nil
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	req = httptest.NewRequest(http.MethodPost, "/api/agents/agent-1/hooks", strings.NewReader(`{"action":"list"}`))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(cancelCtx)
	rec = httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.ServeHTTP(rec, req)
		close(done)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for len(fake.calls("session/hooks")) <= before+1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if rec.Code == http.StatusOK {
		t.Fatalf("cancelled request answered 200")
	}
	if !strings.Contains(rec.Body.String(), context.Canceled.Error()) {
		t.Fatalf("cancelled request = %d %s, want context canceled", rec.Code, rec.Body)
	}
	if calls := fake.calls("session/hooks"); len(calls) > before+2 {
		t.Fatalf("cancelled request replayed: %d calls", len(calls))
	}
	fake.hold = nil
}

// TestTrustHookSelections: project trust reviews carry the project's hooks,
// and a decision passes the displayed hook selections through only when they
// were present; a stale review refreshes with its hooks, and another daemon's
// review is refused.
func TestTrustHookSelections(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	s := NewServer(f)
	s.SetTrustOwnerAction(true)

	hooks := []any{map[string]any{
		"source": "project", "id": "fmt", "state": "needs_approval",
		"fingerprint": "fp-1", "configured": true, "effective": false,
		"definition": map[string]any{"id": "fmt", "event": "post_tool_use", "command": "./fmt.sh"},
	}}
	agent.results["project/trust"] = map[string]any{
		"root": root, "hasConfig": true, "trusted": false, "needsPrompt": true,
		"fingerprint": "rev-1", "hooks": hooks,
	}

	rec := doReq(t, s, http.MethodGet, trustOwnerPath+"?project="+root, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("review = %d %s", rec.Code, rec.Body)
	}
	var review trustReview
	decodeBody(t, rec, &review)
	if len(review.Hooks) != 1 || review.Hooks[0].ID != "fmt" || review.Hooks[0].Fingerprint != "fp-1" {
		t.Fatalf("review hooks = %+v", review.Hooks)
	}

	acceptReply := map[string]any{
		"status": map[string]any{
			"root": root, "hasConfig": true, "trusted": true,
			"fingerprint": "rev-1", "reviewed": "rev-1", "hooks": hooks,
		},
	}
	agent.results["project/trust_accept"] = acceptReply

	// Omitted selections: the decision carries no hookSelections key.
	rec = doReq(t, s, http.MethodPost, trustOwnerPath, map[string]any{
		"project": root, "fingerprint": "rev-1", "decision": "trust_permanent",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept omitted = %d %s", rec.Code, rec.Body)
	}
	calls := agent.calls("project/trust_accept")
	if len(calls) != 1 {
		t.Fatalf("accept calls = %d, want 1", len(calls))
	}
	var params map[string]any
	if err := json.Unmarshal([]byte(calls[0]), &params); err != nil {
		t.Fatal(err)
	}
	if _, present := params["hookSelections"]; present {
		t.Fatalf("omitted selections sent hookSelections: %s", calls[0])
	}

	// Selected decisions pass both hook selections and the fingerprint.
	selections := []map[string]any{{"source": "project", "id": "fmt", "fingerprint": "fp-1", "decision": "approve"}}
	rec = doReq(t, s, http.MethodPost, trustOwnerPath, map[string]any{
		"project": root, "fingerprint": "rev-1", "decision": "trust_permanent",
		"hookSelections": selections,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept selected = %d %s", rec.Code, rec.Body)
	}
	calls = agent.calls("project/trust_accept")
	if len(calls) != 2 {
		t.Fatalf("accept calls = %d, want 2", len(calls))
	}
	if err := json.Unmarshal([]byte(calls[1]), &params); err != nil {
		t.Fatal(err)
	}
	gotSelections, ok := params["hookSelections"].([]any)
	if !ok || len(gotSelections) != 1 {
		t.Fatalf("hookSelections = %v", params["hookSelections"])
	}
	sel := gotSelections[0].(map[string]any)
	if sel["source"] != "project" || sel["id"] != "fmt" || sel["fingerprint"] != "fp-1" || sel["decision"] != "approve" {
		t.Fatalf("selection = %v", sel)
	}

	// A stale decision refreshes with the new review and its hooks.
	agent.results["project/trust_accept"] = map[string]any{
		"status": map[string]any{
			"root": root, "hasConfig": true, "trusted": false, "needsPrompt": true,
			"fingerprint": "rev-2", "hooks": hooks,
		},
		"changed": true,
	}
	rec = doReq(t, s, http.MethodPost, trustOwnerPath, map[string]any{
		"project": root, "fingerprint": "rev-1", "decision": "trust_permanent",
		"hookSelections": selections,
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale accept = %d, want 409", rec.Code)
	}
	var stale trustReview
	decodeBody(t, rec, &stale)
	if !stale.Stale || stale.Fingerprint != "rev-2" {
		t.Fatalf("stale review = %+v", stale)
	}
	if len(stale.Hooks) != 1 || stale.Hooks[0].Fingerprint != "fp-1" {
		t.Fatalf("stale review hooks = %+v", stale.Hooks)
	}

	// Another daemon's review is refused before any decision is sent.
	s.SetDaemonInfo(DaemonInfo{Socket: "/run/marshal/daemon.sock"})
	before := len(agent.calls("project/trust_accept"))
	rec = doReq(t, s, http.MethodPost, trustOwnerPath, map[string]any{
		"project": root, "daemon": "/run/other/daemon.sock",
		"fingerprint": "rev-2", "decision": "trust_permanent",
		"hookSelections": selections,
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("foreign daemon = %d, want 409", rec.Code)
	}
	if got := len(agent.calls("project/trust_accept")); got != before {
		t.Fatalf("foreign daemon decision was sent (%d -> %d)", before, got)
	}
}
