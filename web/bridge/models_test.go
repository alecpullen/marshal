package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestModelsRoutesProxyToConfigMethods(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, rpc string
		body                    any
		section                 string
	}{
		{"providers", http.MethodPut, "/api/models/providers", "config/set_providers",
			map[string]any{"providers": map[string]any{"ollama": map[string]any{"base_url": "http://x"}}}, "providers"},
		{"routing", http.MethodPut, "/api/models/routing", "config/set_routing",
			map[string]any{"default": "local/qwen"}, "routing"},
		{"overrides", http.MethodPut, "/api/models/overrides", "config/set_overrides",
			map[string]any{"overrides": map[string]any{"local/qwen": map[string]any{"thinking": "high"}}}, "overrides"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, agent := libraryServer(t)
			rec := doReq(t, s, tc.method, tc.path, tc.body, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			calls := agent.calls(tc.rpc)
			if len(calls) != 1 {
				t.Fatalf("%s sent %d times", tc.rpc, len(calls))
			}
			want, _ := json.Marshal(tc.body)
			var sent, expect map[string]json.RawMessage
			_ = json.Unmarshal([]byte(calls[0]), &sent)
			_ = json.Unmarshal(want, &expect)
			for k, v := range expect {
				if string(sent[k]) != string(v) {
					t.Errorf("param %s = %s, want %s", k, sent[k], v)
				}
			}
			if _, has := sent["sessionId"]; has {
				t.Error("config methods take no session")
			}
			if e := findEvent(auditTail(t, f), AuditModelsChanged); e == nil || e.Detail != tc.section {
				t.Errorf("audit = %+v, want section %q", e, tc.section)
			}
		})
	}
}

// TestModelsOverridesRouteProxiesToConfigSetOverrides pins the direct-model
// override write: the body is forwarded verbatim to config/set_overrides (a
// null entry included, so a delete reaches the engine as one) and the audit
// records only the section name.
func TestModelsOverridesRouteProxiesToConfigSetOverrides(t *testing.T) {
	s, f, agent := libraryServer(t)
	body := map[string]any{
		"overrides": map[string]any{
			"local/qwen": map[string]any{"contextWindow": 65536, "thinking": "high"},
			"local/gone": nil,
		},
	}
	rec := doReq(t, s, http.MethodPut, "/api/models/overrides", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	calls := agent.calls("config/set_overrides")
	if len(calls) != 1 {
		t.Fatalf("config/set_overrides sent %d times", len(calls))
	}
	want, _ := json.Marshal(body)
	var sent, expect map[string]json.RawMessage
	_ = json.Unmarshal([]byte(calls[0]), &sent)
	_ = json.Unmarshal(want, &expect)
	if string(sent["overrides"]) != string(expect["overrides"]) {
		t.Errorf("overrides = %s, want %s forwarded verbatim", sent["overrides"], expect["overrides"])
	}
	if _, has := sent["sessionId"]; has {
		t.Error("config/set_overrides takes no session")
	}
	if e := findEvent(auditTail(t, f), AuditModelsChanged); e == nil || e.Detail != "overrides" {
		t.Errorf("audit = %+v, want section %q", e, "overrides")
	}
}

func TestModelsGetAndProbeProxy(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["config/get"] = map[string]any{"providers": map[string]any{}, "customAgents": []string{}}
	agent.results["config/probe_provider"] = map[string]any{"models": []map[string]any{{"id": "m1"}}}

	rec := doReq(t, s, http.MethodGet, "/api/models", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "customAgents") {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/models/probe", map[string]any{"name": "ollama"}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"m1"`) {
		t.Fatalf("probe: %d %s", rec.Code, rec.Body.String())
	}
	if got := agent.calls("config/probe_provider"); len(got) != 1 || !strings.Contains(got[0], `"name":"ollama"`) {
		t.Fatalf("probe params = %v", got)
	}
}

func TestModelsKeyIsProxiedButNeverAudited(t *testing.T) {
	s, f, agent := libraryServer(t)
	const secret = "sk-very-secret-value"
	rec := doReq(t, s, http.MethodPut, "/api/models/providers/openai/key", map[string]any{"key": secret}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	got := agent.calls("config/set_provider_key")
	if len(got) != 1 || !strings.Contains(got[0], `"name":"openai"`) || !strings.Contains(got[0], secret) {
		t.Fatalf("key params = %v", got)
	}
	events := auditTail(t, f)
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("the key reached the audit log: %s", raw)
	}
	if e := findEvent(events, AuditModelsChanged); e == nil || e.Detail != "provider_key:openai" {
		t.Fatalf("audit = %+v", e)
	}
	if rec := doReq(t, s, http.MethodPut, "/api/models/providers/openai/key", map[string]any{"key": ""}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty key: %d", rec.Code)
	}
}

func TestModelsAgentRefusalIs400(t *testing.T) {
	s, f, agent := libraryServer(t)
	agent.handler = func(m string, _ json.RawMessage) (any, *rpcError, bool) {
		if m == "config/set_routing" {
			return nil, &rpcError{Code: -32602, Message: "model ghost/x: unknown provider"}, true
		}
		return nil, nil, false
	}
	rec := doReq(t, s, http.MethodPut, "/api/models/routing", map[string]any{"default": "ghost/x"}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown provider") {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
	if findEvent(auditTail(t, f), AuditModelsChanged) != nil {
		t.Fatal("a refused change was audited as applied")
	}
}

func TestModelsUnsupportedAgentIs501(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.handler = func(m string, _ json.RawMessage) (any, *rpcError, bool) {
		if m == "config/get" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	rec := doReq(t, s, http.MethodGet, "/api/models", nil, nil)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "get_unsupported") {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
}

// TestModelsTemplatesRelaysTheCatalog pins the catalog relay: every field of
// every entry crosses unchanged, and the read names the control session —
// config/provider_templates is a settings method on the agent, and one with no
// sessionId is refused with invalid params rather than answering.
func TestModelsTemplatesRelaysTheCatalog(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["config/provider_templates"] = []map[string]any{
		{"id": "lmstudio", "label": "LM Studio", "type": "openai", "baseUrl": "http://localhost:1234/v1",
			"local": true, "toolCalling": true, "models": []string{"qwen3-8b"}},
		{"id": "openai", "label": "OpenAI", "type": "openai", "keyEnv": "OPENAI_API_KEY", "keyHint": "sk-..."},
	}
	rec := doReq(t, s, http.MethodGet, "/api/models/templates", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got []contract.ProviderTemplate
	decodeBody(t, rec, &got)
	if len(got) != 2 {
		t.Fatalf("templates = %s, want two", rec.Body.String())
	}
	if got[0].ID != "lmstudio" || !got[0].Local || got[0].BaseURL != "http://localhost:1234/v1" ||
		!got[0].ToolCalling || len(got[0].Models) != 1 || got[0].Models[0] != "qwen3-8b" {
		t.Errorf("local template = %+v", got[0])
	}
	if got[1].KeyEnv != "OPENAI_API_KEY" || got[1].KeyHint != "sk-..." || got[1].Local {
		t.Errorf("hosted template = %+v", got[1])
	}
	calls := agent.calls("config/provider_templates")
	if len(calls) != 1 {
		t.Fatalf("config/provider_templates sent %d times", len(calls))
	}
	if !strings.Contains(calls[0], `"sessionId"`) {
		t.Errorf("the catalog is read on the control session: %s", calls[0])
	}
}

// TestModelsTemplatesWithoutTheMethodIsEmpty pins the older-agent case: a
// method the control agent does not hold is an empty catalog, not a failure,
// so a client falls back to its blank form.
func TestModelsTemplatesWithoutTheMethodIsEmpty(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.handler = func(m string, _ json.RawMessage) (any, *rpcError, bool) {
		if m == "config/provider_templates" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	rec := doReq(t, s, http.MethodGet, "/api/models/templates", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("body = %s, want an empty list", rec.Body.String())
	}
}

// TestModelsUsageProxiesToConfigProviderUsage pins the route: the call
// addresses the control session (a settings method without a sessionId is
// refused with invalid params), and the answer's body arrives unchanged.
func TestModelsUsageProxiesToConfigProviderUsage(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{{
			"provider":   "opencode-go",
			"windows":    []map[string]any{{"label": "5 hours", "used": 0.61}},
			"observedAt": "2026-12-20T10:00:00Z",
		}},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"provider":"opencode-go"`) {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
	}
	if got := agent.calls("config/provider_usage"); len(got) != 1 {
		t.Fatalf("config/provider_usage sent %d times, want once", len(got))
	} else if !strings.Contains(got[0], `"sessionId":"s-1"`) {
		t.Errorf("params = %s, want the control session's id", got[0])
	}
}

// TestModelsUsageCarriesTheDay pins that the usage route records the reading,
// feeds the daily-share ledger, and answers each provider with its day: On
// from the host's settings and Used from the ordinary-turn rule.
func TestModelsUsageCarriesTheDay(t *testing.T) {
	s, _, agent, r := newShareServer(t)
	reset := r.clock.now().Add(6 * 24 * time.Hour)
	r.observe("codex", "week", 0, reset)
	r.observe("codex", "week", 0.5, reset)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{{
			"provider":   "codex",
			"windows":    []map[string]any{{"label": "week", "used": 0.5, "resetsAt": reset.UTC().Format(time.RFC3339)}},
			"observedAt": r.clock.now().UTC().Format(time.RFC3339),
		}},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
	}
	var got contract.ProviderUsageAnswer
	decodeBody(t, rec, &got)
	if len(got.Providers) != 1 || got.Providers[0].Day == nil {
		t.Fatalf("answer = %s, want codex with a day", rec.Body.String())
	}
	day := got.Providers[0].Day
	if day.Window != "week" || !day.On || !day.Used {
		t.Fatalf("day = %+v, want the week's share on and used", day)
	}
	if day.DaysLeft <= 1 {
		t.Fatalf("DaysLeft = %d, want more than one day", day.DaysLeft)
	}
}

// TestModelsUsageRelaysWhatItCannotRead pins that an answer the bridge cannot
// decode is relayed as it is today rather than turned into an error.
func TestModelsUsageRelaysWhatItCannotRead(t *testing.T) {
	s, _, agent, _ := newShareServer(t)
	agent.results["config/provider_usage"] = []any{}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Fatalf("body = %q, want the agent's answer relayed as it is", got)
	}
}

func TestSpawnForwardsRoutingToSessionNew(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	s := NewServer(f)
	rec := doReq(t, s, http.MethodPost, "/api/agents", map[string]any{
		"project": t.TempDir(), "name": "routed",
		"routing": map[string]any{"implementer": "fast"},
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AgentID string `json:"agentId"`
	}
	decodeBody(t, rec, &out)
	calls := agentOf(out.AgentID).calls("session/new")
	if len(calls) != 1 || !strings.Contains(calls[0], `"routing":{"implementer":"fast"}`) {
		t.Fatalf("session/new = %v", calls)
	}
}

func TestSpawnWithoutRoutingSendsNone(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	id, err := f.Spawn(t.Context(), t.TempDir(), SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if calls := agentOf(id).calls("session/new"); len(calls) != 1 || strings.Contains(calls[0], "routing") {
		t.Fatalf("session/new = %v", calls)
	}
}
