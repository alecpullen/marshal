package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// sentParams decodes the params of every call the fake child saw for method, in
// order, so a test asserts what reached the agent rather than how it was
// spelled.
func sentParams(t *testing.T, agent *fakeAgent, method string) []map[string]any {
	t.Helper()
	raw := agent.calls(method)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		var params map[string]any
		if err := json.Unmarshal([]byte(r), &params); err != nil {
			t.Fatalf("params of %s = %q: %v", method, r, err)
		}
		out = append(out, params)
	}
	return out
}

func TestExternalAgentsPassThrough(t *testing.T) {
	s, f, agent := libraryServer(t)
	root := t.TempDir()
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	agent.results["config/external_agents"] = map[string]any{
		"agents": map[string]any{"claude": map[string]any{
			"command": "claude", "title": "Claude Code", "keys": []string{"ANTHROPIC_API_KEY"},
		}},
		"detected": []map[string]any{{
			"id": "claude", "title": "Claude Code", "command": "claude", "installed": true,
		}},
		"projects": []string{root},
		"keyStore": "keychain",
		"allowed":  true,
	}

	rec := doReq(t, s, http.MethodGet, "/api/external-agents?root="+url.QueryEscape(root), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var got contract.ExternalAgents
	decodeBody(t, rec, &got)
	if entry, ok := got.Agents["claude"]; !ok || entry.Command != "claude" || entry.Title != "Claude Code" {
		t.Fatalf("the entry did not survive the contract: %+v", got.Agents)
	}
	if len(got.Detected) != 1 || !got.Detected[0].Installed || got.Detected[0].ID != "claude" {
		t.Fatalf("detected = %+v", got.Detected)
	}
	if got.KeyStore != "keychain" || !got.Allowed || len(got.Projects) != 1 || got.Projects[0] != root {
		t.Fatalf("answer = %+v", got)
	}
	sent := sentParams(t, agent, "config/external_agents")
	if len(sent) != 1 || sent[0]["root"] != root {
		t.Fatalf("get params = %v", sent)
	}

	rec = doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"claude": map[string]any{"label": "Claude", "command": "claude", "args": []string{"--acp"}},
			"old":    nil,
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	agents, _ := sent[0]["agents"].(map[string]any)
	claude, _ := agents["claude"].(map[string]any)
	if claude["command"] != "claude" || claude["label"] != "Claude" {
		t.Fatalf("the entry did not pass through: %v", sent[0])
	}
	if removed, ok := agents["old"]; !ok || removed != nil {
		t.Fatalf("a null removes an entry, and must pass through as one: %v", agents)
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentsChanged); e == nil {
		t.Fatal("the change was not audited")
	}

	for _, allowed := range []bool{true, false} {
		rec = doReq(t, s, http.MethodPut, "/api/external-agents/projects",
			map[string]any{"root": root, "allowed": allowed}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("allow %v: %d %s", allowed, rec.Code, rec.Body.String())
		}
	}
	sent = sentParams(t, agent, "config/allow_external_agents")
	if len(sent) != 2 || sent[0]["root"] != root || sent[0]["allowed"] != true || sent[1]["allowed"] != false {
		t.Fatalf("allow params = %v", sent)
	}
	events := auditTail(t, f)
	if e := findEvent(events, AuditExternalAgentsAllowed); e == nil || e.Detail != root {
		t.Fatalf("allowed audit = %+v", e)
	}
	if e := findEvent(events, AuditExternalAgentsRevoked); e == nil || e.Detail != root {
		t.Fatalf("revoked audit = %+v", e)
	}
}

func TestAnOlderChildAnswers501(t *testing.T) {
	s, _, agent := libraryServer(t)
	// An older child still initializes and answers the methods it has; it is
	// the five config methods it does not know.
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if strings.HasPrefix(method, "config/") {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	for _, tc := range []struct{ method, path, want string }{
		{http.MethodGet, "/api/external-agents", "external_agents_unsupported"},
		{http.MethodPut, "/api/external-agents", "set_external_agents_unsupported"},
		{http.MethodPost, "/api/external-agents/probe", "probe_external_agent_unsupported"},
		{http.MethodPut, "/api/external-agents/x/secrets/KEY", "set_external_agent_secret_unsupported"},
	} {
		rec := doReq(t, s, tc.method, tc.path, map[string]any{"agents": map[string]any{}}, nil)
		if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s %s = %d %s, want 501 %s", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestAllowingAnUnknownProjectIsRefused(t *testing.T) {
	s, _, agent := libraryServer(t)
	unknown := t.TempDir() // a real directory nobody added as a project
	rec := doReq(t, s, http.MethodPut, "/api/external-agents/projects",
		map[string]any{"root": unknown, "allowed": true}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a registered project") {
		t.Fatalf("unknown root = %d %s", rec.Code, rec.Body.String())
	}
	if sent := agent.calls("config/allow_external_agents"); len(sent) != 0 {
		t.Fatalf("a refused root reached the child: %v", sent)
	}
}

func TestTheAuditHoldsNoCommand(t *testing.T) {
	s, f, _ := libraryServer(t)
	const command = "claude --token sk-command-line-secret"
	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{"mine": map[string]any{"label": "Mine", "command": command}},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	events := auditTail(t, f)
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-command-line-secret") || strings.Contains(string(raw), "claude") {
		t.Fatalf("the command line reached the audit log: %s", raw)
	}
	e := findEvent(events, AuditExternalAgentsChanged)
	if e == nil || e.Detail != "" || e.Reason != "" {
		t.Fatalf("the change audit carries something: %+v", e)
	}
}

func TestASecretIsNeverAnsweredOrAudited(t *testing.T) {
	s, f, agent := libraryServer(t)
	const value = "sk-ant-very-secret-value"
	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY",
		map[string]any{"value": value}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put secret: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), value) {
		t.Fatalf("the answer repeats the value: %s", rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agent_secret")
	if len(sent) != 1 || sent[0]["value"] != value ||
		sent[0]["name"] != "claude" || sent[0]["variable"] != "ANTHROPIC_API_KEY" {
		t.Fatalf("secret params = %v", sent)
	}

	rec = doReq(t, s, http.MethodDelete, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete secret: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_secret")
	if len(sent) != 2 || sent[1]["value"] != "" || sent[1]["variable"] != "ANTHROPIC_API_KEY" {
		t.Fatalf("delete sends an empty value for the same variable: %v", sent)
	}

	events := auditTail(t, f)
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), value) {
		t.Fatalf("the value reached the audit log: %s", raw)
	}
	if e := findEvent(events, AuditExternalAgentSecretSet); e == nil || e.Detail != "claude:ANTHROPIC_API_KEY" {
		t.Fatalf("set audit = %+v", e)
	}
	if e := findEvent(events, AuditExternalAgentSecretDeleted); e == nil || e.Detail != "claude:ANTHROPIC_API_KEY" {
		t.Fatalf("deleted audit = %+v", e)
	}
}

func TestAProbeDoesNotHoldTheRoutingLock(t *testing.T) {
	s, f, agent := libraryServer(t)
	agent.results["config/probe_external_agent"] = map[string]any{
		"name": "claude", "version": "1.2.3", "modes": []map[string]any{{"id": "ask"}},
	}

	// A routing edit holds the lock; a probe runs a program, so it must not
	// wait for that edit to finish.
	s.fleet.routingMu.Lock()
	req := testJSONRequest(http.MethodPost, "/api/external-agents/probe", `{"name":"claude"}`)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.ServeHTTP(rec, req)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		f.routingMu.Unlock()
		t.Fatal("the probe waited for the routing lock")
	}
	f.routingMu.Unlock()

	if rec.Code != http.StatusOK {
		t.Fatalf("probe: %d %s", rec.Code, rec.Body.String())
	}
	var probe contract.AgentProbe
	decodeBody(t, rec, &probe)
	if probe.Name != "claude" || probe.Version != "1.2.3" || len(probe.Modes) != 1 || probe.Modes[0].ID != "ask" {
		t.Fatalf("probe answer = %+v", probe)
	}
	if sent := sentParams(t, agent, "config/probe_external_agent"); len(sent) != 1 || sent[0]["name"] != "claude" {
		t.Fatalf("probe params = %v", sent)
	}
}

func TestTheWebGuardCoversExternalAgents(t *testing.T) {
	s := newWebListener(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/external-agents", `{"agents":{}}`},
		{http.MethodPut, "/api/external-agents/projects", `{"root":"/srv/app","allowed":true}`},
		{http.MethodDelete, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY", ""},
	} {
		headers := map[string]string{"Sec-Fetch-Site": "cross-site"}
		if tc.body != "" {
			headers["Content-Type"] = "application/json"
		}
		rec := webRequest(t, s, tc.method, tc.path, tc.body, "studio.example.com", headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), crossSiteRefused) {
			t.Fatalf("%s %s from another site = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
