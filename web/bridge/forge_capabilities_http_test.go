package bridge

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"marshal/web/bridge/contract"
)

// TestForgejoIsItsOwnKindOnTheSharedImplementation pins F6: a repository
// declares `forgejo`, and the one Gitea implementation serves it, so the kind
// is what the person chose while the API is the one both products share.
func TestForgejoIsItsOwnKindOnTheSharedImplementation(t *testing.T) {
	repo := Repo{
		URL:     "https://code.example.com/acme/widgets.git",
		Forge:   "forgejo",
		APIBase: "https://code.example.com/api/v1",
	}
	forge, err := ForgeFor(repo, forgeHTTPClient)
	if err != nil {
		t.Fatalf("ForgeFor(forgejo): %v", err)
	}
	if _, ok := forge.(*giteaForge); !ok {
		t.Fatalf("ForgeFor(forgejo) = %T, want *giteaForge", forge)
	}
	probe, err := DiscoveryForgeFor(repo, forgeHTTPClient)
	if err != nil {
		t.Fatalf("DiscoveryForgeFor(forgejo): %v", err)
	}
	if _, ok := probe.(*discoveryGiteaForge); !ok {
		t.Fatalf("DiscoveryForgeFor(forgejo) = %T, want *discoveryGiteaForge", probe)
	}
	preview, err := PreviewForgeFor(repo, forgeHTTPClient)
	if err != nil {
		t.Fatalf("PreviewForgeFor(forgejo): %v", err)
	}
	if _, ok := preview.(*previewGiteaForge); !ok {
		t.Fatalf("PreviewForgeFor(forgejo) = %T, want *previewGiteaForge", preview)
	}
}

// TestRegisterRepoAcceptsForgejo: the Studio's Forgejo choice is one the
// bridge registers, with the API base it requires.
func TestRegisterRepoAcceptsForgejo(t *testing.T) {
	s, _ := testCredServer(t)
	rec := doReq(t, s, http.MethodPost, "/api/repos", map[string]any{
		"id":      "acme-widgets",
		"url":     "https://code.example.com/acme/widgets.git",
		"forge":   "forgejo",
		"apiBase": "https://code.example.com/api/v1",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST repo forgejo = %d %s", rec.Code, rec.Body)
	}
	var repos []Repo
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/repos", nil, nil), &repos)
	if len(repos) != 1 || repos[0].Forge != "forgejo" || repos[0].APIBase != "https://code.example.com/api/v1" {
		t.Fatalf("repos = %+v", repos)
	}
}

// factoryCapabilityFixture registers a repository and a token credential, and
// answers the capability route with the forge a test supplies.
func factoryCapabilityFixture(t *testing.T, forge Forge, repo Repo) *Server {
	t.Helper()
	t.Setenv("MARSHAL_TEST_PAT", "token-value")
	f := testFleetWithAudit(t)
	f.creds.Put(Credential{ID: "pat1", Kind: "pat", EnvVar: "MARSHAL_TEST_PAT", OwnerID: DefaultOwnerID})
	repo.CredRef = "pat1"
	repo.OwnerID = DefaultOwnerID
	if repo.ID == "" {
		repo.ID = "cap-repo"
	}
	if err := f.ws.PutRepo(repo); err != nil {
		t.Fatal(err)
	}
	f.forgeBuild = func(Repo, *http.Client) (Forge, error) { return forge, nil }
	return NewServer(f)
}

// TestFactoryCapabilitiesRouteReportsWhatTheForgeSays: the row a person sees
// after saving a repository is the forge's own report, with the reason a
// missing operation is missing and which operations the factory requires.
func TestFactoryCapabilitiesRouteReportsWhatTheForgeSays(t *testing.T) {
	forge := preflightForge{report: factoryCapabilityReport(map[FactoryForgeOperation]string{
		FactoryOperationCILogs: "Actions job listing is turned off on this instance",
	})}
	s := factoryCapabilityFixture(t, forge, Repo{Forge: "gitea", URL: "https://code.example.com/acme/widgets.git"})

	rec := doReq(t, s, http.MethodGet, "/api/repos/cap-repo/factory-capabilities", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET capabilities = %d %s", rec.Code, rec.Body)
	}
	var got contract.ForgeCapabilities
	decodeBody(t, rec, &got)
	if got.Forge != "gitea" {
		t.Errorf("forge = %q, want gitea", got.Forge)
	}
	if got.Error != "" {
		t.Fatalf("error = %q, want a report", got.Error)
	}
	if len(got.Operations) != len(FactoryForgeOperations) {
		t.Fatalf("operations = %d, want %d", len(got.Operations), len(FactoryForgeOperations))
	}
	required := map[FactoryForgeOperation]bool{}
	for _, op := range FactoryRequiredOperations {
		required[op] = true
	}
	seenLogs := false
	for _, op := range got.Operations {
		want := required[FactoryForgeOperation(op.Operation)]
		if op.Required != want {
			t.Errorf("operation %q required = %v, want %v", op.Operation, op.Required, want)
		}
		if op.Operation == string(FactoryOperationCILogs) {
			seenLogs = true
			if op.Supported {
				t.Error("CI logs reported as supported")
			}
			if op.Reason != "Actions job listing is turned off on this instance" {
				t.Errorf("reason = %q, want the forge's own words", op.Reason)
			}
		}
	}
	if !seenLogs {
		t.Fatal("the report names no CI logs operation")
	}
}

// TestFactoryCapabilitiesRouteWithoutACredential: a repository the bridge
// cannot ask is a report with a reason, not an HTTP failure, so the Studio can
// draw it beside the repository.
func TestFactoryCapabilitiesRouteWithoutACredential(t *testing.T) {
	f := testFleetWithAudit(t)
	if err := f.ws.PutRepo(Repo{
		ID:      "cap-repo",
		URL:     "https://code.example.com/acme/widgets.git",
		Forge:   "gitea",
		OwnerID: DefaultOwnerID,
	}); err != nil {
		t.Fatal(err)
	}
	s := NewServer(f)
	rec := doReq(t, s, http.MethodGet, "/api/repos/cap-repo/factory-capabilities", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET capabilities = %d, want 200", rec.Code)
	}
	var got contract.ForgeCapabilities
	decodeBody(t, rec, &got)
	if got.Error != "gitea credential unavailable" {
		t.Fatalf("error = %q, want the credential refusal", got.Error)
	}
	if len(got.Operations) != 0 {
		t.Fatalf("operations = %+v, want none without a forge to ask", got.Operations)
	}
}

// TestFactoryCapabilitiesRouteUnknownRepo is the one case that is not a report.
func TestFactoryCapabilitiesRouteUnknownRepo(t *testing.T) {
	s := NewServer(testFleetWithAudit(t))
	if rec := doReq(t, s, http.MethodGet, "/api/repos/missing/factory-capabilities", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing = %d, want 404", rec.Code)
	}
	if rec := doReq(t, s, http.MethodGet, "/api/repos/missing/status-contexts", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing contexts = %d, want 404", rec.Code)
	}
}

// TestStatusContextsRouteReadsRecentCommits: the contexts a person picks are
// the ones the branch's recent commits really carry, de-duplicated and sorted.
func TestStatusContextsRouteReadsRecentCommits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/acme/widgets/commits":
			if got := r.URL.Query().Get("sha"); got != "main" {
				t.Errorf("sha = %q, want main", got)
			}
			_, _ = w.Write([]byte(`[{"sha":"aaa"},{"sha":"bbb"}]`))
		case "/api/v1/repos/acme/widgets/commits/aaa/statuses":
			_, _ = w.Write([]byte(`[
				{"id":1,"context":"ci/build","status":"success"},
				{"id":2,"context":"ci/lint","status":"success"}]`))
		case "/api/v1/repos/acme/widgets/commits/bbb/statuses":
			_, _ = w.Write([]byte(`[
				{"id":3,"context":"ci/build","status":"failure"},
				{"id":4,"context":"ci/test","status":"success"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv("MARSHAL_TEST_PAT", "token-value")
	f := testFleetWithAudit(t)
	f.creds.Put(Credential{ID: "pat1", Kind: "pat", EnvVar: "MARSHAL_TEST_PAT", OwnerID: DefaultOwnerID})
	if err := f.ws.PutRepo(Repo{
		ID:      "acme-widgets",
		URL:     "https://code.example.com/acme/widgets.git",
		Branch:  "main",
		Forge:   "forgejo",
		APIBase: srv.URL + "/api/v1",
		CredRef: "pat1",
		OwnerID: DefaultOwnerID,
	}); err != nil {
		t.Fatal(err)
	}
	s := NewServer(f)
	rec := doReq(t, s, http.MethodGet, "/api/repos/acme-widgets/status-contexts?branch=main", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET contexts = %d %s", rec.Code, rec.Body)
	}
	var got contract.CommitStatusContexts
	decodeBody(t, rec, &got)
	if got.Error != "" {
		t.Fatalf("error = %q, want contexts", got.Error)
	}
	if len(got.Contexts) != 3 || got.Contexts[0] != "ci/build" || got.Contexts[1] != "ci/lint" || got.Contexts[2] != "ci/test" {
		t.Fatalf("contexts = %v, want the sorted union", got.Contexts)
	}
}

// TestStatusContextsRouteWithoutABranch says which setting is missing rather
// than reading a branch named "".
func TestStatusContextsRouteWithoutABranch(t *testing.T) {
	t.Setenv("MARSHAL_TEST_PAT", "token-value")
	f := testFleetWithAudit(t)
	f.creds.Put(Credential{ID: "pat1", Kind: "pat", EnvVar: "MARSHAL_TEST_PAT", OwnerID: DefaultOwnerID})
	if err := f.ws.PutRepo(Repo{
		ID:      "acme-widgets",
		URL:     "https://code.example.com/acme/widgets.git",
		Forge:   "gitea",
		CredRef: "pat1",
		OwnerID: DefaultOwnerID,
	}); err != nil {
		t.Fatal(err)
	}
	s := NewServer(f)
	rec := doReq(t, s, http.MethodGet, "/api/repos/acme-widgets/status-contexts", nil, nil)
	var got contract.CommitStatusContexts
	decodeBody(t, rec, &got)
	if got.Error == "" {
		t.Fatal("no branch answered without saying so")
	}
}
