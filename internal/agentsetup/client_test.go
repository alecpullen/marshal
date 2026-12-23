package agentsetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"marshal/internal/daemon"
	"marshal/web/bridge/contract"
)

// testGrant is one stored (client, project) grant.
type testGrant struct {
	grant   contract.MCPFactoryProjectGrant
	version string
}

// testDaemon is an in-process daemon over a unix socket: the owner routes and
// /mcp that setup uses.
type testDaemon struct {
	mu       sync.Mutex
	projects []projectEntry

	clients  map[string]contract.CreateClientResult // id -> created
	tokens   map[string]string                      // token -> client id
	grants   map[string]*testGrant                  // clientID + "/" + projectID
	creates  int
	deletes  []string
	nextID   int
	versionN int

	// mcpProjects, when set, answers factory_projects with these ids.
	mcpProjects func(credential string) []string
}

func newTestDaemon(t *testing.T, projects ...projectEntry) (*testDaemon, *daemon.Client) {
	t.Helper()
	td := &testDaemon{
		projects: projects,
		clients:  map[string]contract.CreateClientResult{},
		tokens:   map[string]string{},
		grants:   map[string]*testGrant{},
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "marshal.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &http.Server{Handler: td}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	return td, daemon.NewClient(sock)
}

func (td *testDaemon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/api/projects":
		td.mu.Lock()
		projects := append([]projectEntry(nil), td.projects...)
		td.mu.Unlock()
		writeTestJSON(w, http.StatusOK, projects)
	case r.Method == http.MethodPost && path == "/api/clients":
		var req contract.CreateClientRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeTestJSON(w, http.StatusBadRequest, map[string]string{"error": "bad body"})
			return
		}
		td.mu.Lock()
		td.nextID++
		td.creates++
		id := fmt.Sprintf("client-%d", td.nextID)
		token := fmt.Sprintf("secret-token-%d", td.nextID)
		result := contract.CreateClientResult{ID: id, Name: req.Name, Token: token}
		td.clients[id] = result
		td.tokens[token] = id
		td.mu.Unlock()
		writeTestJSON(w, http.StatusCreated, result)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/api/clients/"):
		id := strings.TrimPrefix(path, "/api/clients/")
		td.mu.Lock()
		td.deletes = append(td.deletes, id)
		delete(td.clients, id)
		td.mu.Unlock()
		writeTestJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	case strings.HasPrefix(path, "/api/clients/") && strings.Contains(path, "/factory-grants/"):
		td.serveGrant(w, r)
	case r.Method == http.MethodPost && path == "/mcp":
		td.serveMCP(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (td *testDaemon) serveGrant(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/clients/")
	parts := strings.SplitN(rest, "/factory-grants/", 2)
	if len(parts) != 2 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	clientID, projectID := parts[0], parts[1]
	key := clientID + "/" + projectID
	td.mu.Lock()
	defer td.mu.Unlock()
	if _, ok := td.clients[clientID]; !ok {
		writeTestJSON(w, http.StatusNotFound, map[string]string{"error": "unknown client or project"})
		return
	}
	known := false
	for _, p := range td.projects {
		if p.factoryID() == projectID {
			known = true
			break
		}
	}
	if !known {
		writeTestJSON(w, http.StatusNotFound, map[string]string{"error": "unknown client or project"})
		return
	}
	state := func() contract.FactoryGrantState {
		if g, ok := td.grants[key]; ok {
			return contract.FactoryGrantState{ClientID: clientID, ProjectID: projectID, Grant: g.grant, Version: g.version}
		}
		return contract.FactoryGrantState{
			ClientID:  clientID,
			ProjectID: projectID,
			Grant:     contract.MCPFactoryProjectGrant{ProjectID: projectID},
			Version:   "v0",
		}
	}
	switch r.Method {
	case http.MethodGet:
		writeTestJSON(w, http.StatusOK, state())
	case http.MethodPut:
		var req contract.PutGrantRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeTestJSON(w, http.StatusBadRequest, map[string]string{"error": "bad body"})
			return
		}
		if req.Grant.ProjectID != projectID {
			writeTestJSON(w, http.StatusBadRequest, map[string]string{"error": "projectId must match the path"})
			return
		}
		// The real daemon refuses an empty expected version before its
		// conflict logic, so the fake does too.
		if strings.TrimSpace(req.Version) == "" {
			writeTestJSON(w, http.StatusBadRequest, map[string]string{"error": "version is required"})
			return
		}
		current := state()
		if req.Version != current.Version {
			writeTestJSON(w, http.StatusConflict, current)
			return
		}
		td.versionN++
		next := &testGrant{grant: req.Grant, version: fmt.Sprintf("v%d", td.versionN)}
		td.grants[key] = next
		writeTestJSON(w, http.StatusOK, contract.FactoryGrantState{
			ClientID: clientID, ProjectID: projectID, Grant: next.grant, Version: next.version,
		})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (td *testDaemon) serveMCP(w http.ResponseWriter, r *http.Request) {
	credential := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeTestJSON(w, http.StatusBadRequest, map[string]string{"error": "bad rpc"})
		return
	}
	if req.Method == "initialize" {
		writeTestJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0", "id": json.RawMessage(req.ID),
			"result": map[string]any{"protocolVersion": "2025-06-18"},
		})
		return
	}
	var ids []string
	if td.mcpProjects != nil {
		ids = td.mcpProjects(credential)
	} else {
		td.mu.Lock()
		if id, ok := td.tokens[credential]; ok {
			for _, g := range td.grants {
				if g.grant.Read {
					_ = id
				}
			}
			for _, p := range td.projects {
				if g, ok := td.grants[id+"/"+p.factoryID()]; ok && grantHasAnyCapability(g.grant) {
					ids = append(ids, p.factoryID())
				}
			}
		}
		td.mu.Unlock()
	}
	projects := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		projects = append(projects, map[string]any{"projectId": id})
	}
	text, _ := json.Marshal(map[string]any{"projects": projects})
	writeTestJSON(w, http.StatusOK, map[string]any{
		"jsonrpc": "2.0", "id": json.RawMessage(req.ID),
		"result": map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(text)}},
			"isError": false,
		},
	})
}

func writeTestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// clientTestOptions is one run's inputs in a fresh home.
func clientTestOptions(t *testing.T, root string) Options {
	t.Helper()
	home := t.TempDir()
	return Options{
		Agent:       Antigravity,
		Home:        home,
		ConfigDir:   filepath.Join(home, ".config", "marshal"),
		ClaudeDir:   filepath.Join(home, ".claude"),
		ProjectRoot: root,
		Marshal:     "/usr/bin/marshal",
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			return "", errors.New("unexpected program run: " + name)
		},
	}
}

func applySteps(t *testing.T, steps []Step) {
	t.Helper()
	for _, step := range steps {
		if err := step.Apply(context.Background()); err != nil {
			t.Fatalf("apply %q: %v", step.Words, err)
		}
	}
}

func TestFirstRunCreatesClientAndGrant(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	td, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)

	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(steps) == 0 {
		t.Fatal("Plan answered no steps on the first run")
	}
	applySteps(t, steps)

	credPath, recordPath := credentialPaths(o)
	for _, path := range []string{credPath, recordPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s mode = %04o, want 0600", path, mode)
		}
	}

	var token string
	for _, c := range td.clients {
		token = c.Token
	}
	if token == "" {
		t.Fatal("no client was created")
	}
	raw, err := os.ReadFile(credPath)
	if err != nil {
		t.Fatalf("read credential: %v", err)
	}
	if strings.TrimSpace(string(raw)) != token {
		t.Errorf("credential file = %q, want the created token", strings.TrimSpace(string(raw)))
	}
	for _, step := range steps {
		if strings.Contains(step.Words, token) {
			t.Errorf("step words %q contain the token", step.Words)
		}
	}

	td.mu.Lock()
	grant := td.grants["client-1/p1"]
	td.mu.Unlock()
	if grant == nil {
		t.Fatal("no grant was written")
	}
	count := 0
	for _, set := range []bool{
		grant.grant.Read, grant.grant.CreateDraft, grant.grant.EditDraft,
		grant.grant.AnswerQuestion, grant.grant.ApproveAndQueue, grant.grant.AssessPlanChanges,
		grant.grant.ApproveRoutineRevision, grant.grant.Backlog, grant.grant.Operate, grant.grant.Merge,
	} {
		if set {
			count++
		}
	}
	if count != 3 || !grant.grant.Read || !grant.grant.CreateDraft || !grant.grant.EditDraft {
		t.Errorf("grant = %+v, want exactly read, createDraft and editDraft", grant.grant)
	}
	if grant.grant.ApprovalAuthority != contract.ApprovalAuthorityNone {
		t.Errorf("approvalAuthority = %q, want none", grant.grant.ApprovalAuthority)
	}
}

func TestSecondRunHasNoSteps(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	_, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)

	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("first Plan: %v", err)
	}
	applySteps(t, steps)

	steps, notes, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("second Plan: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("second Plan answered %d steps, want 0: %v", len(steps), stepWords(steps))
	}
	if len(notes) != 0 {
		t.Errorf("second Plan answered notes %v, want none", notes)
	}
}

func TestSecondProjectAddsOnlyAGrant(t *testing.T) {
	root1 := filepath.Join(t.TempDir(), "one")
	root2 := filepath.Join(t.TempDir(), "two")
	td, client := newTestDaemon(t,
		projectEntry{ID: "p1", Root: root1},
		projectEntry{ID: "p2", Root: root2})
	o := clientTestOptions(t, root1)

	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("first Plan: %v", err)
	}
	applySteps(t, steps)

	o.ProjectRoot = root2
	steps, _, err = Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("second project Plan: %v", err)
	}
	if len(steps) != 1 {
		t.Fatalf("second project Plan answered %d steps, want 1: %v", len(steps), stepWords(steps))
	}
	if strings.Contains(strings.ToLower(steps[0].Words), "credential") {
		t.Errorf("step %q looks like a client step, want only the grant", steps[0].Words)
	}
	applySteps(t, steps)

	td.mu.Lock()
	grant := td.grants["client-1/p2"]
	td.mu.Unlock()
	if grant == nil || !grant.grant.Read || !grant.grant.CreateDraft || !grant.grant.EditDraft {
		t.Errorf("p2 grant = %+v, want read, createDraft and editDraft", grant)
	}
}

func TestExistingGrantIsNotChanged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	td, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)
	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("first Plan: %v", err)
	}
	applySteps(t, steps)

	// A wider grant is left as it is, with no note.
	td.mu.Lock()
	td.grants["client-1/p1"] = &testGrant{
		grant: contract.MCPFactoryProjectGrant{
			ProjectID: "p1", Read: true, CreateDraft: true, EditDraft: true,
			ApproveAndQueue: true, ApprovalAuthority: contract.ApprovalAuthorityStanding,
		},
		version: "wider",
	}
	td.mu.Unlock()
	steps, notes, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan with wider grant: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("Plan with wider grant answered %d steps, want 0", len(steps))
	}
	if len(notes) != 0 {
		t.Errorf("Plan with wider grant answered notes %v, want none", notes)
	}
	td.mu.Lock()
	got := td.grants["client-1/p1"]
	td.mu.Unlock()
	if got.version != "wider" || !got.grant.ApproveAndQueue || got.grant.ApprovalAuthority != contract.ApprovalAuthorityStanding {
		t.Errorf("wider grant was changed: %+v", got)
	}

	// A narrower grant is left too, with a note naming what it lacks.
	td.mu.Lock()
	td.grants["client-1/p1"] = &testGrant{
		grant:   contract.MCPFactoryProjectGrant{ProjectID: "p1", Read: true},
		version: "narrow",
	}
	td.mu.Unlock()
	steps, notes, err = Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan with narrower grant: %v", err)
	}
	if len(steps) != 0 {
		t.Errorf("Plan with narrower grant answered %d steps, want 0", len(steps))
	}
	if len(notes) == 0 {
		t.Fatal("Plan with narrower grant answered no note, want one about the missing capabilities")
	}
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "createDraft") || !strings.Contains(joined, "editDraft") {
		t.Errorf("note %q does not name the missing capabilities", joined)
	}
	td.mu.Lock()
	got = td.grants["client-1/p1"]
	td.mu.Unlock()
	if got.version != "narrow" || got.grant.CreateDraft || got.grant.EditDraft {
		t.Errorf("narrower grant was changed: %+v", got)
	}
}

func TestHandMadeCredentialIsKept(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	td, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)

	credPath, recordPath := credentialPaths(o)
	if err := os.MkdirAll(filepath.Dir(credPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(credPath, []byte("hand-made-token\n"), 0o600); err != nil {
		t.Fatalf("write credential: %v", err)
	}

	// The project is listed: no step and no note about the credential.
	td.mcpProjects = func(credential string) []string {
		if credential != "hand-made-token" {
			return nil
		}
		return []string{"p1"}
	}
	steps, notes, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if td.creates != 0 {
		t.Errorf("created %d clients, want 0 for a hand-made credential", td.creates)
	}
	if _, err := os.Stat(recordPath); !os.IsNotExist(err) {
		t.Errorf("record file was written for a hand-made credential")
	}
	raw, err := os.ReadFile(credPath)
	if err != nil || strings.TrimSpace(string(raw)) != "hand-made-token" {
		t.Errorf("credential file = %q (err %v), want it kept", string(raw), err)
	}
	for _, note := range notes {
		if strings.Contains(note, "Access") {
			t.Errorf("note %q asks for access that the client already has", note)
		}
	}
	for _, step := range steps {
		if strings.Contains(step.Words, "MCP client") {
			t.Errorf("step %q would replace the hand-made credential", step.Words)
		}
	}

	// The project is not listed: a note says to grant it in the Studio.
	td.mcpProjects = func(string) []string { return []string{"another"} }
	_, notes, err = Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan when unlisted: %v", err)
	}
	found := false
	for _, note := range notes {
		if strings.Contains(note, "Studio") && strings.Contains(note, "Access") {
			found = true
		}
	}
	if !found {
		t.Errorf("notes = %v, want one pointing at the Studio under Settings, Access", notes)
	}
}

func TestFailedSaveDeletesTheClient(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	td, client := newTestDaemon(t, projectEntry{ID: "p1", Root: root})
	o := clientTestOptions(t, root)
	credPath, _ := credentialPaths(o)

	steps, _, err := Plan(context.Background(), client, o)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(steps) == 0 {
		t.Fatal("Plan answered no steps")
	}
	// Make the credential path a directory after planning, so saving the
	// credential fails after the client has been minted.
	if err := os.MkdirAll(credPath, 0o700); err != nil {
		t.Fatalf("mkdir at credential path: %v", err)
	}
	if err := steps[0].Apply(context.Background()); err == nil {
		t.Fatal("Apply succeeded, want the credential save to fail")
	}
	if td.creates != 1 {
		t.Errorf("created %d clients, want 1", td.creates)
	}
	if len(td.deletes) != 1 || td.deletes[0] != "client-1" {
		t.Errorf("deleted %v, want the created client removed", td.deletes)
	}
	if len(td.clients) != 0 {
		t.Errorf("clients left behind: %v", td.clients)
	}
}

func stepWords(steps []Step) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.Words
	}
	return out
}
