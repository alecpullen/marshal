package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestModelsCreateProviderIsOneWrite pins the create-only provider route: the
// body reaches config/create_provider once, with no session, and neither the
// key nor the header values appear in the answer or the audit log.
func TestModelsCreateProviderIsOneWrite(t *testing.T) {
	s, f, agent := libraryServer(t)
	const key = "sk-very-secret-value"
	const headerValue = "slot-secret-value"
	agent.results["config/create_provider"] = map[string]any{
		"name": "opencode",
		"provider": map[string]any{
			"type": "openai_compatible", "baseUrl": "https://opencode.ai/zen/v1",
			"apiKeyEnv": "OPENCODE_KEY", "toolCalling": true,
			"hasKey": true, "keySource": "config",
			"headerNames": []string{"X-Wait-For-Slot"},
		},
	}
	body := map[string]any{
		"name": "opencode", "type": "openai_compatible",
		"baseUrl": "https://opencode.ai/zen/v1",
		"apiKey":  key, "apiKeyEnv": "OPENCODE_KEY", "toolCalling": true,
		"headers": map[string]any{"X-Wait-For-Slot": headerValue},
	}
	rec := doReq(t, s, http.MethodPost, "/api/models/providers", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	calls := agent.calls("config/create_provider")
	if len(calls) != 1 {
		t.Fatalf("config/create_provider sent %d times", len(calls))
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal([]byte(calls[0]), &sent); err != nil || sent["name"] == nil ||
		string(sent["name"]) != `"opencode"` || sent["headers"] == nil {
		t.Fatalf("create params = %s", calls[0])
	}
	if _, has := sent["sessionId"]; has {
		t.Error("config/create_provider takes no session")
	}
	if strings.Contains(rec.Body.String(), key) || strings.Contains(rec.Body.String(), headerValue) {
		t.Fatalf("the answer leaked a secret: %s", rec.Body.String())
	}
	events := auditTail(t, f)
	if e := findEvent(events, AuditModelsChanged); e == nil || e.Detail != "providers:opencode" {
		t.Fatalf("audit = %+v", e)
	}
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), key) || strings.Contains(string(raw), headerValue) {
		t.Fatalf("a secret reached the audit log: %s", raw)
	}
}

// TestModelsCreateProviderConflictIs409 pins the duplicate-name answer: the
// refusal code travels in the error's data and becomes a 409 conflict, and the
// refused create is not audited as applied.
func TestModelsCreateProviderConflictIs409(t *testing.T) {
	s, f, agent := libraryServer(t)
	agent.refusals = map[string]*childError{
		"config/create_provider": {
			Code:    -32602,
			Message: `provider "opencode" already exists`,
			Data:    json.RawMessage(`{"code":"provider_exists","message":"provider \"opencode\" already exists"}`),
		},
	}
	rec := doReq(t, s, http.MethodPost, "/api/models/providers",
		map[string]any{"name": "opencode", "type": "openai_compatible", "baseUrl": "https://x/v1"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"provider_exists"`) ||
		!strings.Contains(rec.Body.String(), "already exists") {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if findEvent(auditTail(t, f), AuditModelsChanged) != nil {
		t.Fatal("a refused create was audited as applied")
	}
}

func TestModelsCreateProviderNeedsAName(t *testing.T) {
	s, _, agent := libraryServer(t)
	rec := doReq(t, s, http.MethodPost, "/api/models/providers", map[string]any{"name": ""}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if n := len(agent.calls("config/create_provider")); n != 0 {
		t.Fatalf("a nameless create reached the agent %d times", n)
	}
}
