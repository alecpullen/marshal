package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// threadAccessFixture is a bridge with a real factory journal, one registered
// project and its thread store.
type threadAccessFixture struct {
	*factoryDefaultsFixture
	t         *testing.T
	projectID string
	seq       int
}

func newThreadAccessFixture(t *testing.T) *threadAccessFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("the registered project has no id")
	}
	return &threadAccessFixture{factoryDefaultsFixture: f, t: t, projectID: projectID}
}

func (fx *threadAccessFixture) threads() *threadService {
	fx.t.Helper()
	svc, err := fx.srv.threadAvailable()
	if err != nil {
		fx.t.Fatalf("threads unavailable: %v", err)
	}
	return svc
}

// newThread creates a thread whose session is already stored, with the given
// projects (none means any project).
func (fx *threadAccessFixture) newThread(projectIDs ...string) threadRecord {
	fx.t.Helper()
	fx.seq++
	rec, created, err := fx.threads().store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{
			RequestID: fmt.Sprintf("thread-req-%d", fx.seq),
			Text:      "plan the thing",
		},
	}, nil)
	if err != nil || !created {
		fx.t.Fatalf("create thread = (%+v, %v, %v)", rec, created, err)
	}
	sessionID := fmt.Sprintf("thread-session-%d", fx.seq)
	updated, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
		r.ProjectIDs = append([]string(nil), projectIDs...)
		r.SessionID = sessionID
		return true
	})
	if err != nil {
		fx.t.Fatalf("update thread: %v", err)
	}
	return updated
}

func (fx *threadAccessFixture) enroll(t *testing.T, rec threadRecord) string {
	t.Helper()
	resp, err := fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
		ProjectRoot: fx.threads().store.WorkDir(rec.ID),
		SessionID:   rec.SessionID,
	})
	if err != nil || resp.State != marshalStateConnected || resp.Token == "" {
		t.Fatalf("enroll thread = (%+v, %v)", resp, err)
	}
	return resp.Token
}

func (fx *threadAccessFixture) ok(t *testing.T, token, tool string, args any) map[string]any {
	t.Helper()
	return factoryToolOK(t, fx.srv, token, tool, args)
}

func threadTestProposal(projectID, requestID string, extra map[string]any) map[string]any {
	args := map[string]any{
		"projectId": projectID,
		"requestId": requestID,
		"title":     "Add the thing",
		"config": map[string]any{
			"repoId":                   "repo-1",
			"targetBranch":             "main",
			"native":                   true,
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCiAcknowledged": true,
		},
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func (fx *threadAccessFixture) saveDocument(t *testing.T, token string, args map[string]any) string {
	t.Helper()
	value := fx.ok(t, token, threadToolSaveDocument, args)
	doc, _ := value["document"].(map[string]any)
	id, _ := doc["id"].(string)
	if id == "" {
		t.Fatalf("saved document = %v, want an id", value)
	}
	return id
}

func TestThreadMayDoItsWork(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	projects := fx.ok(t, token, factoryToolProjects, map[string]any{})
	if projects["projects"] == nil {
		t.Fatalf("factory_projects = %v", projects)
	}
	fx.ok(t, token, factoryToolList, map[string]any{"projectId": fx.projectID})

	specID := fx.saveDocument(t, token, map[string]any{
		"kind": "spec", "title": "Spec", "text": "the specification",
	})
	planID := fx.saveDocument(t, token, map[string]any{
		"kind": "plan", "title": "Plan 1", "text": "implement the thing", "order": 1,
	})

	dry := threadTestProposal(fx.projectID, "dry-create", map[string]any{
		"planDocument": planID, "specDocument": specID, "dryRun": true,
	})
	fx.ok(t, token, factoryToolCreateDraft, dry)
	if len(fx.store.List()) != 0 {
		t.Fatal("a dry run created an item")
	}

	create := threadTestProposal(fx.projectID, "create-1", map[string]any{
		"planDocument": planID, "specDocument": specID,
	})
	created := fx.ok(t, token, factoryToolCreateDraft, create)
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("create result = %v, want an item id", created)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatalf("get created item: %v", err)
	}
	if item.Draft.Plan != "implement the thing" || item.Draft.Spec != "the specification" {
		t.Fatalf("draft text = %q / %q, want the documents' text", item.Draft.Plan, item.Draft.Spec)
	}
	if len(item.History) == 0 || item.History[0].Provenance == nil || item.History[0].Provenance.ThreadID != rec.ID {
		t.Fatalf("created item provenance = %+v, want thread %s", item.History, rec.ID)
	}
	current, _ := fx.threads().store.Get(rec.ID)
	if len(current.ItemIDs) != 1 || current.ItemIDs[0] != itemID {
		t.Fatalf("thread itemIds = %v, want [%s]", current.ItemIDs, itemID)
	}

	revised := fx.saveDocument(t, token, map[string]any{
		"document": planID, "kind": "plan", "title": "Plan 1",
		"text": "implement the revised thing", "order": 1, "expected": 1,
	})
	if revised != planID {
		t.Fatalf("revised document id = %q, want %q", revised, planID)
	}
	update := threadTestProposal(fx.projectID, "update-1", map[string]any{
		"itemId": itemID, "expectedVersion": item.Version,
		"planDocument": planID, "specDocument": specID,
	})
	fx.ok(t, token, factoryToolUpdateDraft, update)
	updated, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatalf("get updated item: %v", err)
	}
	if updated.Draft.Plan != "implement the revised thing" {
		t.Fatalf("updated plan = %q, want the revised document text", updated.Draft.Plan)
	}
}

func TestThreadIsRefusedEverythingElse(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	full := map[string]bool{}
	add := func(defs []map[string]any) {
		for _, def := range defs {
			if name, _ := def["name"].(string); name != "" {
				full[name] = true
			}
		}
	}
	add(mcpToolDefinitions())
	add(coordinatorMCPToolDefinitions())
	add(coordinatorHandoffToolDefinitions())
	add(threadDocumentToolDefinitions())
	if len(full) < len(threadTools) {
		t.Fatalf("the full tool list has %d names, fewer than threadTools (%d)", len(full), len(threadTools))
	}
	for name := range full {
		if threadTools[name] {
			continue
		}
		code := factoryToolErrorCode(t, fx.srv, token, name, map[string]any{})
		if code != factoryCodeDenied && code != factoryCodeInvalidInput {
			t.Errorf("%s: failure code = %q, want a refusal", name, code)
		}
	}
}

func (fx *threadAccessFixture) setDefault(t *testing.T, access MarshalFactoryAccess) {
	t.Helper()
	current := marshalAccessState(fx.projectID, "", "", MarshalFactoryAccess{})
	if state, ok := fx.fleet.ws.marshalAccessDefault(fx.projectID); ok {
		current = state
	}
	wrote, _, err := fx.srv.factoryAuth.putMarshalAccessDefault(fx.projectID, access, current.Version)
	if err != nil || !wrote {
		t.Fatalf("put default: wrote=%v err=%v", wrote, err)
	}
}

func (fx *threadAccessFixture) setOverride(t *testing.T, sessionID string, access MarshalFactoryAccess) {
	t.Helper()
	current := marshalAccessState(fx.projectID, sessionID, "", MarshalFactoryAccess{})
	if state, ok := fx.fleet.ws.marshalAccessOverride(fx.projectID, sessionID, ""); ok {
		current = state
	}
	wrote, _, err := fx.srv.factoryAuth.putMarshalAccessOverride(fx.projectID, sessionID, "", access, current.Version)
	if err != nil || !wrote {
		t.Fatalf("put override: wrote=%v err=%v", wrote, err)
	}
}

func TestThreadCannotBeWidened(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	directed := factoryAuthorityUserDirected
	all := MarshalFactoryAccess{
		Read: boolPtr(true), CreateDraft: boolPtr(true), EditDraft: boolPtr(true),
		AnswerQuestion: boolPtr(true), ApproveAndQueue: boolPtr(true), ApprovalAuthority: &directed,
		Operate: boolPtr(true), OperateAuthority: &directed,
		Merge: boolPtr(true), MergeAuthority: &directed,
	}
	fx.setDefault(t, all)
	fx.setOverride(t, rec.SessionID, all)

	status, err := fx.srv.factoryAuth.marshalStatus(MarshalSessionBinding{
		InstanceID: testMarshalSocket, ProjectID: fx.projectID, SessionID: rec.SessionID,
		ThreadID: rec.ID, Generation: "4242:1700000000000",
	})
	if err != nil {
		t.Fatalf("marshalStatus: %v", err)
	}
	if !marshalAccessAllows(status.Access, factoryCapabilityRead) ||
		!marshalAccessAllows(status.Access, factoryCapabilityCreateDraft) ||
		!marshalAccessAllows(status.Access, factoryCapabilityEditDraft) {
		t.Fatalf("thread lost its allowed capabilities: %+v", status.Access)
	}
	for _, capability := range []string{
		factoryCapabilityApproveAndQueue, factoryCapabilityOperate,
		factoryCapabilityMerge, factoryCapabilityAnswerQuestion,
	} {
		if marshalAccessAllows(status.Access, capability) {
			t.Fatalf("thread access was widened to %s: %+v", capability, status.Access)
		}
	}
	// The same widening reaches no tool: approve is refused.
	args := map[string]any{
		"projectId": fx.projectID, "itemId": "x", "requestId": "approve-1",
		"expectedVersion": 1, "authority": factoryAuthorityUserDirected,
	}
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolApproveAndQueue, args); code == "" {
		t.Fatal("approve was not refused")
	}
}

func TestThreadProjectDenialHolds(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.setDefault(t, MarshalFactoryAccess{Read: boolPtr(true), CreateDraft: boolPtr(false)})
	args := threadTestProposal(fx.projectID, "denied-create", map[string]any{
		"plan": "implement", "spec": "the spec",
	})
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolCreateDraft, args); code == "" {
		t.Fatal("create was not refused")
	}
}

func TestThreadCannotTouchOthersDrafts(t *testing.T) {
	fx := newThreadAccessFixture(t)
	threadA := fx.newThread(fx.projectID)
	tokenA := fx.enroll(t, threadA)
	threadB := fx.newThread(fx.projectID)
	tokenB := fx.enroll(t, threadB)

	createdB := fx.ok(t, tokenB, factoryToolCreateDraft, threadTestProposal(fx.projectID, "b-create", map[string]any{
		"plan": "b plan", "spec": "b spec",
	}))
	itemB, _ := createdB["itemId"].(string)
	if itemB == "" {
		t.Fatal("thread B created no item")
	}
	// A person's draft, with no thread provenance.
	plain, err := fx.store.Create(fx.handoff("person-create", fx.root), time.Now().UTC())
	if err != nil {
		t.Fatalf("create person draft: %v", err)
	}
	for _, itemID := range []string{itemB, plain.ID} {
		update := threadTestProposal(fx.projectID, "a-update-"+itemID, map[string]any{
			"itemId": itemID, "expectedVersion": 1,
			"plan": "a plan", "spec": "a spec",
		})
		if code := factoryToolErrorCode(t, fx.srv, tokenA, factoryToolUpdateDraft, update); code != factoryCodeNotFound {
			t.Fatalf("thread A updating %s: code = %q, want not_found", itemID, code)
		}
	}
	// Thread B still revises its own draft.
	fx.ok(t, tokenB, factoryToolUpdateDraft, threadTestProposal(fx.projectID, "b-update", map[string]any{
		"itemId": itemB, "expectedVersion": 1, "plan": "b plan 2", "spec": "b spec",
	}))
}

func TestThreadStaysInItsProjects(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rootB := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootB); err != nil {
		t.Fatal(err)
	}
	projectB, ok := fx.fleet.ws.ProjectID(rootB)
	if !ok || projectB == fx.projectID {
		t.Fatal("second project has no distinct id")
	}

	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.ok(t, token, factoryToolList, map[string]any{"projectId": fx.projectID})
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolList, map[string]any{"projectId": projectB}); code != factoryCodeNotFound {
		t.Fatalf("another project's list: code = %q, want not_found", code)
	}
	args := threadTestProposal(projectB, "other-create", map[string]any{"plan": "p", "spec": "s"})
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolCreateDraft, args); code != factoryCodeNotFound {
		t.Fatalf("draft in another project: code = %q, want not_found", code)
	}

	// An any-project thread reaches a project added later.
	anyRec := fx.newThread()
	anyToken := fx.enroll(t, anyRec)
	rootC := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootC); err != nil {
		t.Fatal(err)
	}
	projectC, _ := fx.fleet.ws.ProjectID(rootC)
	fx.ok(t, anyToken, factoryToolList, map[string]any{"projectId": projectC})
}

func TestThreadAccessEndsWithTheThread(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.ok(t, token, factoryToolList, map[string]any{"projectId": fx.projectID})

	closeRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("close = %d %s", closeRec.Code, closeRec.Body.String())
	}
	call := func(s *Server, tok string) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factory_list","arguments":{"projectId":"` + fx.projectID + `"}}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := call(fx.srv, token); code != http.StatusUnauthorized {
		t.Fatalf("closed thread credential = %d, want 401", code)
	}

	// A restart loses the enrollment too.
	other := fx.newThread(fx.projectID)
	otherToken := fx.enroll(t, other)
	restarted := NewServer(fx.fleet, noCoordinatorWorker{}, fx.api)
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	if code := call(restarted, otherToken); code != http.StatusUnauthorized {
		t.Fatalf("pre-restart credential = %d, want 401", code)
	}
}

func TestThreadDraftsAreItsOwnAfterANewSession(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	created := fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "create-1", map[string]any{
		"plan": "first plan", "spec": "spec",
	}))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatal("create produced no item id")
	}
	// Replace the session and enroll again.
	updated, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
		r.SessionID = "thread-session-replaced"
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	newToken := fx.enroll(t, updated)
	if newToken == token {
		t.Fatal("a new session reused the old credential")
	}
	fx.ok(t, newToken, factoryToolUpdateDraft, threadTestProposal(fx.projectID, "update-after-new-session", map[string]any{
		"itemId": itemID, "expectedVersion": 1, "plan": "revised plan", "spec": "spec",
	}))
}

func TestThreadToolListIsExact(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	fx.srv.ServeHTTP(res, req)
	var out rpcResponse
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode tools/list: %v (%s)", err, res.Body)
	}
	raw, _ := json.Marshal(out.Result)
	var listed struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("decode tools: %v (%s)", err, raw)
	}
	got := map[string]bool{}
	for _, def := range listed.Tools {
		name, _ := def["name"].(string)
		got[name] = true
		if name == factoryToolCreateDraft || name == factoryToolUpdateDraft {
			schema, _ := def["inputSchema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			if props["planDocument"] == nil || props["specDocument"] == nil {
				t.Errorf("%s schema lacks planDocument/specDocument: %v", name, props)
			}
		}
	}
	if len(got) != len(threadTools) {
		t.Fatalf("tools/list offered %d tools, want %d: %v", len(got), len(threadTools), got)
	}
	for name := range threadTools {
		if !got[name] {
			t.Errorf("tools/list lacks %s", name)
		}
	}
}

func TestThreadRefusesBothPlanForms(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	planID := fx.saveDocument(t, token, map[string]any{
		"kind": "plan", "title": "Plan 1", "text": "the plan", "order": 1,
	})
	args := threadTestProposal(fx.projectID, "both-forms", map[string]any{
		"planDocument": planID, "plan": "the plan text", "spec": "the spec",
	})
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolCreateDraft, args); code != factoryCodeInvalidInput {
		t.Fatalf("both forms: code = %q, want invalid_input", code)
	}
}

func TestThreadWithDraftsIsNotDeleted(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "create-1", map[string]any{
		"plan": "p", "spec": "s",
	}))
	del := doReq(t, fx.srv, http.MethodDelete, "/api/threads/"+rec.ID, nil, nil)
	if del.Code != http.StatusConflict || !strings.Contains(del.Body.String(), "submitted") {
		t.Fatalf("delete with drafts = %d %s, want 409 submitted", del.Code, del.Body.String())
	}
}
