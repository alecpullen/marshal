package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

// externalAccessFixture is a bridge with a factory journal, one registered
// project and an enrollment that asks for an external agent's narrowed access.
type externalAccessFixture struct {
	*factoryDefaultsFixture
	t         *testing.T
	projectID string
	seq       int
}

func newExternalAccessFixture(t *testing.T) *externalAccessFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	f.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("the registered project has no id")
	}
	return &externalAccessFixture{factoryDefaultsFixture: f, t: t, projectID: projectID}
}

func (fx *externalAccessFixture) register(t *testing.T, root, sessionID string) {
	t.Helper()
	if root == "" {
		root = fx.root
	}
	if err := fx.fleet.ws.PutAgent(Agent{
		ID: "agent-" + sessionID, Project: root, SessionID: sessionID,
		OwnerID: DefaultOwnerID, Origin: "cli",
	}); err != nil {
		t.Fatal(err)
	}
}

func (fx *externalAccessFixture) enrollExternal(t *testing.T, root, sessionID string) string {
	t.Helper()
	fx.register(t, root, sessionID)
	resp, err := fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
		ProjectRoot: root, SessionID: sessionID, External: true,
	})
	if err != nil || resp.State != marshalStateConnected || resp.Token == "" {
		t.Fatalf("enroll external = (%+v, %v)", resp, err)
	}
	if !resp.External {
		t.Fatalf("the enrollment answer did not say external: %+v", resp)
	}
	return resp.Token
}

func (fx *externalAccessFixture) enrollProject(t *testing.T, root, sessionID string) string {
	t.Helper()
	fx.register(t, root, sessionID)
	resp, err := fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
		ProjectRoot: root, SessionID: sessionID,
	})
	if err != nil || resp.State != marshalStateConnected || resp.Token == "" {
		t.Fatalf("enroll project = (%+v, %v)", resp, err)
	}
	if resp.External {
		t.Fatalf("a project session's answer said external: %+v", resp)
	}
	return resp.Token
}

func (fx *externalAccessFixture) ok(t *testing.T, token, tool string, args any) map[string]any {
	t.Helper()
	return factoryToolOK(t, fx.srv, token, tool, args)
}

func externalDraftConfig() map[string]any {
	return map[string]any{
		"repoId":                   "repo-1",
		"targetBranch":             "main",
		"native":                   true,
		"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
		"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
		"noRequiredCiAcknowledged": true,
	}
}

func (fx *externalAccessFixture) createArgs(projectID, requestID string, extra map[string]any) map[string]any {
	fx.seq++
	args := map[string]any{
		"projectId": projectID,
		"requestId": requestID,
		"title":     "Add the thing",
		"plan":      "implement the thing",
		"spec":      "the specification",
		"config":    externalDraftConfig(),
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func externalSubmitArgs(projectID, requestID string, keys ...string) map[string]any {
	plans := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		plans = append(plans, map[string]any{
			"key": key, "title": "Add " + key,
			"plan": "implement " + key, "spec": "the specification for " + key,
			"config": externalDraftConfig(),
		})
	}
	return map[string]any{
		"projectId": projectID, "requestId": requestID,
		"title": "The feature", "plans": plans,
	}
}

func (fx *externalAccessFixture) setDefault(t *testing.T, access MarshalFactoryAccess) {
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

func (fx *externalAccessFixture) setOverride(t *testing.T, projectID, sessionID string, access MarshalFactoryAccess) {
	t.Helper()
	current := marshalAccessState(projectID, sessionID, "", MarshalFactoryAccess{})
	if state, ok := fx.fleet.ws.marshalAccessOverride(projectID, sessionID, ""); ok {
		current = state
	}
	wrote, _, err := fx.srv.factoryAuth.putMarshalAccessOverride(projectID, sessionID, "", access, current.Version)
	if err != nil || !wrote {
		t.Fatalf("put override: wrote=%v err=%v", wrote, err)
	}
}

func externalToolsList(t *testing.T, s *Server, token string) []string {
	t.Helper()
	out := callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(listed.Tools))
	for _, def := range listed.Tools {
		names = append(names, def.Name)
	}
	return names
}

func TestExternalSessionMayDoItsWork(t *testing.T) {
	fx := newExternalAccessFixture(t)
	token := fx.enrollExternal(t, "", "external-1")

	fx.ok(t, token, factoryToolProjects, map[string]any{})
	fx.ok(t, token, factoryToolDefaults, map[string]any{"projectId": fx.projectID})
	fx.ok(t, token, factoryToolList, map[string]any{"projectId": fx.projectID})
	fx.ok(t, token, factoryToolStatus, map[string]any{"projectId": fx.projectID})
	fx.ok(t, token, factoryToolHealth, map[string]any{"projectId": fx.projectID})
	fx.ok(t, token, factoryToolQueue, map[string]any{"projectId": fx.projectID})

	dry := fx.createArgs(fx.projectID, "ext-dry", map[string]any{"dryRun": true})
	fx.ok(t, token, factoryToolCreateDraft, dry)
	if len(fx.store.List()) != 0 {
		t.Fatal("a dry run created an item")
	}

	created := fx.ok(t, token, factoryToolCreateDraft, fx.createArgs(fx.projectID, "ext-create", nil))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("create result = %v, want an item id", created)
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatalf("get created item: %v", err)
	}
	fx.ok(t, token, factoryToolGet, map[string]any{"projectId": fx.projectID, "itemId": itemID})
	fx.ok(t, token, factoryToolTimeline, map[string]any{"projectId": fx.projectID, "itemId": itemID})
	fx.ok(t, token, factoryToolActivity, map[string]any{"projectId": fx.projectID, "itemId": itemID})
	fx.ok(t, token, factoryToolTranscript, map[string]any{"projectId": fx.projectID, "itemId": itemID})

	fx.ok(t, token, factoryToolSubmitPlans, externalSubmitArgs(fx.projectID, "ext-submit", "one", "two"))

	fx.ok(t, token, factoryToolUpdateDraft, fx.createArgs(fx.projectID, "ext-update", map[string]any{
		"itemId": itemID, "expectedVersion": item.Version,
		"plan": "implement the revised thing",
	}))
}

func TestExternalSessionIsRefusedEverythingElse(t *testing.T) {
	fx := newExternalAccessFixture(t)
	token := fx.enrollExternal(t, "", "external-1")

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
	if len(full) < len(externalTools) {
		t.Fatalf("the full tool list has %d names, fewer than externalTools (%d)", len(full), len(externalTools))
	}
	for name := range full {
		if externalTools[name] {
			continue
		}
		code := factoryToolErrorCode(t, fx.srv, token, name, map[string]any{})
		if code == "" {
			t.Errorf("%s was not refused", name)
		}
	}
}

func TestExternalSessionCannotBeWidened(t *testing.T) {
	fx := newExternalAccessFixture(t)
	sessionID := "external-1"
	token := fx.enrollExternal(t, "", sessionID)
	directed := factoryAuthorityUserDirected
	all := MarshalFactoryAccess{
		Read: boolPtr(true), CreateDraft: boolPtr(true), EditDraft: boolPtr(true),
		AnswerQuestion: boolPtr(true), ApproveAndQueue: boolPtr(true), ApprovalAuthority: &directed,
		Operate: boolPtr(true), OperateAuthority: &directed,
		Merge: boolPtr(true), MergeAuthority: &directed,
	}
	fx.setDefault(t, all)
	fx.setOverride(t, fx.projectID, sessionID, all)

	status, err := fx.srv.factoryAuth.marshalStatus(MarshalSessionBinding{
		InstanceID: testMarshalSocket, ProjectID: fx.projectID, SessionID: sessionID,
		Generation: "4242:1700000000000", External: true,
	})
	if err != nil {
		t.Fatalf("marshalStatus: %v", err)
	}
	if !marshalAccessAllows(status.Access, factoryCapabilityRead) ||
		!marshalAccessAllows(status.Access, factoryCapabilityCreateDraft) ||
		!marshalAccessAllows(status.Access, factoryCapabilityEditDraft) {
		t.Fatalf("the external session lost its allowed capabilities: %+v", status.Access)
	}
	for _, capability := range []string{
		factoryCapabilityApproveAndQueue, factoryCapabilityOperate,
		factoryCapabilityMerge, factoryCapabilityAnswerQuestion,
	} {
		if marshalAccessAllows(status.Access, capability) {
			t.Fatalf("external access was widened to %s: %+v", capability, status.Access)
		}
	}
	// The widening reaches no tool either.
	args := map[string]any{
		"projectId": fx.projectID, "itemId": "x", "requestId": "approve-1",
		"expectedVersion": 1, "authority": factoryAuthorityUserDirected,
	}
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolApproveAndQueue, args); code == "" {
		t.Fatal("approve was not refused")
	}
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolDiscard, map[string]any{}); code == "" {
		t.Fatal("discard was not refused")
	}
}

func TestExternalSessionFollowsTheProject(t *testing.T) {
	fx := newExternalAccessFixture(t)
	token := fx.enrollExternal(t, "", "external-1")
	item, err := fx.store.Create(fx.handoff("person-item", fx.root), time.Now().UTC())
	if err != nil {
		t.Fatalf("seed item: %v", err)
	}

	// createDraft off refuses create, submit and update.
	fx.setDefault(t, MarshalFactoryAccess{CreateDraft: boolPtr(false)})
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolCreateDraft, fx.createArgs(fx.projectID, "denied-create", nil)); code == "" {
		t.Fatal("create was not refused with createDraft off")
	}
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolSubmitPlans, externalSubmitArgs(fx.projectID, "denied-submit", "one")); code == "" {
		t.Fatal("submit was not refused with createDraft off")
	}
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolUpdateDraft, fx.createArgs(fx.projectID, "denied-update", map[string]any{
		"itemId": item.ID, "expectedVersion": item.Version,
	})); code == "" {
		t.Fatal("update was not refused with createDraft off")
	}

	// read off refuses each read.
	fx.setDefault(t, MarshalFactoryAccess{Read: boolPtr(false), CreateDraft: boolPtr(true)})
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{factoryToolDefaults, map[string]any{"projectId": fx.projectID}},
		{factoryToolList, map[string]any{"projectId": fx.projectID}},
		{factoryToolGet, map[string]any{"projectId": fx.projectID, "itemId": item.ID}},
		{factoryToolStatus, map[string]any{"projectId": fx.projectID}},
		{factoryToolHealth, map[string]any{"projectId": fx.projectID}},
		{factoryToolQueue, map[string]any{"projectId": fx.projectID}},
		{factoryToolActivity, map[string]any{"projectId": fx.projectID}},
		{factoryToolTimeline, map[string]any{"projectId": fx.projectID, "itemId": item.ID}},
		{factoryToolTranscript, map[string]any{"projectId": fx.projectID, "itemId": item.ID}},
	} {
		if code := factoryToolErrorCode(t, fx.srv, token, call.tool, call.args); code == "" {
			t.Errorf("%s was not refused with read off", call.tool)
		}
	}
}

func TestExternalSessionCannotTouchOthersDrafts(t *testing.T) {
	fx := newExternalAccessFixture(t)
	tokenA := fx.enrollExternal(t, "", "external-a")
	tokenB := fx.enrollExternal(t, "", "external-b")

	createdB := fx.ok(t, tokenB, factoryToolCreateDraft, fx.createArgs(fx.projectID, "b-create", nil))
	itemB, _ := createdB["itemId"].(string)
	if itemB == "" {
		t.Fatal("session B created no item")
	}
	person, err := fx.store.Create(fx.handoff("person-create", fx.root), time.Now().UTC())
	if err != nil {
		t.Fatalf("create person draft: %v", err)
	}
	// A draft in another project.
	rootC := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootC); err != nil {
		t.Fatal(err)
	}
	otherReq := factoryReqNamed("other-project", "Other project draft")
	otherReq.Config.ProjectRoot = rootC
	otherItem, err := fx.store.Create(otherReq, time.Now().UTC())
	if err != nil {
		t.Fatalf("create draft in another project: %v", err)
	}

	for _, itemID := range []string{itemB, person.ID, otherItem.ID} {
		args := fx.createArgs(fx.projectID, "a-update-"+itemID, map[string]any{
			"itemId": itemID, "expectedVersion": 1, "plan": "a plan",
		})
		if code := factoryToolErrorCode(t, fx.srv, tokenA, factoryToolUpdateDraft, args); code != factoryCodeNotFound {
			t.Fatalf("session A updating %s: code = %q, want not_found", itemID, code)
		}
	}
	// Session B still revises its own draft.
	current, err := fx.store.Get(itemB)
	if err != nil {
		t.Fatal(err)
	}
	fx.ok(t, tokenB, factoryToolUpdateDraft, fx.createArgs(fx.projectID, "b-update", map[string]any{
		"itemId": itemB, "expectedVersion": current.Version, "plan": "b plan 2",
	}))
}

func TestExternalSessionListsOnlyItsTools(t *testing.T) {
	fx := newExternalAccessFixture(t)
	token := fx.enrollExternal(t, "", "external-1")
	got := map[string]bool{}
	for _, name := range externalToolsList(t, fx.srv, token) {
		got[name] = true
	}
	if len(got) != len(externalTools) {
		t.Fatalf("tools/list offered %d tools, want %d: %v", len(got), len(externalTools), got)
	}
	for name := range externalTools {
		if !got[name] {
			t.Errorf("tools/list lacks %s", name)
		}
	}
}

func TestProjectSessionAccessIsUnchanged(t *testing.T) {
	fx := newExternalAccessFixture(t)
	token := fx.enrollProject(t, "", "project-1")
	names := externalToolsList(t, fx.srv, token)
	seen := map[string]bool{}
	for _, name := range names {
		seen[name] = true
	}
	if !seen["spawn"] || !seen[factoryToolCreateDraft] {
		t.Fatalf("a project session's tools/list lost its tools: %v", names)
	}
	// The project session may still act as it always did.
	created := fx.ok(t, token, factoryToolCreateDraft, fx.createArgs(fx.projectID, "project-create", nil))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("create result = %v, want an item id", created)
	}
}

// TestExternalAdmitToolRefusesNames checks admitExternalCall directly: a name
// outside the list is refused whatever it is.
func TestExternalAdmitToolRefusesNames(t *testing.T) {
	fx := newExternalAccessFixture(t)
	binding := MarshalSessionBinding{
		InstanceID: testMarshalSocket, ProjectID: fx.projectID, SessionID: "external-1",
		Generation: "4242:1700000000000", External: true,
	}
	if err := fx.srv.admitExternalCall(binding, "spawn", json.RawMessage(`{}`)); err == nil {
		t.Fatal("spawn was admitted to an external session")
	}
	if err := fx.srv.admitExternalCall(binding, factoryToolList, json.RawMessage(`{"projectId":"x"}`)); err != nil {
		t.Fatalf("factory_list was refused: %v", err)
	}
}
