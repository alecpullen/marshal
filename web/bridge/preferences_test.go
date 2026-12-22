package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestPreferencesRoutesForwardToTheAgent(t *testing.T) {
	s, f, agent := libraryServer(t)
	root := t.TempDir()
	agent.results["session/preferences_list"] = map[string]any{"entries": []map[string]any{{
		"id": "p1", "state": "pending", "origin": "reflection", "text": "Prefer terse answers", "revision": 1,
	}}}
	agent.results["session/preferences_create"] = map[string]any{"entry": map[string]any{"id": "a1", "state": "active"}, "created": true}
	agent.results["session/preferences_edit"] = map[string]any{"entry": map[string]any{"id": "a1", "state": "active", "revision": 2}}
	agent.results["session/preferences_approve"] = map[string]any{"entry": map[string]any{"id": "p1", "state": "active"}, "covered": true}
	agent.results["session/preferences_dismiss"] = map[string]any{"entry": map[string]any{"id": "p1", "state": "dismissed"}}
	agent.results["session/preferences_forget"] = map[string]any{"entry": map[string]any{"id": "a1", "state": "forgotten"}}
	agent.results["session/preferences_convert"] = map[string]any{"entry": map[string]any{"id": "p2", "state": "pending"}, "created": true}

	rec := doReq(t, s, http.MethodGet, "/api/library/preferences?project="+root, nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"p1"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/preferences?project="+root,
		map[string]any{"text": "Prefer terse answers"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPatch, "/api/library/preferences/a1?project="+root,
		map[string]any{"revision": 1, "text": "Prefer concise answers"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/preferences/p1/approve?project="+root,
		map[string]any{"revision": 1, "text": "Prefer terse wording"}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"covered":true`) {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/preferences/p1/dismiss?project="+root,
		map[string]any{"revision": 1}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/preferences/a1/forget?project="+root,
		map[string]any{"revision": 2}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("forget: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/preferences/convert?project="+root,
		map[string]any{"suggestionId": 42}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("convert: %d %s", rec.Code, rec.Body.String())
	}

	calls := func(method string) string {
		got := agent.calls(method)
		if len(got) != 1 {
			t.Fatalf("%s calls = %v, want 1", method, got)
		}
		return got[0]
	}
	if got := calls("session/preferences_list"); !strings.Contains(got, `"sessionId":"s-2"`) {
		t.Fatalf("list params = %v", got)
	}
	if got := calls("session/preferences_create"); !strings.Contains(got, `"text":"Prefer terse answers"`) {
		t.Fatalf("create params = %v", got)
	}
	if got := calls("session/preferences_edit"); !strings.Contains(got, `"id":"a1"`) || !strings.Contains(got, `"revision":1`) || !strings.Contains(got, `"text":"Prefer concise answers"`) {
		t.Fatalf("edit params = %v", got)
	}
	if got := calls("session/preferences_approve"); !strings.Contains(got, `"id":"p1"`) || !strings.Contains(got, `"text":"Prefer terse wording"`) {
		t.Fatalf("approve params = %v", got)
	}
	if got := calls("session/preferences_dismiss"); !strings.Contains(got, `"revision":1`) {
		t.Fatalf("dismiss params = %v", got)
	}
	if got := calls("session/preferences_forget"); !strings.Contains(got, `"id":"a1"`) {
		t.Fatalf("forget params = %v", got)
	}
	if got := calls("session/preferences_convert"); !strings.Contains(got, `"suggestionId":42`) {
		t.Fatalf("convert params = %v", got)
	}
	tail := auditTail(t, f)
	for _, event := range []string{AuditPreferenceCreated, AuditPreferenceEdited, AuditPreferenceApproved, AuditPreferenceDismissed, AuditPreferenceForgotten, AuditPreferenceConverted} {
		if findEvent(tail, event) == nil {
			t.Fatalf("%s not audited", event)
		}
	}
}

func TestPreferencesListReportsUnavailable(t *testing.T) {
	s, _, agent := libraryServer(t)
	root := t.TempDir()
	agent.refusals = map[string]*childError{
		"session/preferences_list": {
			Code:    -32000,
			Message: "server error: preferences need a host-local ledger",
			Data:    json.RawMessage(`{"code":"no_database","message":"preferences need a host-local ledger"}`),
		},
	}
	rec := doReq(t, s, http.MethodGet, "/api/library/preferences?project="+root, nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unavailable":"preferences need a host-local ledger"`) {
		t.Fatalf("list unavailable: %d %s", rec.Code, rec.Body.String())
	}
}
