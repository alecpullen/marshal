package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

// defaultsTool answers the factory_defaults tool for the fixture's project.
func (f *mcpFactoryToolFixture) defaultsTool(t *testing.T) map[string]any {
	t.Helper()
	return factoryToolOK(t, f.srv, f.token, factoryToolDefaults, map[string]any{"projectId": f.projectID})
}

// requiredOf reads the answer's required list as field path to reason.
func requiredOf(t *testing.T, value map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	list, ok := value["required"].([]any)
	if !ok {
		t.Fatalf("the answer carries no required list: %v", value)
	}
	for _, entry := range list {
		field, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("a required entry is %T, not an object", entry)
		}
		out[field["field"].(string)] = field["reason"].(string)
	}
	return out
}

// TestFactoryDefaultsNeedsRead: the defaults are refused to a client that holds
// no read capability on the project, the same as every other read of it. The
// refusal is the answer every denial gets — an unknown project id and a project
// this client holds nothing on read alike — so it names neither.
func TestFactoryDefaultsNeedsRead(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{})
	code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolDefaults, map[string]any{"projectId": fx.projectID})
	if code != factoryCodeNotFound {
		t.Fatalf("the refusal code is %q, want %q", code, factoryCodeNotFound)
	}
}

// TestFactoryDefaultsListsOnlyGrantedRepositories: the repositories the answer
// offers are exactly the ones this client's grant allows on the project, and
// the project's intake repository is marked among them.
func TestFactoryDefaultsListsOnlyGrantedRepositories(t *testing.T) {
	fx := newFactoryMCPFixture(t, fullGrant())
	// A second repository exists and is registered, so a list that ignored the
	// grant would show it.
	if err := fx.fleet.ws.PutRepo(Repo{
		ID: "repo-2", URL: "https://example.invalid/other.git", Branch: "develop",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	fx.putSettings(t, fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})

	grant := fullGrant()
	grant.ProjectID = fx.projectID
	_, token := testAddClient(t, fx.srv, MCPClient{
		ID: "limited", OwnerID: DefaultOwnerID,
		AllowedRepos:  []string{"repo-1"},
		FactoryGrants: []MCPFactoryProjectGrant{grant},
	})

	value := factoryToolOK(t, fx.srv, token, factoryToolDefaults, map[string]any{"projectId": fx.projectID})
	repos, ok := value["repositories"].([]any)
	if !ok {
		t.Fatalf("the answer carries no repositories list: %v", value)
	}
	if len(repos) != 1 {
		t.Fatalf("the answer lists %d repositories, want the one this grant allows: %v", len(repos), repos)
	}
	repo := repos[0].(map[string]any)
	if repo["repoId"] != "repo-1" || repo["intake"] != true || repo["forge"] != "github" || repo["defaultBranch"] != "main" {
		t.Fatalf("repository = %v, want repo-1 marked as the intake repository", repo)
	}
}

// TestDefaultsRouteAnswersTheView: the HTTP route serves the same view, from the
// same function, and validates the root as the settings-version route does.
func TestDefaultsRouteAnswersTheView(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "develop",
		MaxRounds:    3,
	}})

	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/defaults?projectRoot="+url.QueryEscape(f.root), nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var view FactoryDefaultsView
	decodeBody(t, rec, &view)
	if view.Fields["targetBranch"].Source != factorySourceProjectFactoryDefaults {
		t.Fatalf("targetBranch came from %q, want the project's factory defaults", view.Fields["targetBranch"].Source)
	}
	if !bytes.Equal(view.Fields["maxRounds"].Value, json.RawMessage(`3`)) {
		t.Fatalf("maxRounds = %s, want 3", view.Fields["maxRounds"].Value)
	}
	if view.SettingsVersion == "" {
		t.Fatal("the answer carries no settings version")
	}
	// A root that is not an absolute path is refused, as settings-version
	// refuses it.
	rec = doReq(t, f.srv, http.MethodGet, "/api/factory/defaults?projectRoot=relative/path", nil, f.headers())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a relative root answered %d, want 400", rec.Code)
	}
}

// TestFactoryDefaultsRefusesAnUnregisteredProjectRoot proves both
// project-scoped factory reads refuse an absolute root the fleet does not know
// with 404 not_found, while the registered root still answers 200
// (factory-polish R13).
func TestFactoryDefaultsRefusesAnUnregisteredProjectRoot(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	unregistered := filepath.Join(t.TempDir(), "not-a-marshal-project")
	for _, path := range []string{"/api/factory/settings-version", "/api/factory/defaults"} {
		rec := doReq(t, f.srv, http.MethodGet, path+"?projectRoot="+url.QueryEscape(unregistered), nil, f.headers())
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s for an unregistered root answered %d, body %s, want 404", path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Fatalf("%s for an unregistered root answered %s, want code not_found", path, rec.Body.String())
		}
		rec = doReq(t, f.srv, http.MethodGet, path+"?projectRoot="+url.QueryEscape(f.root), nil, f.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("%s for the registered root answered %d, body %s", path, rec.Code, rec.Body.String())
		}
	}
}

// TestEffectiveRoutingRoundTrips: a preset-era item's routes come back in the
// shape the tools take, and sending them as a new create's routes passes
// preflight — which is the whole point of answering them.
func TestEffectiveRoutingRoundTrips(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())

	args := fx.proposal("legacy-1")
	config := args["config"].(map[string]any)
	// The shape a record written before direct models carries: a profile, and
	// for one role the model it stood for.
	config["implementerRouting"] = json.RawMessage(`{"profile":"single","overrides":{"implementer":"test/model"}}`)
	config["reviewerRouting"] = json.RawMessage(`{"profile":"single"}`)
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the create answered no item: %v", created)
	}

	detail := factoryToolOK(t, fx.srv, fx.token, factoryToolGet, map[string]any{
		"projectId": fx.projectID, "itemId": itemID,
	})
	routing, ok := detail["effectiveRouting"].(map[string]any)
	if !ok {
		t.Fatalf("the item answers no effectiveRouting: %v", detail)
	}
	implementer := routing["implementer"].(map[string]any)
	if implementer["model"] != "test/model" || implementer["resolvedFrom"] != "profile" {
		t.Fatalf("implementer route = %v, want test/model resolved from the profile", implementer)
	}
	reviewer := routing["reviewer"].(map[string]any)
	if reviewer["model"] != "test/model" || reviewer["resolvedFrom"] != "profile" {
		t.Fatalf("reviewer route = %v, want the configuration's default model", reviewer)
	}

	// Sending them back as a new draft's routes passes preflight.
	next := fx.proposal("round-trip")
	nextConfig := next["config"].(map[string]any)
	nextConfig["implementerRouting"] = implementer
	nextConfig["reviewerRouting"] = reviewer
	created = factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, next)
	if id, _ := created["itemId"].(string); id == "" {
		t.Fatalf("the round trip stored no item: %v", created)
	}
}

// TestEffectiveRoutingIsNotStored: answering an item's effective routes is a
// read. The journal's bytes are unchanged, and the stored configuration keeps
// the preset era's shape it was written in.
func TestEffectiveRoutingIsNotStored(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	args := fx.proposal("not-stored")
	config := args["config"].(map[string]any)
	config["implementerRouting"] = json.RawMessage(`{"profile":"single","overrides":{"implementer":"test/model"}}`)
	config["reviewerRouting"] = json.RawMessage(`{"profile":"single"}`)
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)

	before := fx.journalBytes(t)
	detail := factoryToolOK(t, fx.srv, fx.token, factoryToolGet, map[string]any{
		"projectId": fx.projectID, "itemId": itemID,
	})
	if detail["effectiveRouting"] == nil {
		t.Fatalf("the item answers no effectiveRouting: %v", detail)
	}
	if after := fx.journalBytes(t); !bytes.Equal(before, after) {
		t.Fatalf("reading effectiveRouting wrote to the journal:\nbefore %s\nafter  %s", before, after)
	}
	// The stored route is the bytes the caller sent, not the resolved shape.
	stored, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored.Draft.Config.ImplementerRouting, json.RawMessage(`{"profile":"single","overrides":{"implementer":"test/model"}}`)) {
		t.Fatalf("the stored route changed to %s", stored.Draft.Config.ImplementerRouting)
	}
}

// TestDryRunRefusesWhatDefaultsCallRequired: the sentence the defaults answer
// lists a field with is the dry run's refusal for the same omission, plus where
// to put the value.
func TestDryRunRefusesWhatDefaultsCallRequired(t *testing.T) {
	fx := newMCPFactoryToolFixture(t, fullGrant())
	required := requiredOf(t, fx.defaultsTool(t))

	args := fx.proposal("omit-routes")
	config := args["config"].(map[string]any)
	delete(config, "implementerRouting")
	delete(config, "reviewerRouting")
	args["dryRun"] = true

	reply, value := runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	if !reply.IsError {
		t.Fatalf("a dry run with no routes succeeded: %v", value)
	}
	field, _ := value["field"].(string)
	message, _ := value["message"].(string)
	reason := strings.TrimPrefix(message, "configuration unsupported: ")
	if reason == message {
		t.Fatalf("the refusal is %q, want the reason after its code", message)
	}
	want, ok := required[field]
	if !ok {
		t.Fatalf("%q is the dry run's field, but the defaults answer does not list it: %v", field, required)
	}
	if !strings.HasPrefix(want, reason+"; name one in ") {
		t.Fatalf("%s's required reason is %q, want the dry run's %q and where to put the value", field, want, reason)
	}
}
