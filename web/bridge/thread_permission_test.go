package bridge

import (
	"net/http"
	"sort"
	"testing"

	"marshal/web/bridge/contract"
)

// threadPermissionResult is the external agents list a test's control child
// answers with, with the allowed projects and the per-root permission set.
func threadPermissionResult(projects []string, allowed bool) map[string]any {
	res := threadAgentsResult()
	res["allowed"] = allowed
	roots := make([]any, len(projects))
	for i, root := range projects {
		roots[i] = root
	}
	res["projects"] = roots
	return res
}

func TestThreadStartAsksForTheProjectsPermission(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/threads = %d %s, want 403", rec.Code, rec.Body.String())
	}
	var refusal contract.ThreadPermissionRefusal
	decodeBody(t, rec, &refusal)
	if refusal.Code != contract.SpawnAgentNotAllowed {
		t.Errorf("code = %q, want %q", refusal.Code, contract.SpawnAgentNotAllowed)
	}
	if refusal.Agent != "Claude Code" {
		t.Errorf("agent = %q, want Claude Code", refusal.Agent)
	}
	if len(refusal.Projects) != 1 || refusal.Projects[0] != fx.rootA {
		t.Errorf("projects = %v, want [%s]", refusal.Projects, fx.rootA)
	}
	if refusal.Error == "" {
		t.Error("refusal has no sentence")
	}
	if got := len(fx.store().List()); got != 0 {
		t.Fatalf("a refused start stored %d threads, want none", got)
	}
}

func TestThreadStartsInAnAllowedProject(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = threadPermissionResult([]string{fx.rootA}, false)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

func TestThreadStartsInATrustedProject(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, true)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

func TestThreadOnAnyProjectNamesEachProjectNotAllowed(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	body := contract.ThreadCreateRequest{
		Runner:  "claude",
		Message: contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/threads = %d %s, want 403", rec.Code, rec.Body.String())
	}
	var refusal contract.ThreadPermissionRefusal
	decodeBody(t, rec, &refusal)
	want := []string{fx.rootA, fx.rootB}
	got := append([]string(nil), refusal.Projects...)
	sort.Strings(want)
	sort.Strings(got)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("projects = %v, want %v", refusal.Projects, want)
	}
}

func TestThreadOnAnyProjectChecksEveryProject(t *testing.T) {
	fx := newThreadFixture(t)
	roots := []string{fx.rootA, fx.rootB}
	for i := 0; i < 9; i++ {
		root := t.TempDir()
		if err := fx.ws.AddProject(root); err != nil {
			t.Fatalf("register project %s: %v", root, err)
		}
		roots = append(roots, root)
	}
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	body := contract.ThreadCreateRequest{
		Runner:  "claude",
		Message: contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /api/threads = %d %s, want 403", rec.Code, rec.Body.String())
	}
	var refusal contract.ThreadPermissionRefusal
	decodeBody(t, rec, &refusal)
	if len(refusal.Projects) != len(roots) {
		t.Fatalf("projects = %v, want all %d roots", refusal.Projects, len(roots))
	}
	for i, root := range roots {
		if refusal.Projects[i] != root {
			t.Errorf("projects[%d] = %q, want %q (thread order)", i, refusal.Projects[i], root)
		}
	}
}

func TestThreadMessageAsksForTheProjectsPermission(t *testing.T) {
	fx := newThreadFixture(t)
	rec, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}, nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/messages",
		contract.PromptRequest{RequestID: "req-2", Text: "again"}, nil)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("POST message = %d %s, want 403", resp.Code, resp.Body.String())
	}
	var refusal contract.ThreadPermissionRefusal
	decodeBody(t, resp, &refusal)
	if refusal.Code != contract.SpawnAgentNotAllowed || refusal.Agent != "Claude Code" {
		t.Errorf("refusal = %+v", refusal)
	}
	if len(refusal.Projects) != 1 || refusal.Projects[0] != fx.rootA {
		t.Errorf("projects = %v, want [%s]", refusal.Projects, fx.rootA)
	}
	if pending, _, err := fx.store().Pending(rec.ID); err != nil || pending.RequestID != "req-1" {
		t.Fatalf("a refused message replaced the first: pending=%+v err=%v", pending, err)
	}
}

func TestThreadOnMarshalNeedsNoPermission(t *testing.T) {
	fx := newThreadFixture(t)
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	body := contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/threads = %d %s, want 201", rec.Code, rec.Body.String())
	}
	if calls := fx.ctl.calls("config/external_agents"); len(calls) != 0 {
		t.Fatalf("a Marshal thread read external agents: %v", calls)
	}
}

func TestAccountOwnerIsRefusedBeforePermission(t *testing.T) {
	fx := newThreadFixture(t)
	answer := ownerExternalAgents(map[string]any{
		"claude@sam": ownerAgentEntry("Claude Agent (Sam)", "sam@example.com", true),
	})
	answer["allowed"] = false
	fx.ctl.results["config/external_agents"] = answer
	fx.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	body := map[string]any{
		"projectId": fx.projectA, "runner": "claude@sam",
		"message": map[string]string{"requestId": "req-1", "text": "hello"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, map[string]string{"X-Auth-User": "bob"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("another person's start = %d %s, want 403", rec.Code, rec.Body.String())
	}
	var refusal map[string]string
	decodeBody(t, rec, &refusal)
	if refusal["code"] != "account_owner" {
		t.Fatalf("code = %q, want account_owner", refusal["code"])
	}
}

func TestThreadPermissionWords(t *testing.T) {
	cases := []struct {
		name  string
		roots []string
		want  string
	}{
		{"one", []string{"/home/u/a"}, "Claude Agent may not run in /home/u/a yet."},
		{"two", []string{"/home/u/a", "/home/u/b"}, "Claude Agent may not run in /home/u/a and 1 other project yet."},
		{"three", []string{"/home/u/a", "/home/u/b", "/home/u/c"}, "Claude Agent may not run in /home/u/a and 2 other projects yet."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ErrThreadPermission{Title: "Claude Agent", Roots: tc.roots}.Error()
			if got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}
