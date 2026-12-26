package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeSignInState answers config/sign_in from a mutable state so a route test
// can walk waiting → cancelled and in → signed out.
type fakeSignInState struct {
	mu     sync.Mutex
	state  string
	code   string
	audit  []string
	status int
}

func attachFakeSignIn(agent *fakeAgent, st *fakeSignInState) {
	agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method != "config/sign_in" {
			return nil, nil, false
		}
		var p struct {
			Name   string `json:"name"`
			Action string `json:"action"`
		}
		_ = json.Unmarshal(params, &p)
		st.mu.Lock()
		defer st.mu.Unlock()
		st.audit = append(st.audit, p.Name+":"+p.Action)
		st.status++
		switch p.Action {
		case "status":
			if st.state == "waiting" {
				return map[string]any{
					"state": "waiting", "url": "https://auth.openai.com/codex/device",
					"code": st.code, "expiresAt": "2026-12-26T23:45:00Z", "kept": "file",
				}, nil, true
			}
			return map[string]any{"state": st.state, "kept": "file"}, nil, true
		case "start":
			st.state = "waiting"
			return map[string]any{"state": "waiting", "code": st.code, "kept": "file"}, nil, true
		case "cancel", "sign_out":
			st.state = "out"
			return map[string]any{"state": "out", "kept": "file"}, nil, true
		}
		return nil, nil, true
	}
}

func TestSignInRoutes(t *testing.T) {
	s, _, agent := libraryServer(t)
	st := &fakeSignInState{state: "waiting", code: "ABCD-EFGH"}
	attachFakeSignIn(agent, st)

	// GET reads the waiting sign-in.
	rec := doReq(t, s, http.MethodGet, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":"ABCD-EFGH"`) {
		t.Fatalf("GET sign-in: %d %s", rec.Code, rec.Body.String())
	}

	// POST starts one.
	rec = doReq(t, s, http.MethodPost, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"waiting"`) {
		t.Fatalf("POST sign-in: %d %s", rec.Code, rec.Body.String())
	}

	// DELETE while waiting cancels it.
	rec = doReq(t, s, http.MethodDelete, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"out"`) {
		t.Fatalf("DELETE waiting sign-in: %d %s", rec.Code, rec.Body.String())
	}

	// DELETE when signed in signs out.
	st.mu.Lock()
	st.state = "in"
	st.mu.Unlock()
	rec = doReq(t, s, http.MethodDelete, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"out"`) {
		t.Fatalf("DELETE signed-in sign-in: %d %s", rec.Code, rec.Body.String())
	}

	st.mu.Lock()
	calls := append([]string(nil), st.audit...)
	st.mu.Unlock()
	want := []string{
		"codex-sub:status",
		"codex-sub:start",
		"codex-sub:status", "codex-sub:cancel",
		"codex-sub:status", "codex-sub:sign_out",
	}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("config/sign_in calls = %v, want %v", calls, want)
	}
}

func TestSignInAuditNamesNoCode(t *testing.T) {
	agent := newFakeAgent()
	f := ctlFleet(t, agent)
	f.audit = NewAuditLog(t.TempDir())
	s := NewServer(f)
	const code = "SECRET-CODE-1234"
	st := &fakeSignInState{state: "out", code: code}
	attachFakeSignIn(agent, st)

	rec := doReq(t, s, http.MethodPost, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sign-in: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodDelete, "/api/models/providers/codex-sub/sign-in", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE sign-in: %d %s", rec.Code, rec.Body.String())
	}
	got := records(t, f.audit)
	if len(got) != 2 {
		t.Fatalf("two sign-in changes left %d records, want 2: %+v", len(got), got)
	}
	// Records are newest first: DELETE was the last request.
	if got[0].Summary != "signed a provider out" {
		t.Fatalf("DELETE summary = %q", got[0].Summary)
	}
	if got[1].Summary != "started a provider sign-in" {
		t.Fatalf("POST summary = %q", got[1].Summary)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), code) {
		t.Fatalf("the sign-in code reached the audit log: %s", raw)
	}
}

func TestSignInOnAnOlderAgent(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/sign_in" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		rec := doReq(t, s, method, "/api/models/providers/codex-sub/sign-in", nil, nil)
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s on an older agent = %d %s, want 501", method, rec.Code, rec.Body.String())
		}
	}
}
