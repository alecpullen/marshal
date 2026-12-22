package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// These tests are Task 4 of always-on Marshal stage 1: the primary
// conversation enrolls as the coordinator, reaches every project in its task's
// scope under each project's own access, and a project session cannot move.

// coordinatorBindingFixture is one daemon with three registered projects, a
// real FactoryAPI and factory journal, and a fake project-child seam, so a
// coordinator enrollment runs against the real store and authorizer with no ACP
// process.
type coordinatorBindingFixture struct {
	t *testing.T
	s *Server
	*factoryDefaultsFixture
	projectID          string
	rootB, rootC       string
	projectB, projectC string
	// hook, when set, configures each fake child before the bridge uses it.
	hook func(root string, fake *fakeProjectChild)
}

func newCoordinatorBindingFixture(t *testing.T) *coordinatorBindingFixture {
	t.Helper()
	fx := &coordinatorBindingFixture{t: t, factoryDefaultsFixture: newFactoryDefaultsFixture(t)}
	fx.s = fx.srv
	projectA, ok := fx.fleet.ws.ProjectID(fx.root)
	if !ok {
		t.Fatal("project A has no id")
	}
	fx.projectID = projectA
	fx.rootB, fx.rootC = t.TempDir(), t.TempDir()
	for _, root := range []string{fx.rootB, fx.rootC} {
		if err := fx.fleet.ws.AddProject(root); err != nil {
			t.Fatalf("register project %s: %v", root, err)
		}
	}
	projectB, _ := fx.fleet.ws.ProjectID(fx.rootB)
	projectC, _ := fx.fleet.ws.ProjectID(fx.rootC)
	fx.projectB, fx.projectC = projectB, projectC
	fx.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	fx.fleet.newProjectChild = func(root, socket string) (*Child, error) {
		fake := newFakeProjectChild(socket)
		if fx.hook != nil {
			fx.hook(root, fake)
		}
		return &Child{Transport: fake, Dir: root}, nil
	}
	return fx
}

// enroll posts one enrollment request on the owner-only socket.
func (fx *coordinatorBindingFixture) enroll(root, sessionID string) (int, MarshalEnrollmentResponse, string) {
	fx.t.Helper()
	body, err := json.Marshal(MarshalEnrollmentRequest{ProjectRoot: root, SessionID: sessionID})
	if err != nil {
		fx.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, marshalEnrollPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	fx.srv.SocketHandler().ServeHTTP(rec, req)
	var out MarshalEnrollmentResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			fx.t.Fatalf("decode enrollment answer: %v (%s)", err, rec.Body)
		}
	}
	return rec.Code, out, strings.TrimSpace(rec.Body.String())
}

// principal resolves one credential the way mcpHandler resolves a /mcp request.
func (fx *coordinatorBindingFixture) principal(token string) (mcpPrincipal, bool) {
	fx.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return fx.srv.authenticateMCPPrincipal(req)
}

// enrolledClients is every client record enrollment minted.
func (fx *coordinatorBindingFixture) enrolledClients() []MCPClient {
	var out []MCPClient
	for _, c := range fx.fleet.ws.Clients() {
		if strings.HasPrefix(c.ID, marshalClientPrefix) {
			out = append(out, c)
		}
	}
	return out
}

// agent registers a project session association, as the server's own startup
// does for a session it launched.
func (fx *coordinatorBindingFixture) agent(id, root, sessionID string) {
	fx.t.Helper()
	if err := fx.fleet.ws.PutAgent(Agent{
		ID: id, Project: root, SessionID: sessionID,
		OwnerID: DefaultOwnerID, Origin: "cli",
	}); err != nil {
		fx.t.Fatal(err)
	}
}

// task opens one coordinator task over the given projects; none is the
// host-local scope, which covers every project this daemon registered. The
// task has not been opened yet, so its session id is empty.
func (fx *coordinatorBindingFixture) task(requestID string, projects ...string) contract.CoordinatorTask {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator unavailable: %v", err)
	}
	task, _, err := svc.store.Create(contract.CoordinatorCreateRequest{
		RequestID: requestID,
		Title:     "Marshal",
		Projects:  projects,
	})
	if err != nil {
		fx.t.Fatalf("create coordinator task: %v", err)
	}
	if task.SessionID != "" {
		task, err = svc.store.SetTaskSession(task.ID, "")
		if err != nil {
			fx.t.Fatalf("clear task session: %v", err)
		}
	}
	return task
}

// workDir returns the daemon-managed working directory of the task.
func (fx *coordinatorBindingFixture) workDir(taskID string) string {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator unavailable: %v", err)
	}
	dir, err := svc.store.WorkDir(taskID)
	if err != nil {
		fx.t.Fatalf("WorkDir(%s): %v", taskID, err)
	}
	return dir
}

// open marks the task's session as being opened, as coordinatorAgentEnsure
// does for the length of the open, and returns the release.
func (fx *coordinatorBindingFixture) open(taskID string) func() {
	fx.t.Helper()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		fx.t.Fatalf("coordinator unavailable: %v", err)
	}
	return svc.beginOpening(taskID)
}

// TestCoordinatorEnrolsOnlyWhileOpening pins that a claim on a coordinator
// task's working directory binds only for its session while the open is
// happening, or again when it is the stored session, and is refused otherwise.
func TestCoordinatorEnrolsOnlyWhileOpening(t *testing.T) {
	fx := newCoordinatorBindingFixture(t)
	task := fx.task("req-enrol", fx.projectID)
	workDir := fx.workDir(task.ID)

	// Before the daemon opens the session, a claim on the task's working
	// directory is refused.
	code, out, body := fx.enroll(workDir, "s-open")
	if code != http.StatusForbidden || out.State != "" {
		t.Fatalf("enrolling before the open = %d %+v (%s), want refused", code, out, body)
	}
	if clients := fx.enrolledClients(); len(clients) != 0 {
		t.Fatalf("a refused enrollment minted %d client records", len(clients))
	}

	// The opening mark is held for the length of the open: the enrollment
	// the agent makes during session/new binds to the task.
	var during MarshalEnrollmentResponse
	var duringErr error
	fx.hook = func(root string, fake *fakeProjectChild) {
		fake.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method != "session/new" {
				return nil, nil, false
			}
			during, duringErr = fx.srv.enrollMarshalSession(MarshalEnrollmentRequest{
				ProjectRoot: workDir, SessionID: "s-open",
			})
			return map[string]any{"sessionId": "s-open"}, nil, true
		}
	}
	if err := fx.s.coordinatorAgentEnsure(context.Background(), task); err != nil {
		t.Fatalf("coordinatorAgentEnsure: %v", err)
	}
	if duringErr != nil || during.State != marshalStateConnected {
		t.Fatalf("enrollment during the open = %+v (%v), want connected", during, duringErr)
	}
	if during.SessionID != "s-open" || during.ProjectID != fx.projectID {
		t.Fatalf("binding = %+v, want session s-open on %s", during, fx.projectID)
	}
	principal, ok := fx.principal(during.Token)
	if !ok || !principal.Builtin {
		t.Fatalf("the credential did not authenticate as built-in: %+v", principal)
	}
	if principal.Binding.CoordinatorTaskID != task.ID || principal.Binding.SessionID != "s-open" {
		t.Fatalf("binding = %+v, want coordinator task %s and session s-open", principal.Binding, task.ID)
	}

	// After the open the mark is gone: a different session is refused as
	// any other claim on the root, while the stored session re-enrolls.
	code, out, body = fx.enroll(workDir, "s-other")
	if code != http.StatusForbidden || out.State != "" {
		t.Fatalf("enrolling another session after the open = %d %+v (%s), want refused", code, out, body)
	}
	code, out, body = fx.enroll(workDir, "s-open")
	if code != http.StatusOK || out.State != marshalStateConnected {
		t.Fatalf("the stored session re-enrolling = %d %+v (%s), want connected", code, out, body)
	}
}

// TestCoordinatorReachesScopedProjects pins that a coordinator binding acts in
// every project its task's scope covers, each under that project's own access.
func TestCoordinatorReachesScopedProjects(t *testing.T) {
	fx := newCoordinatorBindingFixture(t)
	task := fx.task("req-reach", fx.projectID, fx.projectB)
	workDir := fx.workDir(task.ID)
	end := fx.open(task.ID)
	code, enrolled, body := fx.enroll(workDir, "s-reach")
	end()
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the coordinator = %d %+v (%s)", code, enrolled, body)
	}
	first := fx.projectID
	if fx.projectB < first {
		first = fx.projectB
	}
	if enrolled.ProjectID != first {
		t.Fatalf("binding project = %q, want the first scoped project %q", enrolled.ProjectID, first)
	}
	principal, ok := fx.principal(enrolled.Token)
	if !ok || !principal.Builtin {
		t.Fatalf("the credential did not authenticate as built-in: %+v", principal)
	}
	if principal.Binding.CoordinatorTaskID != task.ID {
		t.Fatalf("binding carries coordinator task %q, want %q", principal.Binding.CoordinatorTaskID, task.ID)
	}

	// factory_projects lists each scoped project with its own capabilities.
	projects := factoryToolOK(t, fx.s, enrolled.Token, factoryToolProjects, map[string]any{})
	entries, _ := projects["projects"].([]any)
	if len(entries) != 2 {
		t.Fatalf("factory_projects listed %v, want the two scoped projects", projects["projects"])
	}
	listed := map[string]map[string]any{}
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		id, _ := entry["projectId"].(string)
		listed[id] = entry
	}
	for _, projectID := range []string{fx.projectID, fx.projectB} {
		entry, ok := listed[projectID]
		if !ok {
			t.Fatalf("factory_projects did not list %s: %v", projectID, listed)
		}
		capabilities, _ := entry["capabilities"].([]any)
		held := map[string]bool{}
		for _, capability := range capabilities {
			s, _ := capability.(string)
			held[s] = true
		}
		if !held[factoryCapabilityRead] || !held[factoryCapabilityCreateDraft] {
			t.Fatalf("factory_projects for %s reported %v, want read and draft creation", projectID, capabilities)
		}
	}

	// A read works in the project the binding does not itself name.
	root, err := fx.s.authorizeToolRoot(principal.Client.ID, fx.projectB)
	if err != nil {
		t.Fatalf("authorizeToolRoot on the scoped project: %v", err)
	}
	if filepath.Clean(root) != filepath.Clean(fx.rootB) {
		t.Fatalf("authorizeToolRoot root = %q, want %q", root, fx.rootB)
	}
	if err := fx.s.authorizeToolRead(principal.Client.ID, fx.projectB, "app"); err != nil {
		t.Fatalf("authorizeToolRead on the scoped project: %v", err)
	}
	factoryToolOK(t, fx.s, enrolled.Token, factoryToolList, map[string]any{"projectId": fx.projectB})
	created := factoryToolOK(t, fx.s, enrolled.Token, factoryToolCreateDraft, map[string]any{
		"projectId": fx.projectB,
		"requestId": "coord-create-b",
		"title":     "Add the coordinator's draft",
		"plan":      "implement the change",
		"spec":      "the change's specification",
		"config": map[string]any{
			"repoId":                   "repo-1",
			"targetBranch":             "main",
			"native":                   true,
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCiAcknowledged": true,
		},
	})
	if created["projectId"] != fx.projectB {
		t.Fatalf("the draft was created on %v, want %s", created["projectId"], fx.projectB)
	}
}

// TestCoordinatorRefusedOutsideScope pins that a coordinator binding reaches
// only projects its task's scope covers: another registered project is refused
// and is not listed.
func TestCoordinatorRefusedOutsideScope(t *testing.T) {
	fx := newCoordinatorBindingFixture(t)
	task := fx.task("req-scope", fx.projectID)
	workDir := fx.workDir(task.ID)
	end := fx.open(task.ID)
	code, enrolled, body := fx.enroll(workDir, "s-scope")
	end()
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the coordinator = %d %+v (%s)", code, enrolled, body)
	}
	principal, ok := fx.principal(enrolled.Token)
	if !ok || !principal.Builtin {
		t.Fatalf("the credential did not authenticate as built-in: %+v", principal)
	}

	// factory_projects lists only the scoped project.
	projects := factoryToolOK(t, fx.s, enrolled.Token, factoryToolProjects, map[string]any{})
	entries, _ := projects["projects"].([]any)
	if len(entries) != 1 {
		t.Fatalf("factory_projects listed %v, want only %s", projects["projects"], fx.projectID)
	}
	entry, _ := entries[0].(map[string]any)
	if entry["projectId"] != fx.projectID {
		t.Fatalf("factory_projects listed %v, want %s", entry["projectId"], fx.projectID)
	}

	// A registered project outside the scope is refused everywhere.
	if _, err := fx.s.authorizeToolRoot(principal.Client.ID, fx.projectB); !errors.Is(err, errFactoryDenied) {
		t.Fatalf("authorizeToolRoot outside the scope = %v, want denied", err)
	}
	if err := fx.s.authorizeToolRead(principal.Client.ID, fx.projectB, "app"); !errors.Is(err, errFactoryDenied) {
		t.Fatalf("authorizeToolRead outside the scope = %v, want denied", err)
	}
	if code := factoryToolErrorCode(t, fx.s, enrolled.Token, factoryToolList, map[string]any{"projectId": fx.projectB}); code != factoryCodeNotFound {
		t.Fatalf("factory_list outside the scope = %q, want %q", code, factoryCodeNotFound)
	}
	// And the project the binding names still reads.
	if err := fx.s.authorizeToolRead(principal.Client.ID, fx.projectID, "app"); err != nil {
		t.Fatalf("authorizeToolRead on the scoped project: %v", err)
	}
}

// TestCoordinatorHonoursProjectDenial pins that each call resolves the one
// project's access under the policy lock: a project that denies Marshal stays
// denied while its sibling still works.
func TestCoordinatorHonoursProjectDenial(t *testing.T) {
	fx := newCoordinatorBindingFixture(t)
	task := fx.task("req-deny", fx.projectID, fx.projectB)
	workDir := fx.workDir(task.ID)
	end := fx.open(task.ID)
	code, enrolled, body := fx.enroll(workDir, "s-deny")
	end()
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the coordinator = %d %+v (%s)", code, enrolled, body)
	}
	principal, ok := fx.principal(enrolled.Token)
	if !ok || !principal.Builtin {
		t.Fatalf("the credential did not authenticate as built-in: %+v", principal)
	}

	// The second scoped project denies Marshal's read.
	version := marshalAccessState(fx.projectB, "", "", MarshalFactoryAccess{}).Version
	wrote, _, err := fx.s.factoryAuth.putMarshalAccessDefault(fx.projectB, MarshalFactoryAccess{Read: boolPtr(false)}, version)
	if err != nil || !wrote {
		t.Fatalf("denying read on %s: wrote %v, err %v", fx.projectB, wrote, err)
	}

	if _, err := fx.s.authorizeToolRoot(principal.Client.ID, fx.projectB); !errors.Is(err, errFactoryDenied) {
		t.Fatalf("authorizeToolRoot on the denied project = %v, want denied", err)
	}
	if err := fx.s.authorizeToolRead(principal.Client.ID, fx.projectB, "app"); !errors.Is(err, errFactoryDenied) {
		t.Fatalf("authorizeToolRead on the denied project = %v, want denied", err)
	}
	if code := factoryToolErrorCode(t, fx.s, enrolled.Token, factoryToolList, map[string]any{"projectId": fx.projectB}); code != factoryCodeDenied {
		t.Fatalf("factory_list on the denied project = %q, want %q", code, factoryCodeDenied)
	}

	// The sibling project still works, and lists only the capabilities its
	// own access holds.
	if _, err := fx.s.authorizeToolRoot(principal.Client.ID, fx.projectID); err != nil {
		t.Fatalf("authorizeToolRoot on the sibling project: %v", err)
	}
	projects := factoryToolOK(t, fx.s, enrolled.Token, factoryToolProjects, map[string]any{})
	entries, _ := projects["projects"].([]any)
	if len(entries) != 2 {
		t.Fatalf("factory_projects listed %v, want both scoped projects", projects["projects"])
	}
	listed := map[string]map[string]any{}
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		id, _ := entry["projectId"].(string)
		listed[id] = entry
	}
	capabilitiesOf := func(entry map[string]any) map[string]bool {
		out := map[string]bool{}
		capabilities, _ := entry["capabilities"].([]any)
		for _, capability := range capabilities {
			s, _ := capability.(string)
			out[s] = true
		}
		return out
	}
	held := capabilitiesOf(listed[fx.projectB])
	if held[factoryCapabilityRead] {
		t.Fatalf("factory_projects reported read on %s while it denies Marshal: %v", fx.projectB, held)
	}
	sibling := capabilitiesOf(listed[fx.projectID])
	if !sibling[factoryCapabilityRead] {
		t.Fatalf("factory_projects dropped read on the sibling %s: %v", fx.projectID, sibling)
	}
}

// TestProjectSessionStillCannotMoveProjects pins that a project session's
// binding still names its one project: it cannot act in another project.
func TestProjectSessionStillCannotMoveProjects(t *testing.T) {
	fx := newCoordinatorBindingFixture(t)
	fx.agent("a1", fx.root, "s-project")
	code, enrolled, body := fx.enroll(fx.root, "s-project")
	if code != http.StatusOK || enrolled.State != marshalStateConnected {
		t.Fatalf("enrolling the project session = %d %+v (%s)", code, enrolled, body)
	}
	if enrolled.ProjectID != fx.projectID {
		t.Fatalf("binding project = %q, want %q", enrolled.ProjectID, fx.projectID)
	}
	principal, ok := fx.principal(enrolled.Token)
	if !ok || !principal.Builtin {
		t.Fatalf("the credential did not authenticate as built-in: %+v", principal)
	}
	if principal.Binding.CoordinatorTaskID != "" {
		t.Fatalf("a project session's binding carries coordinator task %q", principal.Binding.CoordinatorTaskID)
	}

	if moved, ok := fx.s.marshalBindingIn(principal.Binding, fx.projectB); ok {
		t.Fatalf("a project session's binding moved to %s: %+v", fx.projectB, moved)
	}
	if _, err := fx.s.authorizeToolRoot(principal.Client.ID, fx.projectB); !errors.Is(err, errFactoryDenied) {
		t.Fatalf("authorizeToolRoot on another project = %v, want denied", err)
	}
	if code := factoryToolErrorCode(t, fx.s, enrolled.Token, factoryToolList, map[string]any{"projectId": fx.projectB}); code != factoryCodeNotFound {
		t.Fatalf("factory_list on another project = %q, want %q", code, factoryCodeNotFound)
	}
	projects := factoryToolOK(t, fx.s, enrolled.Token, factoryToolProjects, map[string]any{})
	entries, _ := projects["projects"].([]any)
	if len(entries) != 1 {
		entry, _ := entries[0].(map[string]any)
		if len(entries) != 1 || entry["projectId"] != fx.projectID {
			t.Fatalf("factory_projects listed %v, want only %s", projects["projects"], fx.projectID)
		}
	}
	// The one project it names still reads.
	if err := fx.s.authorizeToolRead(principal.Client.ID, fx.projectID, "app"); err != nil {
		t.Fatalf("authorizeToolRead on the bound project: %v", err)
	}
}
