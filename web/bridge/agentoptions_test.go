package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

const agentOptionsAnswerJSON = `{"options":[{"id":"model","category":"model","name":"Model","current":"sonnet","values":[{"value":"opus","name":"Opus","description":"Most capable"},{"value":"sonnet","name":"Sonnet"}]},{"id":"thought_level","category":"thought_level","name":"Effort","current":"high","values":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}`

// TestAgentOptionsRoutes proxy the two session routes: GET reads the agent's
// options, POST chooses one, and a child that does not know the methods answers
// the bridge's unsupported error.
func TestAgentOptionsRoutes(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/agent_options":    json.RawMessage(agentOptionsAnswerJSON),
		"session/set_agent_option": json.RawMessage(agentOptionsAnswerJSON),
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))

	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/agent-options", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got contract.AgentOptions
	decodeBody(t, rec, &got)
	if len(got.Options) != 2 || got.Options[0].ID != "model" || got.Options[0].Current != "sonnet" {
		t.Fatalf("GET options = %+v", got.Options)
	}
	if len(got.Options[0].Values) != 2 || got.Options[0].Values[0].Description != "Most capable" {
		t.Fatalf("GET model values = %+v", got.Options[0].Values)
	}

	rec = doReq(t, s, http.MethodPost, "/api/sessions/s-1/agent-options", contract.AgentOptionRequest{ID: "model", Value: "sonnet"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var changed contract.AgentOptions
	decodeBody(t, rec, &changed)
	if changed.Options[0].Current != "sonnet" {
		t.Fatalf("POST options = %+v", changed.Options)
	}
	tr.mu.Lock()
	var frame capturedFrame
	for _, f := range tr.seen {
		if f.method == "session/set_agent_option" {
			frame = f
		}
	}
	tr.mu.Unlock()
	if !strings.Contains(frame.params, `"sessionId":"s-1"`) ||
		!strings.Contains(frame.params, `"id":"model"`) ||
		!strings.Contains(frame.params, `"value":"sonnet"`) {
		t.Fatalf("session/set_agent_option params = %s", frame.params)
	}

	// A bad body is the caller's mistake.
	for _, body := range []any{
		contract.AgentOptionRequest{ID: "model"},
		contract.AgentOptionRequest{Value: "sonnet"},
	} {
		rec = doReq(t, s, http.MethodPost, "/api/sessions/s-1/agent-options", body, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %+v = %d, want 400", body, rec.Code)
		}
	}

	// An unknown session is 404.
	if rec := doReq(t, s, http.MethodGet, "/api/sessions/nope/agent-options", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", rec.Code)
	}

	// A child too old to know the method answers the bridge's unsupported
	// error.
	tr.mu.Lock()
	tr.errs = map[string]*rpcError{"session/agent_options": {Code: -32601, Message: "method not found"}}
	tr.mu.Unlock()
	rec = doReq(t, s, http.MethodGet, "/api/sessions/s-1/agent-options", nil, nil)
	if rec.Code != http.StatusNotImplemented || strings.TrimSpace(rec.Body.String()) != `{"error":"agent_options_unsupported"}` {
		t.Fatalf("unsupported = %d %s", rec.Code, rec.Body.String())
	}
}

// TestAgentOptionsRoutesRefusal: the agent's refusal arrives as invalid params
// (-32602) carrying the session's own sentence, and the bridge answers 400 with
// that sentence — which is how the Studio says why (O10).
func TestAgentOptionsRoutesRefusal(t *testing.T) {
	tr := &captureTransport{errs: map[string]*rpcError{
		"session/set_agent_option": {Code: -32602, Message: `This session does not run on an external agent.`},
	}}
	s, reg, _, _ := newTestServer(t, tr)
	reg.track("s-1", AgentPath("/tmp/work"))
	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/agent-options", contract.AgentOptionRequest{ID: "model", Value: "opus"}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not run on an external agent") {
		t.Fatalf("refusal = %d %s", rec.Code, rec.Body.String())
	}
}
