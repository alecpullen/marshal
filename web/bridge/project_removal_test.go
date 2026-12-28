package bridge

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func removalThread(t *testing.T, f *factoryDefaultsFixture, projectID, requestID string) threadRecord {
	t.Helper()
	svc, err := f.srv.threadAvailable()
	if err != nil {
		t.Fatalf("threads unavailable: %v", err)
	}
	rec, _, err := svc.store.Create(contract.ThreadCreateRequest{
		ProjectID: projectID,
		Message:   contract.PromptRequest{RequestID: requestID, Text: "plan the thing"},
	}, nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	return rec
}

func decodeRemoval(t *testing.T, f *factoryDefaultsFixture, root string) contract.ProjectRemoval {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodGet, "/api/projects/removal?root="+url.QueryEscape(root), nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/projects/removal = %d, body %s", rec.Code, rec.Body.String())
	}
	var removal contract.ProjectRemoval
	decodeBody(t, rec, &removal)
	return removal
}

func TestRemovalNamesUnfinishedWorkAndRefuses(t *testing.T) {
	f := discardHTTPFixture(t)
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("no project id")
	}
	draft := f.created(t, f.handoff("create-draft", f.root))
	ready := f.created(t, f.handoff("create-ready", f.root))
	ready = hotSetClose(t, f.store, ready, "ready", time.Now().UTC(), nil)
	if err := f.fleet.ws.PutAgent(Agent{ID: "a1", Name: "fix the build", Project: f.root}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutClient(MCPClient{
		ID: "c1", Name: "claude-code", TokenHash: "hash", OwnerID: DefaultOwnerID,
		FactoryGrants: []MCPFactoryProjectGrant{{ProjectID: projectID, Read: true}},
	}); err != nil {
		t.Fatal(err)
	}

	preview := decodeRemoval(t, f, f.root)
	if len(preview.OpenItems) != 2 {
		t.Fatalf("open items = %+v, want the draft and the ready item", preview.OpenItems)
	}
	states := map[string]string{}
	for _, it := range preview.OpenItems {
		states[it.ID] = it.State
	}
	if states[draft.ID] != "draft" || states[ready.ID] != "ready" {
		t.Fatalf("open items = %+v, want %s draft and %s ready", preview.OpenItems, draft.ID, ready.ID)
	}
	if len(preview.Agents) != 1 || preview.Agents[0] != "fix the build" {
		t.Fatalf("agents = %v, want the agent's name", preview.Agents)
	}
	if !preview.AccessEnds {
		t.Fatal("accessEnds = false, want true for a client grant")
	}

	rec := doReq(t, f.srv, http.MethodDelete, "/api/projects", map[string]any{"root": f.root}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE /api/projects = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	var body struct {
		Code    string                  `json:"code"`
		Removal contract.ProjectRemoval `json:"removal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "open_work" {
		t.Fatalf("code = %q, want open_work", body.Code)
	}
	if len(body.Removal.OpenItems) != 2 {
		t.Fatalf("refusal removal = %+v, want both open items", body.Removal)
	}

	// Nothing changed: project, agent, grant and items are as they were.
	listed := false
	for _, p := range f.fleet.ws.Projects() {
		if p == f.root {
			listed = true
		}
	}
	if !listed {
		t.Fatal("a refused removal took the project off the list")
	}
	if _, ok := f.fleet.ws.Agent("a1"); !ok {
		t.Fatal("a refused removal dropped the agent")
	}
	if _, ok := f.fleet.ws.FactoryGrant("c1", projectID); !ok {
		t.Fatal("a refused removal revoked the grant")
	}
	for _, id := range []string{draft.ID, ready.ID} {
		got, err := f.store.Get(id)
		if err != nil {
			t.Fatalf("read item %s: %v", id, err)
		}
		if got.State != states[id] {
			t.Fatalf("item %s state = %q, want %q", id, got.State, states[id])
		}
	}

	// The preview route refuses an unknown root with 404.
	missing := doReq(t, f.srv, http.MethodGet, "/api/projects/removal?root=/no/such/root", nil, f.headers())
	if missing.Code != http.StatusNotFound {
		t.Fatalf("GET /api/projects/removal for an unknown root = %d, want 404", missing.Code)
	}
}

func TestRemovalCountsWhatItHides(t *testing.T) {
	f := discardHTTPFixture(t)
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("no project id")
	}
	closed := hotSetClose(t, f.store, f.created(t, f.handoff("create-closed", f.root)), "closed", time.Now().UTC(), nil)
	hotSetClose(t, f.store, f.created(t, f.handoff("create-discarded", f.root)), "discarded", time.Now().UTC(), nil)
	_ = closed
	removalThread(t, f, projectID, "thread-1")
	if err := f.fleet.ws.PutAgent(Agent{ID: "a1", Name: "agent one", Project: f.root}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutClient(MCPClient{
		ID: "c1", Name: "claude-code", TokenHash: "hash", OwnerID: DefaultOwnerID,
		FactoryGrants: []MCPFactoryProjectGrant{{ProjectID: projectID, Read: true}},
	}); err != nil {
		t.Fatal(err)
	}

	removal := decodeRemoval(t, f, f.root)
	if len(removal.OpenItems) != 0 {
		t.Fatalf("open items = %+v, want none", removal.OpenItems)
	}
	if removal.FinishedItems != 2 {
		t.Fatalf("finished items = %d, want 2", removal.FinishedItems)
	}
	if removal.Threads != 1 {
		t.Fatalf("threads = %d, want 1", removal.Threads)
	}
	if len(removal.Agents) != 1 || removal.Agents[0] != "agent one" {
		t.Fatalf("agents = %v", removal.Agents)
	}
	if !removal.AccessEnds {
		t.Fatal("accessEnds = false, want true")
	}
}

func TestRemovalDisconnectsOnlyItsOwnRepository(t *testing.T) {
	f := discardHTTPFixture(t)
	other := t.TempDir()
	if err := f.fleet.ws.AddProject(other); err != nil {
		t.Fatal(err)
	}
	// The removed project names repo-1 in its work and repo-2 in its intake.
	hotSetClose(t, f.store, f.created(t, f.handoff("create-closed", f.root)), "closed", time.Now().UTC(), nil)
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-2"}}); err != nil {
		t.Fatal(err)
	}
	// Another listed project uses repo-1 too, so it is neither offered nor
	// removed.
	if err := f.fleet.ws.PutProjectSettings(other, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-2", URL: "https://example.invalid/two.git", OwnerID: DefaultOwnerID,
		Forge: "github", CredRef: "own-pat",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutCredential(Credential{ID: "own-pat", Kind: "pat", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutCredential(Credential{ID: "test-pat", Kind: "pat", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}

	removal := decodeRemoval(t, f, f.root)
	if len(removal.Repos) != 1 || removal.Repos[0].ID != "repo-2" {
		t.Fatalf("repos = %+v, want only repo-2", removal.Repos)
	}
	if !removal.Repos[0].HasToken {
		t.Fatal("repo-2 HasToken = false, want true")
	}

	rec := doReq(t, f.srv, http.MethodDelete, "/api/projects", contract.RemoveProjectRequest{Root: f.root, Disconnect: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/projects = %d, body %s", rec.Code, rec.Body.String())
	}
	if _, ok := f.fleet.ws.Repo("repo-2"); ok {
		t.Fatal("repo-2 survived the disconnect")
	}
	if _, ok := f.fleet.ws.Repo("repo-1"); !ok {
		t.Fatal("repo-1, shared with another listed project, was removed")
	}
	for _, c := range f.fleet.ws.Credentials() {
		if c.ID == "own-pat" {
			t.Fatal("repo-2's saved token was not deleted")
		}
	}
	found := false
	for _, c := range f.fleet.ws.Credentials() {
		if c.ID == "test-pat" {
			found = true
		}
	}
	if !found {
		t.Fatal("repo-1's token was deleted")
	}
}

func TestRemovalKeepsATokenAnotherRepositoryUses(t *testing.T) {
	f := discardHTTPFixture(t)
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-2"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-2", URL: "https://example.invalid/two.git", Branch: "main",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "shared-pat",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-3", URL: "https://example.invalid/three.git", Branch: "main",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "shared-pat",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.fleet.ws.PutCredential(Credential{ID: "shared-pat", Kind: "pat", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}

	removal := decodeRemoval(t, f, f.root)
	if len(removal.Repos) != 1 || removal.Repos[0].ID != "repo-2" {
		t.Fatalf("repos = %+v, want only repo-2", removal.Repos)
	}
	rec := doReq(t, f.srv, http.MethodDelete, "/api/projects", contract.RemoveProjectRequest{Root: f.root, Disconnect: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/projects = %d, body %s", rec.Code, rec.Body.String())
	}
	if _, ok := f.fleet.ws.Repo("repo-2"); ok {
		t.Fatal("repo-2 survived the disconnect")
	}
	if _, ok := f.fleet.ws.Repo("repo-3"); !ok {
		t.Fatal("repo-3 was removed")
	}
	found := false
	for _, c := range f.fleet.ws.Credentials() {
		if c.ID == "shared-pat" {
			found = true
		}
	}
	if !found {
		t.Fatal("a token another repository still uses was deleted")
	}
}

func TestNewProjectOptionsListsRemovedProjects(t *testing.T) {
	f := discardHTTPFixture(t)
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatal("no project id")
	}
	hotSetClose(t, f.store, f.created(t, f.handoff("create-closed", f.root)), "closed", time.Now().UTC(), nil)
	removalThread(t, f, projectID, "thread-1")

	// Empty before any removal, and never null.
	rec := doReq(t, f.srv, http.MethodGet, "/api/projects/new", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/projects/new = %d, body %s", rec.Code, rec.Body.String())
	}
	if !containsJSON(rec.Body.String(), `"removed":[]`) {
		t.Fatalf("removed is not an empty list: %s", rec.Body.String())
	}

	del := doReq(t, f.srv, http.MethodDelete, "/api/projects", contract.RemoveProjectRequest{Root: f.root}, nil)
	if del.Code != http.StatusOK {
		t.Fatalf("DELETE /api/projects = %d, body %s", del.Code, del.Body.String())
	}

	rec = doReq(t, f.srv, http.MethodGet, "/api/projects/new", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/projects/new = %d, body %s", rec.Code, rec.Body.String())
	}
	var options contract.NewProjectOptions
	decodeBody(t, rec, &options)
	if len(options.Removed) != 1 {
		t.Fatalf("removed = %+v, want the removed project", options.Removed)
	}
	got := options.Removed[0]
	if got.Root != f.root || got.Items != 1 || got.Threads != 1 || got.RemovedAt.IsZero() {
		t.Fatalf("removed project = %+v, want root %s with 1 item and 1 thread", got, f.root)
	}
}

func containsJSON(body, want string) bool {
	for i := 0; i+len(want) <= len(body); i++ {
		if body[i:i+len(want)] == want {
			return true
		}
	}
	return false
}
