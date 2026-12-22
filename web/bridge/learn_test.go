package bridge

import (
	"net/http"
	"strings"
	"testing"
)

func TestLibraryDraftRoutesProxyTheirMethods(t *testing.T) {
	s, _, agent := libraryServer(t)
	draft := map[string]any{
		"id": 1, "revision": 2, "status": "pending", "kind": "new",
		"type": "troubleshooting", "typeLabel": "Troubleshooting",
		"content": "+++\nname = \"fix-build\"\n+++\n\nBody.\n",
	}
	agent.results["session/learn_drafts"] = map[string]any{"drafts": []map[string]any{draft}}
	agent.results["session/learn_manual"] = draft
	agent.results["session/learn_draft_edit"] = draft
	agent.results["session/learn_draft_apply"] = map[string]any{"id": 1, "status": "applied", "canRevert": true}
	agent.results["session/learn_draft_dismiss"] = map[string]any{"id": 1, "status": "dismissed"}
	agent.results["session/learn_draft_revert"] = map[string]any{"id": 1, "status": "reverted"}

	rec := doReq(t, s, http.MethodGet, "/api/library/skills/drafts", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"typeLabel":"Troubleshooting"`) {
		t.Fatalf("drafts: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, s, http.MethodPost, "/api/library/skills/drafts/manual", map[string]any{"template": "workflow"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/drafts/edit",
		map[string]any{"id": 1, "revision": 2, "type": "checklist"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/drafts/apply",
		map[string]any{"id": 1, "revision": 2, "content": "+++\n+++\n", "targetPath": "/repo/.marshal/skills/x.md", "ackStale": true}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"applied"`) {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/drafts/dismiss", map[string]any{"id": 1}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"dismissed"`) {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/drafts/revert", map[string]any{"id": 1}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"reverted"`) {
		t.Fatalf("revert: %d %s", rec.Code, rec.Body.String())
	}

	for method, want := range map[string]string{
		"session/learn_drafts":        `"scope":"global"`,
		"session/learn_manual":        `"template":"workflow"`,
		"session/learn_draft_edit":    `"type":"checklist"`,
		"session/learn_draft_apply":   `"ackStale":true`,
		"session/learn_draft_dismiss": `"id":1`,
		"session/learn_draft_revert":  `"id":1`,
	} {
		calls := agent.calls(method)
		if len(calls) == 0 || !strings.Contains(calls[0], want) || !strings.Contains(calls[0], `"sessionId":"s-1"`) {
			t.Errorf("%s calls = %v, want %s with the control session", method, calls, want)
		}
	}
}

func TestLibrarySkillTypeRoutesProxyAndRefuse(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["session/skills_set_type"] = map[string]any{
		"scope": "global", "source": "glob.md", "type": "checklist",
		"typeLabel": "Checklist", "canUndo": true,
	}
	agent.results["session/skills_undo_type"] = map[string]any{
		"scope": "global", "source": "glob.md", "type": "workflow", "typeLabel": "Workflow",
	}

	rec := doReq(t, s, http.MethodPost, "/api/library/skills/type",
		map[string]any{"scope": "global", "source": "glob.md", "type": "checklist"}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"typeLabel":"Checklist"`) {
		t.Fatalf("set type: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/type/undo",
		map[string]any{"scope": "global", "source": "glob.md"}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"typeLabel":"Workflow"`) {
		t.Fatalf("undo type: %d %s", rec.Code, rec.Body.String())
	}
	if calls := agent.calls("session/skills_set_type"); len(calls) != 1 ||
		!strings.Contains(calls[0], `"source":"glob.md"`) || !strings.Contains(calls[0], `"sessionId":"s-1"`) {
		t.Fatalf("set type calls = %v", calls)
	}

	// A shared or built-in copy is refused by the bridge itself.
	for _, scope := range []string{"shared", "builtin"} {
		rec = doReq(t, s, http.MethodPost, "/api/library/skills/type",
			map[string]any{"scope": scope, "source": "glob.md", "type": "checklist"}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s type set = %d, want 400", scope, rec.Code)
		}
	}
	if calls := agent.calls("session/skills_set_type"); len(calls) != 1 {
		t.Errorf("a refused type edit reached the agent: %v", calls)
	}
}

func TestLibraryDraftRoutesRejectBadInput(t *testing.T) {
	s, _, agent := libraryServer(t)
	rec := doReq(t, s, http.MethodPost, "/api/library/skills/drafts/apply", map[string]any{"id": 1, "revision": 2}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("apply without content = %d, want 400", rec.Code)
	}
	rec = doReq(t, s, http.MethodPost, "/api/library/skills/type", map[string]any{"scope": "global"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("type without source = %d, want 400", rec.Code)
	}
	if calls := agent.calls("session/learn_draft_apply"); len(calls) != 0 {
		t.Errorf("an invalid apply reached the agent: %v", calls)
	}
}
