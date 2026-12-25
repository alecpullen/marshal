package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// mcpFactoryToolFixture is the offline harness these tests share: one bridge
// with a real factory journal, one registered project and repository, and one
// MCP client holding a token and a grant. Nothing here reaches a forge, a git
// remote, a container runtime or a model provider.
type mcpFactoryToolFixture struct {
	*factoryMCPFixture
	clientID string
	token    string
}

// newMCPFactoryToolFixture builds the fixture with one granted client.
func newMCPFactoryToolFixture(t *testing.T, grant MCPFactoryProjectGrant) *mcpFactoryToolFixture {
	t.Helper()
	fx := newFactoryMCPFixture(t, grant)
	grant.ProjectID = fx.projectID
	id, token := testAddClient(t, fx.srv, MCPClient{
		ID: "c1", Name: "claude", FactoryGrants: []MCPFactoryProjectGrant{grant},
	})
	return &mcpFactoryToolFixture{factoryMCPFixture: fx, clientID: id, token: token}
}

// TestFactoryToolDecisionIsBounded checks that the open decision's text — the
// one field a worker or a runtime failure authors — is clipped like every
// other string this surface reports, and that an absent decision stays absent.
func TestFactoryToolDecisionIsBounded(t *testing.T) {
	long := strings.Repeat("x", factoryToolTextLimit+500)
	view := factoryToolDecision(&FactoryDecision{ID: "d1", Kind: "question", Question: long, Reason: long})
	if view == nil {
		t.Fatal("a decision was dropped from the projection")
	}
	if len(view.Question) > factoryToolTextLimit+4 || len(view.Reason) > factoryToolTextLimit+4 {
		t.Fatalf("an unbounded decision text survived: %d and %d runes", len(view.Question), len(view.Reason))
	}
	if !strings.HasSuffix(view.Question, "…") || !strings.HasSuffix(view.Reason, "…") {
		t.Fatal("a clipped decision text is not marked as clipped")
	}
	if view.ID != "d1" || view.Kind != "question" {
		t.Fatalf("the projected decision lost its identity: %+v", view)
	}
	if factoryToolDecision(nil) != nil {
		t.Fatal("an absent decision was projected")
	}
}

// TestFactoryToolDecisionCarriesChoices pins decision C7: the get view of a
// question decision carries the ways forward the worker offered, so an MCP
// client told that a choice's label answers the question can see the labels.
func TestFactoryToolDecisionCarriesChoices(t *testing.T) {
	choices := []FactoryChoice{
		{Label: "target the release branch", Recommended: true},
		{Label: "target the main branch", Detail: "The release branch may not exist yet"},
	}
	view := factoryToolDecision(&FactoryDecision{ID: "d1", Kind: "question", Question: "which branch?", Reason: "two branches", Choices: choices})
	if view == nil || len(view.Choices) != len(choices) {
		t.Fatalf("the projected decision lost its choices: %+v", view)
	}
	if view.Choices[0] != choices[0] || view.Choices[1] != choices[1] {
		t.Fatalf("choices = %+v, want %+v", view.Choices, choices)
	}
	// A decision without choices is unchanged on the wire, so an older client
	// reads exactly what it always did.
	raw, err := json.Marshal(factoryToolDecision(&FactoryDecision{ID: "d2", Kind: "retry"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "choices") {
		t.Fatalf("a decision with no choices reports the key: %s", raw)
	}
}

// proposal is the create_draft argument object for this fixture's project.
func (f *mcpFactoryToolFixture) proposal(requestID string) map[string]any {
	return map[string]any{
		"projectId": f.projectID,
		"requestId": requestID,
		"title":     "Add the thing",
		"plan":      "implement the thing",
		"spec":      "the specification",
		"config": map[string]any{
			"repoId":                   "repo-1",
			"targetBranch":             "main",
			"native":                   true,
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCiAcknowledged": true,
		},
	}
}

// update builds an update_draft argument object from the same proposal.
func (f *mcpFactoryToolFixture) update(itemID, requestID string, expectedVersion uint64, title string) map[string]any {
	args := f.proposal(requestID)
	args["itemId"] = itemID
	args["expectedVersion"] = expectedVersion
	args["title"] = title
	return args
}

// approve builds an approve_and_queue argument object.
func (f *mcpFactoryToolFixture) approve(itemID, requestID string, expectedVersion uint64, authority string) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "itemId": itemID, "requestId": requestID,
		"expectedVersion": expectedVersion, "authority": authority,
	}
}

// revoke switches every capability off through the management path, which is
// the write an editor makes. It reports an error instead of failing so a
// goroutine can race it against a mutation.
func (f *mcpFactoryToolFixture) revoke() error {
	state, err := f.srv.factoryAuth.grantState(f.clientID, f.projectID)
	if err != nil {
		return err
	}
	_, _, err = f.srv.factoryAuth.putGrant(f.clientID, f.projectID,
		MCPFactoryProjectGrant{ProjectID: f.projectID, ApprovalAuthority: factoryAuthorityNone}, state.Version)
	return err
}

// restoreGrant puts the fixture's grant back, so one test can race a
// revocation more than once.
func (f *mcpFactoryToolFixture) restoreGrant(grant MCPFactoryProjectGrant) error {
	grant.ProjectID = f.projectID
	state, err := f.srv.factoryAuth.grantState(f.clientID, f.projectID)
	if err != nil {
		return err
	}
	_, _, err = f.srv.factoryAuth.putGrant(f.clientID, f.projectID, grant, state.Version)
	return err
}

// setDelegation writes the project's delegation toggle and designated client
// the way the Studio settings route does.
func (f *mcpFactoryToolFixture) setDelegation(t *testing.T, enabled bool, clientID string) {
	t.Helper()
	etag, err := f.fleet.ws.ProjectSettingsETag(f.root)
	if err != nil {
		t.Fatal(err)
	}
	ps := f.fleet.ws.ProjectSettingsFor(f.root)
	ps.PlannerDelegationEnabled = enabled
	ps.DesignatedMCPClientID = clientID
	if _, _, err := f.fleet.ws.PutProjectSettingsIfMatch(f.root, ps, etag); err != nil {
		t.Fatal(err)
	}
}

// seedQuestion moves an item into needs_input with an open decision, so the
// answer tool has one to answer.
func (f *mcpFactoryToolFixture) seedQuestion(t *testing.T, itemID string) uint64 {
	t.Helper()
	current, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	seeded, err := f.store.Update(itemID, "seed-needs-input", current.Version, json.RawMessage(`{"seed":"needs_input"}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "effect-1", Kind: "implement", WorkerRole: "implementer", Status: "completed",
			Outcome: &FactoryOutcome{
				EffectID: "effect-1", Confirmed: true,
				Report: &FactoryReport{Outcome: "needs_input", Question: "which branch?"},
			},
		})
		dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "question", Question: "which branch?", EffectID: "effect-1"}
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return seeded.Version
}

// answer builds an answer_question argument object.
func (f *mcpFactoryToolFixture) answer(itemID, requestID string, expectedVersion uint64, decisionID, authority string) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "itemId": itemID, "requestId": requestID,
		"expectedVersion": expectedVersion, "decisionId": decisionID,
		"answer": "use the release branch", "authority": authority,
	}
}

// factoryToolReply is the standard MCP tool result these tools produce.
type factoryToolReply struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// callFactoryTool sends one tools/call and decodes the standard result. It
// reports errors rather than failing the test, so a goroutine can use it.
func callFactoryTool(s *Server, token, tool string, args any) (factoryToolReply, map[string]any, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return factoryToolReply{}, nil, err
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":` +
		strconv.Quote(tool) + `,"arguments":` + string(raw) + `}}`
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		return factoryToolReply{}, nil, fmt.Errorf("decode rpc response: %w (%s)", err, rec.Body)
	}
	if out.Error != nil {
		return factoryToolReply{}, nil, fmt.Errorf("rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	result, err := json.Marshal(out.Result)
	if err != nil {
		return factoryToolReply{}, nil, err
	}
	var reply factoryToolReply
	if err := json.Unmarshal(result, &reply); err != nil {
		return factoryToolReply{}, nil, fmt.Errorf("decode tool result: %w (%s)", err, result)
	}
	if len(reply.Content) != 1 || reply.Content[0].Type != "text" {
		return reply, nil, fmt.Errorf("tool result has %d content blocks, want one text block: %s", len(reply.Content), result)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(reply.Content[0].Text), &value); err != nil {
		return reply, nil, fmt.Errorf("tool result text is not a JSON object: %w (%s)", err, reply.Content[0].Text)
	}
	return reply, value, nil
}

// runFactoryTool calls one tool and returns its result.
func runFactoryTool(t *testing.T, s *Server, token, tool string, args any) (factoryToolReply, map[string]any) {
	t.Helper()
	reply, value, err := callFactoryTool(s, token, tool, args)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return reply, value
}

// factoryToolOK calls one tool and requires a successful domain result.
func factoryToolOK(t *testing.T, s *Server, token, tool string, args any) map[string]any {
	t.Helper()
	reply, value := runFactoryTool(t, s, token, tool, args)
	if reply.IsError {
		t.Fatalf("%s: domain failure %v", tool, value)
	}
	return value
}

// factoryToolErrorCode calls one tool and requires a domain failure, which it
// returns the code of.
func factoryToolErrorCode(t *testing.T, s *Server, token, tool string, args any) string {
	t.Helper()
	reply, value := runFactoryTool(t, s, token, tool, args)
	if !reply.IsError {
		t.Fatalf("%s: succeeded, want a domain failure: %v", tool, value)
	}
	code, _ := value["code"].(string)
	if code == "" {
		t.Fatalf("%s: domain failure carries no code: %v", tool, value)
	}
	return code
}

func TestMCPFactoryToolsListedWithSchemas(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	out := callMCPRaw(t, f.srv, f.token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}

	want := map[string][]string{
		factoryToolProjects:        nil,
		factoryToolList:            {"projectId"},
		factoryToolGet:             {"projectId", "itemId"},
		factoryToolCreateDraft:     {"projectId", "requestId", "title", "config"},
		factoryToolSubmitPlans:     {"projectId", "requestId", "title", "plans"},
		factoryToolUpdateDraft:     {"projectId", "itemId", "requestId", "expectedVersion", "title", "config"},
		factoryToolApproveAndQueue: {"projectId", "itemId", "requestId", "expectedVersion", "authority"},
		factoryToolAccept:          {"projectId", "itemId", "requestId", "expectedVersion", "decisionId", "reason", "authority"},
		factoryToolAnswerQuestion:  {"projectId", "itemId", "requestId", "expectedVersion", "decisionId", "answer", "authority"},
	}
	seen := map[string]bool{}
	for _, tool := range listed.Tools {
		// No tool grants, revokes or edits authority: the whole point of the
		// grant editor being a Studio surface is that an MCP client cannot
		// widen its own authority.
		if strings.Contains(tool.Name, "grant") || strings.Contains(tool.Name, "revoke") {
			t.Fatalf("tools/list exposes an authority tool: %q", tool.Name)
		}
		if _, ok := want[tool.Name]; !ok {
			continue
		}
		seen[tool.Name] = true
		if tool.Description == "" {
			t.Fatalf("%s has no description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Fatalf("%s inputSchema type = %v, want object", tool.Name, tool.InputSchema["type"])
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if props == nil {
			t.Fatalf("%s inputSchema has no properties", tool.Name)
		}
		var required []string
		if list, ok := tool.InputSchema["required"].([]any); ok {
			for _, r := range list {
				required = append(required, r.(string))
			}
		}
		if strings.Join(required, ",") != strings.Join(want[tool.Name], ",") {
			t.Fatalf("%s required = %v, want %v", tool.Name, required, want[tool.Name])
		}
		for _, name := range want[tool.Name] {
			if _, ok := props[name]; !ok {
				t.Fatalf("%s inputSchema has no %q property", tool.Name, name)
			}
		}
		if _, ok := props["projectRoot"]; ok {
			t.Fatalf("%s offers a projectRoot argument, which is resolved server-side", tool.Name)
		}
		// The config's two routing objects document the canonical
		// {model, thinking} pair, so a client validating against this schema is
		// told which model it must name and that the effort is optional.
		if config, ok := props["config"].(map[string]any); ok {
			configProps, _ := config["properties"].(map[string]any)
			for _, field := range []string{"implementerRouting", "reviewerRouting"} {
				route, _ := configProps[field].(map[string]any)
				routeProps, _ := route["properties"].(map[string]any)
				for _, key := range []string{"model", "thinking"} {
					prop, _ := routeProps[key].(map[string]any)
					if prop == nil || prop["type"] != "string" {
						t.Fatalf("%s config.%s.%s is not documented as a string: %v", tool.Name, field, key, route)
					}
				}
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("tools/list is missing %s", name)
		}
	}
}

func TestMCPFactoryProjectAndRepoScope(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	otherRoot := t.TempDir()
	if err := f.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	otherProject, ok := f.fleet.ws.ProjectID(otherRoot)
	if !ok {
		t.Fatal("a registered project has no factory id")
	}
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-2", URL: "https://example.invalid/other.git", Branch: "main",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	// The client may spawn on any repo, but its factory authority names one.
	client, ok := f.fleet.ws.Client(f.clientID)
	if !ok {
		t.Fatal("the fixture client is missing")
	}
	client.AllowedRepos = []string{"repo-1"}
	if err := f.fleet.ws.PutClient(client); err != nil {
		t.Fatal(err)
	}

	// Its own project is what it sees, with the capabilities it holds.
	projects := factoryToolOK(t, f.srv, f.token, factoryToolProjects, map[string]any{})
	entries, _ := projects["projects"].([]any)
	if len(entries) != 1 {
		t.Fatalf("factory_projects listed %d projects, want the one this client was granted", len(entries))
	}
	entry := entries[0].(map[string]any)
	if entry["projectId"] != f.projectID {
		t.Fatalf("factory_projects listed %v, want %s", entry["projectId"], f.projectID)
	}
	capabilities, _ := entry["capabilities"].([]any)
	got := map[string]bool{}
	for _, capability := range capabilities {
		got[capability.(string)] = true
	}
	for _, capability := range []string{
		factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityEditDraft,
		factoryCapabilityAnswerQuestion, factoryCapabilityApproveAndQueue,
	} {
		if !got[capability] {
			t.Fatalf("factory_projects did not report %q: %v", capability, capabilities)
		}
	}
	if got[factoryCapabilityDelegatedAnswer] {
		t.Fatal("factory_projects reported delegated answering while the project's toggle is off")
	}
	if entry["approvalAuthority"] != factoryAuthorityUserDirected {
		t.Fatalf("approvalAuthority = %v, want the granted authority", entry["approvalAuthority"])
	}

	// An item in the client's own project.
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("scope-1"))
	itemID := created["itemId"].(string)

	// An item in the other project, written straight to the journal: only the
	// grant decides who may see it.
	if _, err := f.store.Create(FactoryCreate{
		RequestID: "other-project-1", Title: "other project work", Plan: "plan", Spec: "spec",
		Config: FactoryConfig{RepoID: "repo-1", ProjectRoot: otherRoot, TargetBranch: "main", Native: true},
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	// A project the client holds nothing on is not listed, not readable and
	// not writable — and it is the same answer as a project that never
	// existed.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": otherProject}); code != factoryCodeNotFound {
		t.Fatalf("factory_list on an ungranted project = %q, want %q", code, factoryCodeNotFound)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": otherProject, "itemId": itemID}); code != factoryCodeNotFound {
		t.Fatalf("factory_get across projects = %q, want %q", code, factoryCodeNotFound)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": "not-a-project"}); code != factoryCodeNotFound {
		t.Fatalf("factory_list on an unknown project = %q, want %q", code, factoryCodeNotFound)
	}
	other := f.proposal("scope-other")
	other["projectId"] = otherProject
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, other); code != factoryCodeNotFound {
		t.Fatalf("create in an ungranted project = %q, want %q", code, factoryCodeNotFound)
	}
	// A registered repository outside this client's allowlist is refused by
	// the same authorizer, and nothing is written.
	offList := f.proposal("scope-repo-2")
	offList["config"] = map[string]any{
		"repoId": "repo-2", "targetBranch": "main", "native": true,
		"implementerRouting": json.RawMessage(`{"model":"test/model"}`),
		"reviewerRouting":    json.RawMessage(`{"model":"test/model"}`),
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, offList); code != factoryCodeNotFound {
		t.Fatalf("create against a repository outside the allowlist = %q, want %q", code, factoryCodeNotFound)
	}

	// This project's list is its own items only.
	list := factoryToolOK(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID})
	items, _ := list["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["itemId"] != itemID {
		t.Fatalf("factory_list returned %v, want only %s", items, itemID)
	}
	if total, ok := list["total"].(float64); !ok || int(total) != 1 {
		t.Fatalf("factory_list total = %v, want 1", list["total"])
	}
	if _, ok := list["truncated"]; ok {
		t.Fatalf("an untruncated list reported truncation: %v", list)
	}
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("the journal holds %d items, want the two created here", n)
	}

	// A client with no grant at all sees no projects and reaches nothing.
	id, token := testAddClient(t, f.srv, MCPClient{ID: "c2", Name: "ungranted"})
	empty := factoryToolOK(t, f.srv, token, factoryToolProjects, map[string]any{})
	if entries, _ := empty["projects"].([]any); len(entries) != 0 {
		t.Fatalf("a client with no grant was listed %v", entries)
	}
	if code := factoryToolErrorCode(t, f.srv, token, factoryToolList, map[string]any{"projectId": f.projectID}); code != factoryCodeNotFound {
		t.Fatalf("an ungranted client's factory_list = %q, want %q", code, factoryCodeNotFound)
	}
	if code := factoryToolErrorCode(t, f.srv, token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": itemID}); code != factoryCodeNotFound {
		t.Fatalf("an ungranted client's factory_get = %q, want %q", code, factoryCodeNotFound)
	}
	ungranted := f.proposal("scope-ungranted")
	if code := factoryToolErrorCode(t, f.srv, token, factoryToolCreateDraft, ungranted); code != factoryCodeNotFound {
		t.Fatalf("an ungranted client's create = %q, want %q", code, factoryCodeNotFound)
	}
	_ = id
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("denied calls wrote %d items, want none", n-2)
	}
}

func TestMCPFactoryReadCreateUpdate(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	empty := factoryToolOK(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID})
	if items, _ := empty["items"].([]any); len(items) != 0 {
		t.Fatalf("a fresh project listed %v", items)
	}

	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-1"))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("create returned no item id: %v", created)
	}
	if created["state"] != "draft" || created["version"].(float64) != 1 {
		t.Fatalf("created %v, want a draft at version 1", created)
	}
	if link, _ := created["link"].(string); !strings.Contains(link, "/floor?item=") {
		t.Fatalf("create returned link %q, want a link that opens the item on the Floor", created["link"])
	}
	draft, _ := created["draft"].(map[string]any)
	if draft["plan"] != "implement the thing" || draft["spec"] != "the specification" {
		t.Fatalf("create returned draft %v, want the stored plan and spec", draft)
	}
	config, _ := draft["config"].(map[string]any)
	// The project root is a host path: it is resolved server-side and never
	// echoed, not even as the empty string's path.
	if root, ok := config["projectRoot"]; !ok || root != "" {
		t.Fatalf("create echoed projectRoot %v", root)
	}
	if raw, _ := json.Marshal(created); strings.Contains(string(raw), f.root) {
		t.Fatalf("create echoed this host's project root: %s", raw)
	}

	// The read view carries the plan, the spec, the effective configuration
	// and the journal's attribution.
	got := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": itemID})
	if got["version"].(float64) != 1 || got["state"] != "draft" {
		t.Fatalf("get returned %v", got)
	}
	if _, ok := got["projectRoot"]; ok {
		t.Fatal("get echoed a project root")
	}
	gotDraft, _ := got["draft"].(map[string]any)
	if gotDraft["plan"] != "implement the thing" {
		t.Fatalf("get returned draft %v", gotDraft)
	}
	history, _ := got["history"].([]any)
	if len(history) != 1 {
		t.Fatalf("get returned %d history entries, want the create's own", len(history))
	}
	event := history[0].(map[string]any)
	if event["kind"] != "create" {
		t.Fatalf("first history entry = %v", event)
	}
	provenance, ok := event["provenance"].(map[string]any)
	if !ok || provenance["clientId"] != f.clientID || provenance["requestId"] != "create-1" {
		t.Fatalf("create provenance = %v, want this client and its request id", event["provenance"])
	}

	list := factoryToolOK(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID})
	items, _ := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list returned %v", items)
	}
	summary := items[0].(map[string]any)
	if summary["itemId"] != itemID || summary["version"].(float64) != 1 {
		t.Fatalf("summary = %v", summary)
	}
	if _, ok := summary["draft"]; ok {
		t.Fatal("a list summary carries the whole draft")
	}

	// An update replaces the content of the draft and bumps the version.
	updated := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-1", 1, "Revised title"))
	if updated["version"].(float64) != 2 || updated["title"] != "Revised title" {
		t.Fatalf("update returned %v", updated)
	}
	got = factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": itemID})
	if got["title"] != "Revised title" || got["version"].(float64) != 2 {
		t.Fatalf("get after update returned %v", got)
	}

	// A stale expected version conflicts rather than overwriting.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-stale", 1, "Stale")); code != factoryCodeConflict {
		t.Fatalf("stale update = %q, want %q", code, factoryCodeConflict)
	}

	// A queued item cannot be edited.
	approved := factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-1", 2, factoryAuthorityUserDirected))
	if approved["state"] != "queued" {
		t.Fatalf("approve returned %v", approved)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-queued", uint64(approved["version"].(float64)), "After approval")); code != factoryCodeConflict {
		t.Fatalf("update of a queued item = %q, want %q", code, factoryCodeConflict)
	}
}

func TestMCPFactoryUserDirectedAndStandingApproval(t *testing.T) {
	for _, configured := range []string{factoryAuthorityUserDirected, factoryAuthorityStanding} {
		t.Run(configured, func(t *testing.T) {
			grant := fullGrant()
			grant.ApprovalAuthority = configured
			f := newMCPFactoryToolFixture(t, grant)

			created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-"+configured))
			itemID := created["itemId"].(string)

			// A claim that does not match the configuration is a denial, and
			// the denial does not report which authority is configured.
			mismatched := factoryAuthorityStanding
			if configured == factoryAuthorityStanding {
				mismatched = factoryAuthorityUserDirected
			}
			code := factoryToolErrorCode(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-mismatch", 1, mismatched))
			if code != factoryCodeDenied {
				t.Fatalf("mismatched authority = %q, want %q", code, factoryCodeDenied)
			}
			// A value this tool does not accept is a rejected request, not a
			// silent downgrade.
			if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-bogus", 1, "human")); code != factoryCodeInvalidInput {
				t.Fatalf("unknown authority = %q, want %q", code, factoryCodeInvalidInput)
			}

			// Matching the configuration queues the exact stored draft.
			approved := factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-ok", 1, configured))
			if approved["state"] != "queued" || approved["version"].(float64) != 2 {
				t.Fatalf("approve returned %v", approved)
			}
			item, err := f.store.Get(itemID)
			if err != nil {
				t.Fatal(err)
			}
			if len(item.Approvals) != 1 {
				t.Fatalf("approve recorded %d approvals", len(item.Approvals))
			}
			if item.Approvals[0].Plan != "implement the thing" || item.Approvals[0].PlanHash != FactoryPlanHash("implement the thing", "the specification") {
				t.Fatalf("approve queued %+v, want the exact stored draft", item.Approvals[0])
			}
			last := item.History[len(item.History)-1]
			if last.Kind != "approve" || last.Provenance == nil {
				t.Fatalf("approval entry %+v", last)
			}
			want := FactoryProvenance{
				ClientID: f.clientID, ProjectID: f.projectID,
				Action: factoryCapabilityApproveAndQueue, RequestID: "approve-ok",
				Authority: configured,
			}
			if *last.Provenance != want {
				t.Fatalf("approval provenance = %+v, want %+v", *last.Provenance, want)
			}
		})
	}
}

func TestMCPFactoryDelegatedAnswerRequiresToggleAndIdentity(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-delegated"))
	itemID := created["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-delegated", 1, factoryAuthorityUserDirected))
	version := f.seedQuestion(t, itemID)

	grant := fullGrant()
	grant.ProjectID = f.projectID
	_, delegateToken := testAddClient(t, f.srv, MCPClient{
		ID: "c2", Name: "delegate", FactoryGrants: []MCPFactoryProjectGrant{grant},
	})

	// The toggle is off by default: a delegated answer is refused for the
	// client that would otherwise be designated.
	f.setDelegation(t, false, "c2")
	if code := factoryToolErrorCode(t, f.srv, delegateToken, factoryToolAnswerQuestion,
		f.answer(itemID, "delegated-off", version, "decision-1", factoryAuthorityDelegated)); code != factoryCodeNotFound {
		t.Fatalf("delegated answer with the toggle off = %q, want %q", code, factoryCodeNotFound)
	}

	// The toggle alone is not enough: only the designated client answers.
	f.setDelegation(t, true, "c1")
	if code := factoryToolErrorCode(t, f.srv, delegateToken, factoryToolAnswerQuestion,
		f.answer(itemID, "delegated-wrong-client", version, "decision-1", factoryAuthorityDelegated)); code != factoryCodeNotFound {
		t.Fatalf("delegated answer from a client that is not designated = %q, want %q", code, factoryCodeNotFound)
	}

	// The designated client, with the toggle on, answers; the other holder of
	// the same capability is refused.
	f.setDelegation(t, true, "c2")
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAnswerQuestion,
		f.answer(itemID, "delegated-designated-other", version, "decision-1", factoryAuthorityDelegated)); code != factoryCodeNotFound {
		t.Fatalf("delegated answer from the non-designated holder = %q, want %q", code, factoryCodeNotFound)
	}
	answered := factoryToolOK(t, f.srv, delegateToken, factoryToolAnswerQuestion,
		f.answer(itemID, "delegated-ok", version, "decision-1", factoryAuthorityDelegated))
	if answered["state"] != "repairing" {
		t.Fatalf("delegated answer returned %v", answered)
	}
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision != nil {
		t.Fatal("the answered decision is still open")
	}
	last := item.History[len(item.History)-1]
	if last.Kind != "answer" || last.Provenance == nil {
		t.Fatalf("answer entry %+v", last)
	}
	if last.Provenance.Authority != factoryAuthorityDelegated ||
		last.Provenance.Action != factoryCapabilityDelegatedAnswer ||
		last.Provenance.DecisionID != "decision-1" ||
		last.Provenance.ClientID != "c2" {
		t.Fatalf("answer provenance = %+v", *last.Provenance)
	}
}

func TestMCPFactoryUserDirectedAnswer(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-answer"))
	itemID := created["itemId"].(string)
	factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-answer", 1, factoryAuthorityUserDirected))
	version := f.seedQuestion(t, itemID)

	// The exact decision and the version the caller read are both checked.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAnswerQuestion,
		f.answer(itemID, "answer-wrong-decision", version, "not-the-decision", factoryAuthorityUserDirected)); code != factoryCodeConflict {
		t.Fatalf("answer to an unknown decision = %q, want %q", code, factoryCodeConflict)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAnswerQuestion,
		f.answer(itemID, "answer-stale", version-1, "decision-1", factoryAuthorityUserDirected)); code != factoryCodeConflict {
		t.Fatalf("stale answer = %q, want %q", code, factoryCodeConflict)
	}
	// This tool accepts the two answer authorities and nothing else.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAnswerQuestion,
		f.answer(itemID, "answer-standing", version, "decision-1", factoryAuthorityStanding)); code != factoryCodeInvalidInput {
		t.Fatalf("answer with an approval authority = %q, want %q", code, factoryCodeInvalidInput)
	}

	answered := factoryToolOK(t, f.srv, f.token, factoryToolAnswerQuestion,
		f.answer(itemID, "answer-ok", version, "decision-1", factoryAuthorityUserDirected))
	if answered["state"] != "repairing" {
		t.Fatalf("answer returned %v", answered)
	}
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	last := item.History[len(item.History)-1]
	if last.Kind != "answer" || last.Message != "use the release branch" {
		t.Fatalf("answer entry %+v", last)
	}
	if last.Provenance == nil || last.Provenance.Authority != factoryAuthorityUserDirected ||
		last.Provenance.Action != factoryCapabilityAnswerQuestion || last.Provenance.DecisionID != "decision-1" {
		t.Fatalf("answer provenance = %+v", last.Provenance)
	}
}

func TestMCPFactoryStaleAndDuplicateRequests(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	first := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-1"))
	itemID := first["itemId"].(string)

	// An unchanged replay returns the original accepted result, and one
	// append is what it costs.
	replay := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-1"))
	if replay["itemId"] != itemID || replay["version"] != first["version"] {
		t.Fatalf("replay = %v, want the original %v", replay, first)
	}
	if n := len(f.api.List()); n != 1 {
		t.Fatalf("the replay created %d items, want one", n)
	}
	// The same request id with different contents is a conflict.
	different := f.proposal("create-1")
	different["title"] = "A different draft"
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, different); code != factoryCodeConflict {
		t.Fatalf("reused request id with new contents = %q, want %q", code, factoryCodeConflict)
	}

	// A duplicated update replays its original result; a stale one conflicts.
	updated := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-1", 1, "Revised"))
	again := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-1", 1, "Revised"))
	if again["version"] != updated["version"] || updated["version"].(float64) != 2 {
		t.Fatalf("update replay = %v, want the original %v", again, updated)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-stale", 1, "Stale")); code != factoryCodeConflict {
		t.Fatalf("stale update = %q, want %q", code, factoryCodeConflict)
	}

	// The same for an approval: the replay is the original result, and the
	// same request id at a version that has moved on is a conflict.
	approved := factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-1", 2, factoryAuthorityUserDirected))
	approvedAgain := factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-1", 2, factoryAuthorityUserDirected))
	if approvedAgain["version"] != approved["version"] || approved["state"] != "queued" {
		t.Fatalf("approval replay = %v, want the original %v", approvedAgain, approved)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-2", 2, factoryAuthorityUserDirected)); code != factoryCodeConflict {
		t.Fatalf("second approval at a settled version = %q, want %q", code, factoryCodeConflict)
	}

	// One client's request id is not another's: the same id from a second
	// client is a second operation.
	grant := fullGrant()
	grant.ProjectID = f.projectID
	_, tokenB := testAddClient(t, f.srv, MCPClient{ID: "c3", Name: "other", FactoryGrants: []MCPFactoryProjectGrant{grant}})
	other := factoryToolOK(t, f.srv, tokenB, factoryToolCreateDraft, f.proposal("create-1"))
	if other["itemId"] == itemID {
		t.Fatal("a second client's identical request id replayed the first client's item")
	}

	// Authorisation is checked before the replay: a revoked grant denies the
	// retry instead of handing back what it originally produced.
	if err := f.revoke(); err != nil {
		t.Fatal(err)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-1")); code != factoryCodeNotFound {
		t.Fatalf("replay after revocation = %q, want %q", code, factoryCodeNotFound)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolApproveAndQueue, f.approve(itemID, "approve-1", 2, factoryAuthorityUserDirected)); code != factoryCodeNotFound {
		t.Fatalf("approval replay after revocation = %q, want %q", code, factoryCodeNotFound)
	}
}

// TestMCPFactoryToolGrantRevokeRacesMutation races a grant revocation against
// a mutation through the MCP tools, so the ordering the policy lock guarantees
// is exercised on the path a client actually drives.
func TestMCPFactoryToolGrantRevokeRacesMutation(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	created := 0
	const rounds = 16
	for round := 0; round < rounds; round++ {
		if err := f.restoreGrant(fullGrant()); err != nil {
			t.Fatal(err)
		}
		requestID := fmt.Sprintf("race-%d", round)
		start := make(chan struct{})
		mutationDone := make(chan struct{})
		revokeDone := make(chan struct{})
		var reply factoryToolReply
		var value map[string]any
		var mutationErr error
		var revokeErr error
		go func() {
			defer close(mutationDone)
			<-start
			reply, value, mutationErr = callFactoryTool(f.srv, f.token, factoryToolCreateDraft, f.proposal(requestID))
		}()
		go func() {
			defer close(revokeDone)
			<-start
			revokeErr = f.revoke()
		}()
		close(start)
		<-mutationDone
		<-revokeDone
		if mutationErr != nil {
			t.Fatalf("round %d: %v", round, mutationErr)
		}
		if revokeErr != nil {
			t.Fatalf("round %d: revocation: %v", round, revokeErr)
		}
		// The two orderings are the only outcomes: either the revocation was
		// admitted first and the mutation is denied without a write, or the
		// mutation committed under the lock and the revocation landed after.
		if !reply.IsError {
			created++
			itemID, _ := value["itemId"].(string)
			if _, err := f.store.Get(itemID); err != nil {
				t.Fatalf("round %d: the returned item is not in the journal: %v", round, err)
			}
		} else if value["code"] != factoryCodeNotFound {
			t.Fatalf("round %d: denial code = %v, want %q", round, value["code"], factoryCodeNotFound)
		}
		// The revocation that returned is in force for the next operation.
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, f.proposal(requestID+"-after")); code != factoryCodeNotFound {
			t.Fatalf("round %d: mutation after revocation = %q, want %q", round, code, factoryCodeNotFound)
		}
	}
	if n := len(f.api.List()); n != created {
		t.Fatalf("the journal holds %d items, want exactly the %d admitted mutations", n, created)
	}
}

func TestMCPFactoryToolResultsProtocolShape(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	// A success is one text block holding a JSON object, with isError false
	// and no structured duplicate of the text.
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolProjects, map[string]any{})
	if reply.IsError {
		t.Fatalf("factory_projects failed: %v", value)
	}
	raw := callMCPRaw(t, f.srv, f.token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factory_projects","arguments":{}}}`)
	envelope, _ := json.Marshal(raw.Result)
	var shape map[string]any
	if err := json.Unmarshal(envelope, &shape); err != nil {
		t.Fatal(err)
	}
	if _, ok := shape["structuredContent"]; ok {
		t.Fatal("the tool result carries structuredContent beside the text")
	}
	if _, ok := shape["isError"]; !ok {
		t.Fatal("the tool result has no isError field")
	}

	// A domain failure is isError true with a code and a message, and nothing
	// else.
	code := factoryToolErrorCode(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": "no-such-project"})
	if code != factoryCodeNotFound {
		t.Fatalf("unknown project = %q", code)
	}
	_, failure := runFactoryTool(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": "no-such-project"})
	if len(failure) != 2 {
		t.Fatalf("domain failure = %v, want exactly code and message", failure)
	}
	if message, _ := failure["message"].(string); message == "" || strings.Contains(message, "no-such-project") {
		t.Fatalf("domain failure message = %q, want a fixed message that names neither id", message)
	}

	// Unknown fields, trailing data and a client-supplied project root are
	// rejected requests, distinguishable from protocol failures.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID, "extra": true}); code != factoryCodeInvalidInput {
		t.Fatalf("unknown field = %q", code)
	}
	// Trailing data after the arguments object is refused by the tool's own
	// decoder. It cannot be sent inside a JSON-RPC envelope — that would be
	// malformed JSON — so it is asserted where it is enforced.
	var projectArgs factoryToolProjectArgs
	if err := decodeFactoryToolArgs(json.RawMessage(`{"projectId":"p"}{}`), &projectArgs); err != errFactoryToolInput {
		t.Fatalf("trailing argument data = %v, want the tool's input error", err)
	}
	if err := decodeFactoryToolArgs(json.RawMessage(`{"projectId":"p","extra":true}`), &projectArgs); err != errFactoryToolInput {
		t.Fatalf("an unknown argument field = %v, want the tool's input error", err)
	}
	rooted := f.proposal("root-supplied")
	rooted["config"] = map[string]any{"repoId": "repo-1", "targetBranch": "main", "native": true, "projectRoot": t.TempDir()}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, rooted); code != factoryCodeInvalidInput {
		t.Fatalf("client-supplied projectRoot = %q, want %q", code, factoryCodeInvalidInput)
	}
	noRequestID := f.proposal("")
	delete(noRequestID, "requestId")
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, noRequestID); code != factoryCodeInvalidInput {
		t.Fatalf("missing requestId = %q, want %q", code, factoryCodeInvalidInput)
	}

	// The plan and spec limit is the existing one and is enforced inside the
	// envelope.
	oversized := f.proposal("too-long")
	oversized["plan"] = strings.Repeat("x", factoryImportLimit+1)
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, oversized); code != factoryCodeInvalidInput {
		t.Fatalf("plan over the import limit = %q, want %q", code, factoryCodeInvalidInput)
	}

	// An unknown tool is a JSON-RPC invalid-params error, not a domain
	// failure: the two are distinguishable.
	unknown := callMCPRaw(t, f.srv, f.token,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factory_nope","arguments":{}}}`)
	if unknown.Error == nil || unknown.Error.Code != rpcInvalidParams {
		t.Fatalf("unknown tool = %+v, want a JSON-RPC invalid-params error", unknown.Error)
	}

	// The envelope limit carries a draft's pictures beside its text (pictures
	// P1), and it is answered before the method runs.
	huge := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factory_projects","arguments":{"pad":"` +
		strings.Repeat("x", factoryCreateBodyLimit) + `"}}}`
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(huge))
	req.Header.Set("Authorization", "Bearer "+f.token)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("oversized envelope = %d, want 413", rec.Code)
	}

	// Every factory operation authenticates.
	anon := httptest.NewRequest("POST", "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factory_projects","arguments":{}}}`))
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, anon)
	if rec.Code != 401 {
		t.Fatalf("unauthenticated factory call = %d, want 401", rec.Code)
	}
}

func TestMCPFactoryLegacyFleetToolsUnchanged(t *testing.T) {
	s, token := testServerWithClient(t, MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true})
	registerGitRepo(t, s.fleet, "r1")

	// The tools are still there, with the arguments they always required.
	out := callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, _ := json.Marshal(out.Result)
	var listed struct {
		Tools []struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"spawn": {"repoId", "title"}, "status": {"agentId"}, "result": {"agentId"},
		"send": {"agentId", "text"}, "cancel": {"agentId"}, "list": nil,
	}
	seen := map[string]bool{}
	for _, tool := range listed.Tools {
		required, ok := want[tool.Name]
		if !ok {
			continue
		}
		seen[tool.Name] = true
		var got []string
		if list, ok := tool.InputSchema["required"].([]any); ok {
			for _, r := range list {
				got = append(got, r.(string))
			}
		}
		if strings.Join(got, ",") != strings.Join(required, ",") {
			t.Fatalf("%s required = %v, want %v", tool.Name, got, required)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("the legacy tool %s is gone", name)
		}
	}

	// spawn still returns its bare result: no MCP content envelope, so a
	// legacy consumer keeps working byte for byte.
	spawn := callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{
		"name":"spawn","arguments":{"repoId":"r1","title":"add a flag","prompt":"do it"}}}`)
	if spawn.Error != nil {
		t.Fatalf("spawn: %s", spawn.Error.Message)
	}
	spawnResult := decodeBareResult(t, spawn)
	if _, ok := spawnResult["content"]; ok {
		t.Fatal("spawn acquired the factory tools' content envelope")
	}
	if _, ok := spawnResult["isError"]; ok {
		t.Fatal("spawn acquired an isError field")
	}
	if spawnResult["url"] == "" {
		t.Fatalf("spawn result = %v, want the operator URL it always returned", spawnResult)
	}
	if status, _ := spawnResult["status"].(string); status != "pending" && status != "running" {
		t.Fatalf("spawn status = %v, want pending or running", spawnResult["status"])
	}

	agentID := mustSubmit(t, s.fleet, SpawnRequest{
		Origin: OriginMCP, ClientID: "c1", RepoID: "r1", Title: "legacy work", Prompt: "y",
	})

	// status and result still answer with their own flat objects.
	status := decodeBareResult(t, callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{
		"name":"status","arguments":{"agentId":"`+agentID+`"}}}`))
	if _, ok := status["content"]; ok {
		t.Fatal("status acquired the factory tools' content envelope")
	}
	if status["agentId"] != agentID || status["status"] == nil {
		t.Fatalf("status result = %v", status)
	}
	result := decodeBareResult(t, callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{
		"name":"result","arguments":{"agentId":"`+agentID+`"}}}`))
	if _, ok := result["content"]; ok {
		t.Fatal("result acquired the factory tools' content envelope")
	}
	if _, ok := result["changedFiles"]; !ok {
		t.Fatalf("result = %v, want the changed files field it always had", result)
	}

	// list is still {agents: [...]}.
	list := decodeBareResult(t, callMCPRaw(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{
		"name":"list","arguments":{}}}`))
	if _, ok := list["content"]; ok {
		t.Fatal("list acquired the factory tools' content envelope")
	}
	agents, _ := list["agents"].([]any)
	found := false
	for _, entry := range agents {
		agent, _ := entry.(map[string]any)
		if agent["agentId"] == agentID {
			found = true
		}
	}
	if !found {
		t.Fatalf("list returned %v, want this client's agents including %s", list["agents"], agentID)
	}
}

// decodeBareResult decodes a legacy tool's bare JSON result.
func decodeBareResult(t *testing.T, out rpcResponse) map[string]any {
	t.Helper()
	if out.Error != nil {
		t.Fatalf("rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode result: %v (%s)", err, raw)
	}
	return value
}

// revisionGrant is the plan-revision capability set, plus what a test needs to
// create the item it proposes against. Nothing here is implied: every
// capability is switched on explicitly, exactly as the editor writes one.
func revisionGrant() MCPFactoryProjectGrant {
	return MCPFactoryProjectGrant{
		Read: true, CreateDraft: true,
		AssessPlanChanges: true, ApproveRoutineRevision: true,
		ApprovalAuthority: factoryAuthorityNone,
	}
}

// installRevisionPlanner installs a planner, so a proposed revision records
// the assessment intent these tools claim and answer. A host with no planner
// records none, which is the revision visibility spec's D2.
func (f *mcpFactoryToolFixture) installRevisionPlanner(t *testing.T) {
	t.Helper()
	concrete, ok := f.api.(*factoryAPI)
	if !ok || concrete.controller == nil {
		t.Fatal("the fixture has no factory controller to install a planner on")
	}
	concrete.controller.setRevisionPlanner(&fakeRevisionPlanner{available: true})
}

// revisionItem creates one approved item and proposes a revision against it,
// recording the assessment intent the project's default asks for.
func (f *mcpFactoryToolFixture) revisionItem(t *testing.T, requestID, plan, spec string) (FactoryItem, FactoryRevisionProposal) {
	t.Helper()
	f.installRevisionPlanner(t)
	item := f.createDraft(t, f.clientID, f.handoff("create-"+requestID))
	approved, err := f.api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "approve-" + requestID, Kind: "approve", ExpectedVersion: item.Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f.proposeRevision(t, approved, requestID, plan, spec)
}

// proposeRevision retires whatever is unresolved and saves one new candidate,
// so a test can start a fresh attempt on the same item.
func (f *mcpFactoryToolFixture) proposeRevision(t *testing.T, item FactoryItem, requestID, plan, spec string) (FactoryItem, FactoryRevisionProposal) {
	t.Helper()
	if len(item.Proposals) > 0 {
		if last := item.Proposals[len(item.Proposals)-1]; factoryRevisionUnresolved(last.Status) {
			superseded, err := f.api.Command(context.Background(), item.ID, FactoryCommand{
				RequestID: "supersede-" + requestID, Kind: "revision_supersede", ExpectedVersion: item.Version,
				Revision: &FactoryRevisionCommand{ProposalID: last.ID, ProposalVersion: last.Version},
			})
			if err != nil {
				t.Fatal(err)
			}
			item = superseded
		}
	}
	active := item.Approvals[len(item.Approvals)-1]
	saved, err := f.api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "propose-" + requestID, Kind: "revision_propose", ExpectedVersion: item.Version,
		Revision: &FactoryRevisionCommand{
			BaseRevision: active.Revision, BaseHash: active.PlanHash,
			Plan: plan, Spec: spec, CandidateHash: FactoryPlanHash(plan, spec),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return saved, saved.Proposals[len(saved.Proposals)-1]
}

// revisionState reads the item and its latest proposal as the journal holds
// them.
func (f *mcpFactoryToolFixture) revisionState(t *testing.T, itemID string) (FactoryItem, FactoryRevisionProposal) {
	t.Helper()
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	return item, item.Proposals[len(item.Proposals)-1]
}

// revisionClaimArgs builds a claim call naming the attempt the journal holds.
func (f *mcpFactoryToolFixture) revisionClaimArgs(item FactoryItem, p FactoryRevisionProposal, requestID string) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "itemId": item.ID, "requestId": requestID,
		"expectedVersion": item.Version, "proposalId": p.ID,
		"proposalVersion": p.Version, "attemptId": p.AssessmentAttemptID,
	}
}

// claimRevision claims the item's current attempt through the tool.
func (f *mcpFactoryToolFixture) claimRevision(t *testing.T, itemID, requestID string) map[string]any {
	t.Helper()
	item, p := f.revisionState(t, itemID)
	return factoryToolOK(t, f.srv, f.token, factoryToolRevisionClaim, f.revisionClaimArgs(item, p, requestID))
}

// revisionJudgement is the assessment a client delivers for one proposal: bound
// to the candidate the proposal carries.
func revisionJudgement(p FactoryRevisionProposal, classification, recommendation, strategy string) FactoryRevisionAssessment {
	return FactoryRevisionAssessment{
		Classification: classification,
		Reason:         "the candidate only restates an existing step",
		Recommendation: recommendation, Strategy: strategy, AssessorID: "planner-c1",
		CandidateHash: p.CandidateHash, BaseRevision: p.BaseRevision,
	}
}

// deliverAssessment sends one assessment of the attempt that was claimed last,
// on behalf of whichever client holds token.
func (f *mcpFactoryToolFixture) deliverAssessment(t *testing.T, token, itemID, requestID string, a FactoryRevisionAssessment) (factoryToolReply, map[string]any) {
	t.Helper()
	item, p := f.revisionState(t, itemID)
	args := f.revisionClaimArgs(item, p, requestID)
	args["assessment"] = a
	return runFactoryTool(t, f.srv, token, factoryToolRevisionAssess, args)
}

// TestMCPRevisionProjectScopeAndGrant checks the revision tools are gated by
// the grant they name and by the project the item belongs to: a client holding
// read but not assessPlanChanges learns nothing, and another project's item is
// not reachable through this project's id.
func TestMCPRevisionProjectScopeAndGrant(t *testing.T) {
	f := newMCPFactoryToolFixture(t, revisionGrant())
	item, p := f.revisionItem(t, "one", "revised plan\n", "revised spec")

	// The pending list names this proposal, its attempt and the exact candidate.
	listed := factoryToolOK(t, f.srv, f.token, factoryToolRevisionPending, map[string]any{"projectId": f.projectID})
	proposals, _ := listed["proposals"].([]any)
	if len(proposals) != 1 {
		t.Fatalf("pending listed %v, want one proposal", listed["proposals"])
	}
	entry, _ := proposals[0].(map[string]any)
	if entry["itemId"] != item.ID || entry["proposalId"] != p.ID || entry["attemptId"] != p.AssessmentAttemptID ||
		entry["candidateHash"] != p.CandidateHash || entry["autoAssess"] != true {
		t.Fatalf("pending entry = %v", entry)
	}

	// The claim returns the assignment, bound to the stored bytes.
	assignment := f.claimRevision(t, item.ID, "claim-1")
	active := item.Approvals[len(item.Approvals)-1]
	if assignment["candidateHash"] != p.CandidateHash || assignment["attemptId"] != p.AssessmentAttemptID {
		t.Fatalf("the assignment is not bound to the candidate: %v", assignment)
	}
	if assignment["approvedPlan"] != active.Plan || assignment["approvedSpec"] != active.Spec ||
		assignment["proposedPlan"] != p.Plan || assignment["proposedSpec"] != p.Spec {
		t.Fatalf("the assignment lost the plan text: %v", assignment)
	}
	if assignment["baseRevision"] != float64(p.BaseRevision) {
		t.Fatalf("assignment base revision = %v, want %d", assignment["baseRevision"], p.BaseRevision)
	}

	// Another project's item is not reachable through this project.
	otherRoot := t.TempDir()
	if err := f.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	otherReq := f.handoff("other-project")
	otherReq.Config.ProjectRoot = otherRoot
	other, err := f.store.Create(otherReq, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	item, p = f.revisionState(t, item.ID)
	crossProject := f.revisionClaimArgs(item, p, "claim-cross")
	crossProject["itemId"] = other.ID
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRevisionClaim, crossProject); code != factoryCodeNotFound {
		t.Fatalf("another project's item answered %q", code)
	}

	// A grant without the assessment capability sees nothing and claims
	// nothing, so a project id cannot be used to learn that work exists.
	if err := f.restoreGrant(MCPFactoryProjectGrant{ProjectID: f.projectID, Read: true, ApprovalAuthority: factoryAuthorityNone}); err != nil {
		t.Fatal(err)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRevisionPending, map[string]any{"projectId": f.projectID}); code != factoryCodeNotFound {
		t.Fatalf("a read-only grant listed pending assessments: %q", code)
	}
	item, p = f.revisionState(t, item.ID)
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRevisionClaim, f.revisionClaimArgs(item, p, "claim-readonly")); code != factoryCodeNotFound {
		t.Fatalf("a read-only grant claimed an assessment: %q", code)
	}
	if still := f.mustProposal(t, item.ID); still.AssessmentState != "assessing" {
		t.Fatalf("a denied claim moved the proposal: %+v", still)
	}
}

// mustProposal reads the latest proposal of one item.
func (f *mcpFactoryToolFixture) mustProposal(t *testing.T, itemID string) FactoryRevisionProposal {
	t.Helper()
	_, p := f.revisionState(t, itemID)
	return p
}

// TestMCPRevisionAssessmentClaimedByOneClient checks the rule the specification
// states most explicitly: an assessment is accepted only from the client that
// claimed that attempt. Without it, one grant holder could answer a question
// another was given, and any client could answer the one the planner was asked.
func TestMCPRevisionAssessmentClaimedByOneClient(t *testing.T) {
	f := newMCPFactoryToolFixture(t, revisionGrant())
	other := revisionGrant()
	other.ProjectID = f.projectID
	_, otherToken := testAddClient(t, f.srv, MCPClient{ID: "c2", Name: "second", FactoryGrants: []MCPFactoryProjectGrant{other}})

	item, p := f.revisionItem(t, "claim-owner", "revised plan\n", "revised spec")
	factoryToolOK(t, f.srv, otherToken, factoryToolRevisionClaim, f.revisionClaimArgs(item, p, "claim-c2"))
	claimed, p := f.revisionState(t, item.ID)

	// The project's first client holds the same capability, and still cannot
	// answer an attempt it did not claim.
	misdirected := f.revisionClaimArgs(claimed, p, "assess-c1")
	misdirected["assessment"] = revisionJudgement(p, "routine_clarification", "amend", "wait_safe")
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRevisionAssess, misdirected); code != factoryCodeNotFound {
		t.Fatalf("a client delivered a claim it did not hold: %q", code)
	}
	if after := f.mustProposal(t, item.ID); after.AssessmentState != "assessing" || after.Assessment != nil {
		t.Fatalf("a refused delivery moved the proposal: %+v", after)
	}

	// The claimant itself still may.
	own := f.revisionClaimArgs(claimed, p, "assess-c2")
	own["assessment"] = revisionJudgement(p, "routine_clarification", "amend", "wait_safe")
	if reply, value := runFactoryTool(t, f.srv, otherToken, factoryToolRevisionAssess, own); reply.IsError {
		t.Fatalf("the claiming client could not deliver its own assessment: %v", value)
	}

	// A claim the controller journalled carries no client provenance, so no MCP
	// client can answer it — the planner's question is not a client's to answer.
	plannerItem, plannerProposal := f.revisionItem(t, "planner-claim", "revised plan\n", "revised spec")
	now := time.Now().UTC()
	journalled, err := f.store.Update(plannerItem.ID, "seed-planner-claim", plannerItem.Version,
		json.RawMessage(`{"kind":"revision_assess_claim"}`), func(dst *FactoryItem) error {
			proposal := &dst.Proposals[len(dst.Proposals)-1]
			proposal.AssessmentState = "assessing"
			proposal.Version++
			proposal.UpdatedAt = now
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: "revision_assessment_claimed", Message: proposal.AssessmentAttemptID, EffectID: proposal.ID})
			return nil
		}, now)
	if err != nil {
		t.Fatalf("seeding a controller claim: %v", err)
	}
	_, plannerProposal = f.revisionState(t, journalled.ID)
	stealing := f.revisionClaimArgs(journalled, plannerProposal, "assess-planner")
	stealing["assessment"] = revisionJudgement(plannerProposal, "routine_clarification", "amend", "wait_safe")
	if code := factoryToolErrorCode(t, f.srv, otherToken, factoryToolRevisionAssess, stealing); code != factoryCodeNotFound {
		t.Fatalf("a client answered the planner's own claim: %q", code)
	}
	if after := f.mustProposal(t, journalled.ID); after.Assessment != nil || after.AssessmentState != "assessing" {
		t.Fatalf("an answer to the planner's claim was recorded: %+v", after)
	}
}

// TestMCPRevisionRoutineAuthorizationPolicy checks the four facts that have to
// hold together before a routine clarification is authorized, and that
// everything else is recorded and left for the operator. A pause
// recommendation is recorded and claims no pause in every case.
func TestMCPRevisionRoutineAuthorizationPolicy(t *testing.T) {
	withoutRoutine := func(g MCPFactoryProjectGrant) MCPFactoryProjectGrant {
		g.ApproveRoutineRevision = false
		return g
	}
	for _, tc := range []struct {
		name           string
		grant          func(MCPFactoryProjectGrant) MCPFactoryProjectGrant
		designated     string
		delegation     bool
		classification string
		strategy       string
		wantStatus     string
		wantAuthority  string
	}{
		{name: "delegated routine clarification", designated: "c1", delegation: true,
			classification: "routine_clarification", strategy: "interrupt",
			wantStatus: "authorized", wantAuthority: factoryAuthorityRoutineRevision},
		{name: "delegation off", designated: "c1", delegation: false,
			classification: "routine_clarification", strategy: "wait_safe",
			wantStatus: "awaiting_authorization"},
		{name: "scope change is never routine", designated: "c1", delegation: true,
			classification: "scope_change", strategy: "hold",
			wantStatus: "awaiting_authorization"},
		{name: "needs user is never routine", designated: "c1", delegation: true,
			classification: "needs_user", strategy: "hold",
			wantStatus: "awaiting_authorization"},
		{name: "no routine capability", grant: withoutRoutine, designated: "c1", delegation: true,
			classification: "routine_clarification", strategy: "wait_safe",
			wantStatus: "awaiting_authorization"},
		{name: "designated client is another", designated: "c2", delegation: true,
			classification: "routine_clarification", strategy: "wait_safe",
			wantStatus: "awaiting_authorization"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := revisionGrant()
			if tc.grant != nil {
				grant = tc.grant(grant)
			}
			f := newMCPFactoryToolFixture(t, grant)
			if tc.designated != "c1" {
				// The settings route only accepts a client that exists.
				f.addClient(t, tc.designated, revisionGrant())
			}
			f.setDelegation(t, tc.delegation, tc.designated)

			item, p := f.revisionItem(t, "one", "revised plan\n", "revised spec")
			f.claimRevision(t, item.ID, "claim")
			reply, value := f.deliverAssessment(t, f.token, item.ID, "assess",
				revisionJudgement(p, tc.classification, "amend", tc.strategy))
			if reply.IsError {
				t.Fatalf("the assessment was refused: %v", value)
			}
			if value["status"] != tc.wantStatus {
				t.Fatalf("status = %v, want %q", value["status"], tc.wantStatus)
			}
			if got, _ := value["authority"].(string); got != tc.wantAuthority {
				t.Fatalf("authority = %q, want %q", got, tc.wantAuthority)
			}
			// The recommendation is recorded, and it is not a pause.
			if value["strategy"] != tc.strategy || value["classification"] != tc.classification {
				t.Fatalf("the recommendation was not recorded: %v", value)
			}
			if pause, _ := value["pauseState"].(string); pause != "" {
				t.Fatalf("a recommendation claimed the pause %q", pause)
			}

			// The journal agrees with the projection, and keeps the
			// classification and the planner's provenance explicit.
			_, recorded := f.revisionState(t, item.ID)
			if recorded.Status != tc.wantStatus || recorded.Authority != tc.wantAuthority || recorded.PauseState != "" || recorded.PauseRequestID != "" {
				t.Fatalf("recorded proposal = %+v", recorded)
			}
			if recorded.Assessment == nil || recorded.Assessment.Classification != tc.classification ||
				recorded.Assessment.Strategy != tc.strategy || recorded.Assessment.AssessorID != "planner-c1" ||
				recorded.Assessment.CandidateHash != p.CandidateHash || recorded.Assessment.BaseRevision != p.BaseRevision {
				t.Fatalf("recorded assessment = %+v", recorded.Assessment)
			}
			if recorded.Routing != "amend" || recorded.AssessmentState != "assessed" {
				t.Fatalf("routing/state = %q/%q", recorded.Routing, recorded.AssessmentState)
			}
			if tc.wantAuthority != "" && recorded.AuthorizedBy != f.clientID {
				t.Fatalf("authorizedBy = %q, want the claiming client", recorded.AuthorizedBy)
			}
			if tc.wantAuthority == "" && recorded.AuthorizedBy != "" {
				t.Fatalf("an unauthorized proposal names an authorizer: %+v", recorded)
			}
		})
	}
}

// withEdges states a draft's queue edges on a create or update argument object.
// A nil list leaves the argument out, which is how a caller that names no edge
// of that kind sends it.
func withEdges(args map[string]any, needs, notAlongside []string) map[string]any {
	if needs != nil {
		args["needs"] = needs
	}
	if notAlongside != nil {
		args["notAlongside"] = notAlongside
	}
	return args
}

// edgeNeedStates reads the get view's needs back as id → state.
func edgeNeedStates(t *testing.T, got map[string]any) map[string]string {
	t.Helper()
	raw, ok := got["needs"].([]any)
	if !ok {
		return nil
	}
	states := make(map[string]string, len(raw))
	for _, entry := range raw {
		need, _ := entry.(map[string]any)
		id, _ := need["itemId"].(string)
		state, _ := need["state"].(string)
		if id == "" || state == "" {
			t.Fatalf("a projected need has no id or no state: %v", entry)
		}
		states[id] = state
	}
	return states
}

// seedNeedState stores the state a need's rules read, and the state of its
// delivery pull request when prState is set. It is the fixture's own write, not
// a tool call: the states a need can be in are the scheduler's to produce.
func (f *mcpFactoryToolFixture) seedNeedState(t *testing.T, itemID, state, prState string) {
	t.Helper()
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Update(itemID, "seed-need-"+itemID+"-"+state+"-"+prState, item.Version,
		json.RawMessage(`{"seed":"need-state"}`), func(dst *FactoryItem) error {
			dst.State = state
			dst.PRs = nil
			if prState != "" {
				dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", State: prState}}
			}
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatalf("seed %s as %s/%s: %v", itemID, state, prState, err)
	}
}

// TestMCPFactoryDraftCarriesEdges proves a client that may create and edit
// drafts can give them needs and not-alongside edges, that the store keeps what
// it was sent, and that the read view reports each need with its state.
func TestMCPFactoryDraftCarriesEdges(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	base := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("edges-base"))
	baseID := base["itemId"].(string)
	other := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("edges-other"))
	otherID := other["itemId"].(string)

	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft,
		withEdges(f.proposal("edges-dependent"), []string{baseID}, []string{otherID}))
	dependentID := created["itemId"].(string)

	// The store holds the edges the draft named, on the item the scheduler
	// reads and on the draft it was made from.
	stored, err := f.store.Get(dependentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Needs) != 1 || stored.Needs[0] != baseID {
		t.Fatalf("journalled needs = %v, want [%s]", stored.Needs, baseID)
	}
	if len(stored.NotAlongside) != 1 || stored.NotAlongside[0] != otherID {
		t.Fatalf("journalled notAlongside = %v, want [%s]", stored.NotAlongside, otherID)
	}
	if len(stored.Draft.Needs) != 1 || stored.Draft.Needs[0] != baseID {
		t.Fatalf("the draft's needs = %v, want [%s]", stored.Draft.Needs, baseID)
	}

	// A duplicated list is one statement of the edges, and the journal keeps
	// it as one: sorted and without repetitions.
	duplicated := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft,
		withEdges(f.proposal("edges-duplicated"), []string{otherID, baseID, otherID}, nil))
	normalized, err := f.store.Get(duplicated["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if len(normalized.Needs) != 2 || !factorySameEdges(normalized.Needs, []string{baseID, otherID}) {
		t.Fatalf("duplicated needs were not normalized: %v", normalized.Needs)
	}

	// The read view shows the edges, with each need's state derived from the
	// item it names: the need is still a draft, so the dependent waits.
	got := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	if states := edgeNeedStates(t, got); states[baseID] != "waiting" {
		t.Fatalf("needs = %v, want %s waiting", states, baseID)
	}
	if notAlongside, _ := got["notAlongside"].([]any); len(notAlongside) != 1 || notAlongside[0] != otherID {
		t.Fatalf("get returned notAlongside %v, want [%s]", got["notAlongside"], otherID)
	}

	// An edit states the draft's edges too: the need moves to the other item
	// and the not-alongside edge is dropped with the rest of the old content.
	updated := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft,
		withEdges(f.update(dependentID, "edges-update", 1, "Revised"), []string{otherID}, nil))
	if updated["version"].(float64) != 2 {
		t.Fatalf("update returned %v", updated)
	}
	edited, err := f.store.Get(dependentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(edited.Needs) != 1 || edited.Needs[0] != otherID {
		t.Fatalf("edited needs = %v, want [%s]", edited.Needs, otherID)
	}
	if len(edited.NotAlongside) != 0 {
		t.Fatalf("the dropped not-alongside edge survived: %v", edited.NotAlongside)
	}
	got = factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	if states := edgeNeedStates(t, got); len(states) != 1 || states[otherID] != "waiting" {
		t.Fatalf("needs after the edit = %v, want only %s waiting", states, otherID)
	}
	if _, ok := got["notAlongside"]; ok {
		t.Fatalf("an item with no not-alongside edges carries the field: %v", got["notAlongside"])
	}
}

// TestMCPFactoryDraftRefusesACycle proves an edge set the store cannot carry is
// refused as a rejected argument — invalid_input, naming no item — and that
// nothing is written behind the refusal.
func TestMCPFactoryDraftRefusesACycle(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	first := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("cycle-first"))
	firstID := first["itemId"].(string)
	second := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft,
		withEdges(f.proposal("cycle-second"), []string{firstID}, nil))
	secondID := second["itemId"].(string)

	// second needs first, so first may not need second: that would close a
	// cycle among needs.
	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolUpdateDraft,
		withEdges(f.update(firstID, "cycle-update", 1, "First"), []string{secondID}, nil))
	if !reply.IsError {
		t.Fatalf("a cycle was accepted: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
		t.Fatalf("a refused cycle = %q, want %q", code, factoryCodeInvalidInput)
	}
	if message, _ := value["message"].(string); message != "invalid request" {
		t.Fatalf("a refused cycle answered %q, want the fixed rejection text", message)
	}
	if text := reply.Content[0].Text; strings.Contains(text, firstID) || strings.Contains(text, secondID) {
		t.Fatalf("a refused edge names an item: %s", text)
	}
	refused, err := f.store.Get(firstID)
	if err != nil {
		t.Fatal(err)
	}
	if len(refused.Needs) != 0 || refused.Version != 1 {
		t.Fatalf("the refused edit was written anyway: needs %v, version %d", refused.Needs, refused.Version)
	}

	// An edge naming an item this journal does not hold is refused the same
	// way, and no item is created.
	unknown := withEdges(f.proposal("cycle-unknown"), []string{"not-an-item"}, nil)
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolCreateDraft, unknown); code != factoryCodeInvalidInput {
		t.Fatalf("a create naming an unknown need = %q, want %q", code, factoryCodeInvalidInput)
	}
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("the refused create wrote an item: %d items", n)
	}

	// A draft that names no edge is unaffected: the same replacement succeeds,
	// because the refusal above wrote nothing.
	if plain := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(firstID, "cycle-plain", 1, "First")); plain["version"].(float64) != 2 {
		t.Fatalf("an edit with no edges returned %v", plain)
	}
}

// TestMCPFactoryGetShowsNeeds proves the read view reports each need's id with
// the state derived from the item it names, and only for items that have
// edges.
func TestMCPFactoryGetShowsNeeds(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	ready := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("needs-ready"))
	readyID := ready["itemId"].(string)
	stopped := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("needs-stopped"))
	stoppedID := stopped["itemId"].(string)
	merged := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("needs-merged"))
	mergedID := merged["itemId"].(string)

	// An item with no edges reports neither field: an item created before
	// edges existed reads exactly as it always did.
	plain := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": readyID})
	if _, ok := plain["needs"]; ok {
		t.Fatalf("an item with no needs carries the field: %v", plain["needs"])
	}
	if _, ok := plain["notAlongside"]; ok {
		t.Fatalf("an item with no not-alongside edges carries the field: %v", plain["notAlongside"])
	}

	dependent := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft,
		withEdges(f.proposal("needs-dependent"), []string{readyID, stoppedID, mergedID}, nil))
	dependentID := dependent["itemId"].(string)

	// Every need is a draft, so the dependent waits on all of them.
	got := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	for id, state := range edgeNeedStates(t, got) {
		if state != "waiting" {
			t.Fatalf("need %s reported %q while it is a draft", id, state)
		}
	}
	if states := edgeNeedStates(t, got); len(states) != 3 {
		t.Fatalf("get reported %d needs, want the three it was given", len(states))
	}

	// Each need's state is derived from the item it names, never copied onto
	// the dependent: ready starts it, a merge satisfies it, a closed item fails
	// it and a paused one waits for it (factory pause and close D5).
	f.seedNeedState(t, readyID, "ready", "open")
	f.seedNeedState(t, stoppedID, "stopped", "")
	f.seedNeedState(t, mergedID, "closed", "merged")
	got = factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	states := edgeNeedStates(t, got)
	if states[readyID] != "ready" || states[stoppedID] != "waiting" || states[mergedID] != "merged" {
		t.Fatalf("needs = %v, want %s ready, %s waiting and %s merged", states, readyID, stoppedID, mergedID)
	}
	// A closed need closed without merging fails the dependent.
	f.seedNeedState(t, stoppedID, "closed", "closed")
	got = factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	if state := edgeNeedStates(t, got)[stoppedID]; state != "failed" {
		t.Fatalf("a need closed without a merged delivery pull request reported %q", state)
	}

	// A need whose item closed without its delivery pull request merging is
	// failed too.
	f.seedNeedState(t, mergedID, "closed", "closed")
	got = factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": dependentID})
	if state := edgeNeedStates(t, got)[mergedID]; state != "failed" {
		t.Fatalf("a need closed without a merged delivery pull request reported %q", state)
	}
}

// submitArgs is a factory_submit_plans argument object for this fixture's
// project: one call's plans, in the order they run, and the feature they belong
// to.
func (f *mcpFactoryToolFixture) submitArgs(requestID string, plans ...map[string]any) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "requestId": requestID,
		"title": "The feature", "plans": plans,
	}
}

// submitConfig is the configuration a submitted plan starts from: the fixture's
// own valid proposal config, which a plan may state itself or inherit from the
// call's defaults.
func (f *mcpFactoryToolFixture) submitConfig() map[string]any {
	return f.proposal("submit-config")["config"].(map[string]any)
}

// submittedPlan is one plan of a submission, with the fixture's plan and spec
// and whatever the plan adds: its config, its edges, the entry it starts.
func (f *mcpFactoryToolFixture) submittedPlan(key string, extra map[string]any) map[string]any {
	plan := map[string]any{
		"key": key, "title": "Add " + key,
		"plan": "implement " + key, "spec": "the specification for " + key,
	}
	for name, value := range extra {
		plan[name] = value
	}
	return plan
}

// submittedPlans reads the plans a submission answered with, in list order.
func submittedPlans(t *testing.T, value map[string]any) []map[string]any {
	t.Helper()
	raw, ok := value["plans"].([]any)
	if !ok {
		t.Fatalf("the submission answered no plans: %v", value)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, plan := range raw {
		entry, ok := plan.(map[string]any)
		if !ok {
			t.Fatalf("a submitted plan is not an object: %v", plan)
		}
		out = append(out, entry)
	}
	return out
}

// TestMCPFactorySubmitPlansCreatesTheSet: one call writes every plan as a draft,
// in the order the call gives, with its key edges resolved to the items the
// earlier plans became and one submission identity on all of them.
func TestMCPFactorySubmitPlansCreatesTheSet(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-set",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
		f.submittedPlan("docs", map[string]any{"config": config, "notAlongside": []string{"key:ui"}}),
	))
	if result["projectId"] != f.projectID {
		t.Fatalf("the submission answered project %v, want %s", result["projectId"], f.projectID)
	}
	submissionID, _ := result["submissionId"].(string)
	if submissionID == "" {
		t.Fatalf("the submission carries no id: %v", result)
	}

	keys := []string{"api", "ui", "docs"}
	plans := submittedPlans(t, result)
	if len(plans) != len(keys) {
		t.Fatalf("the submission answered %d plans, want %d", len(plans), len(keys))
	}
	ids := map[string]string{}
	for at, plan := range plans {
		if plan["key"] != keys[at] {
			t.Fatalf("plan %d is %v, want %q", at, plan["key"], keys[at])
		}
		id, _ := plan["itemId"].(string)
		if id == "" {
			t.Fatalf("plan %q answered no item: %v", keys[at], plan)
		}
		ids[keys[at]] = id
		if plan["state"] != "draft" || plan["version"] != float64(1) {
			t.Fatalf("plan %q answered %v, want a draft at version 1", keys[at], plan)
		}
		if _, refused := plan["refused"]; refused {
			t.Fatalf("an unapproved plan reports a refusal: %v", plan)
		}
		if link, _ := plan["link"].(string); !strings.Contains(link, "/floor?item="+id) {
			t.Fatalf("plan %q answered link %q, want one naming %s on the Floor", keys[at], link, id)
		}
	}

	// The journal holds the drafts the answer named, in the call's order, with
	// one submission identity and the calling client's provenance.
	for at, key := range keys {
		item, err := f.store.Get(ids[key])
		if err != nil {
			t.Fatalf("read the draft of plan %q: %v", key, err)
		}
		if item.State != "draft" || item.Version != 1 {
			t.Fatalf("plan %q was stored as %s at version %d", key, item.State, item.Version)
		}
		ref := item.Submission
		if ref == nil || ref.ID != submissionID || ref.Title != "The feature" || ref.Position != at+1 || ref.Size != len(keys) {
			t.Fatalf("plan %q carries submission %+v, want %s at position %d of %d", key, ref, submissionID, at+1, len(keys))
		}
		if len(item.History) == 0 || item.History[0].Provenance == nil {
			t.Fatalf("plan %q carries no provenance: %+v", key, item.History)
		}
		if p := item.History[0].Provenance; p.ClientID != f.clientID || p.ProjectID != f.projectID ||
			p.Action != factoryCapabilityCreateDraft || p.RequestID != "feature-set" {
			t.Fatalf("plan %q was journalled under %+v", key, p)
		}
	}

	// A need written as a key is the id of the plan it names, and so is a
	// not-alongside edge; nothing is left holding a key.
	ui, err := f.store.Get(ids["ui"])
	if err != nil {
		t.Fatal(err)
	}
	if len(ui.Needs) != 1 || ui.Needs[0] != ids["api"] {
		t.Fatalf("plan ui needs %v, want [%s]", ui.Needs, ids["api"])
	}
	docs, err := f.store.Get(ids["docs"])
	if err != nil {
		t.Fatal(err)
	}
	if len(docs.NotAlongside) != 1 || docs.NotAlongside[0] != ids["ui"] {
		t.Fatalf("plan docs is not-alongside %v, want [%s]", docs.NotAlongside, ids["ui"])
	}
	if n := len(f.api.List()); n != len(keys) {
		t.Fatalf("the call wrote %d items, want %d", n, len(keys))
	}
}

// TestMCPFactorySubmitPlansAppliesDefaults: a plan's configuration is the
// call's defaults with the plan's own config laid over them field by field, so
// a plan that states only what it changes inherits the rest.
func TestMCPFactorySubmitPlansAppliesDefaults(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	args := f.submitArgs("feature-defaults",
		f.submittedPlan("inherits", nil),
		f.submittedPlan("overrides", map[string]any{"config": map[string]any{
			"targetBranch": "release", "maxRounds": 3,
		}}),
	)
	args["defaults"] = f.submitConfig()
	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(plans) != 2 {
		t.Fatalf("the submission answered %d plans, want 2", len(plans))
	}

	inherits, err := f.store.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if c := inherits.Draft.Config; c.RepoID != "repo-1" || c.TargetBranch != "main" || !c.Native || len(c.ImplementerRouting) == 0 {
		t.Fatalf("a plan that states no config inherited %+v, want the call's defaults", c)
	}

	overrides, err := f.store.Get(plans[1]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if c := overrides.Draft.Config; c.TargetBranch != "release" || c.MaxRounds != 3 {
		t.Fatalf("the plan's own config was not laid over the defaults: %+v", c)
	}
	if c := overrides.Draft.Config; c.RepoID != "repo-1" || !c.Native || len(c.ReviewerRouting) == 0 {
		t.Fatalf("a plan that states two fields lost the defaults it did not name: %+v", c)
	}
}

// TestMCPFactorySubmitPlansNeedsCreateDraftOnEveryRepository: createDraft is
// authorized on every repository the plans name before anything is written, so
// one plan in a repository the principal may not create in refuses the call
// whole — as a denial, naming nothing.
func TestMCPFactorySubmitPlansNeedsCreateDraftOnEveryRepository(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-2", URL: "https://example.invalid/other.git", Branch: "main",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	client, ok := f.fleet.ws.Client(f.clientID)
	if !ok {
		t.Fatal("the fixture client is missing")
	}
	client.AllowedRepos = []string{"repo-1", "repo-2"}
	if err := f.fleet.ws.PutClient(client); err != nil {
		t.Fatal(err)
	}
	second := f.submitConfig()
	second["repoId"] = "repo-2"
	plans := []map[string]any{
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}),
		f.submittedPlan("web", map[string]any{"config": second}),
	}

	// Both repositories are covered: the set is written across them.
	written := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-two-repos", plans...)))
	if len(written) != 2 {
		t.Fatalf("the submission answered %d plans, want 2", len(written))
	}
	web, err := f.store.Get(written[1]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if web.RepoID != "repo-2" {
		t.Fatalf("plan web was stored against %q, want repo-2", web.RepoID)
	}

	// A repository outside the client's allowlist refuses the whole call: the
	// plan in repo-1 before it is not written either.
	client.AllowedRepos = []string{"repo-1"}
	if err := f.fleet.ws.PutClient(client); err != nil {
		t.Fatal(err)
	}
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-two-repos-2", plans...)); code != factoryCodeNotFound {
		t.Fatalf("a submission naming a repository outside the allowlist = %q, want %q", code, factoryCodeNotFound)
	}
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("the refused submission wrote %d items, want none", n-2)
	}

	// A grant that does not carry createDraft refuses it too, and the failure
	// names neither a plan nor a repository.
	_, reader := testAddClient(t, f.srv, MCPClient{ID: "c2", Name: "reader", FactoryGrants: []MCPFactoryProjectGrant{
		{ProjectID: f.projectID, Read: true},
	}})
	reply, value := runFactoryTool(t, f.srv, reader, factoryToolSubmitPlans, f.submitArgs("feature-two-repos-3", plans...))
	if !reply.IsError {
		t.Fatalf("a client without createDraft submitted: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeNotFound {
		t.Fatalf("a denied submission = %q, want %q", code, factoryCodeNotFound)
	}
	if text := reply.Content[0].Text; strings.Contains(text, "repo-2") || strings.Contains(text, "repo-1") {
		t.Fatalf("a denied submission names a repository: %s", text)
	}
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("the denied submission wrote %d items, want none", n-2)
	}
}

// TestMCPFactorySubmitPlansRepeatIsIdempotent: the same call made twice names
// one submission and answers the drafts the first attempt wrote, so a client
// that lost the response does not make a second set.
func TestMCPFactorySubmitPlansRepeatIsIdempotent(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()
	args := f.submitArgs("feature-repeat",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
	)

	first := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)
	again := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)
	if again["submissionId"] != first["submissionId"] {
		t.Fatalf("a repeat named submission %v, want %v", again["submissionId"], first["submissionId"])
	}
	wrote, repeated := submittedPlans(t, first), submittedPlans(t, again)
	if len(wrote) != len(repeated) {
		t.Fatalf("the repeat answered %d plans, want %d", len(repeated), len(wrote))
	}
	for at := range wrote {
		if repeated[at]["itemId"] != wrote[at]["itemId"] {
			t.Fatalf("plan %v was written again as %v", wrote[at]["itemId"], repeated[at]["itemId"])
		}
		if repeated[at]["version"] != wrote[at]["version"] || repeated[at]["state"] != "draft" {
			t.Fatalf("the repeat answered %v, want the draft %v", repeated[at], wrote[at])
		}
	}
	if n := len(f.api.List()); n != 2 {
		t.Fatalf("the repeat left %d items, want the two the first call wrote", n)
	}
}

// TestMCPFactorySubmitPlansStartsItsBacklogEntries: a submitted plan that names
// a backlog entry starts it with the item the plan became, in the same call.
func TestMCPFactorySubmitPlansStartsItsBacklogEntries(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "submit-start-1", "Ship it"))
	entryID := backlogEntryID(t, added)
	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-start",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig(), "backlogEntryId": entryID}),
	)))
	item, err := f.store.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if item.BacklogEntryID != entryID {
		t.Fatalf("the draft carries entry %q, want %q", item.BacklogEntryID, entryID)
	}
	entry, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogStarted || entry.Started == nil || entry.Started.ItemID != item.ID {
		t.Fatalf("the entry is %q with start %+v, want it started by %s", entry.State, entry.Started, item.ID)
	}
}

// TestMCPFactorySubmitPlansRefusesTwoPlansOnOneEntry: one backlog entry becomes
// one plan, so a call whose plans both start it is refused before anything is
// written, naming the plan that repeats it — rather than writing the whole
// submission and failing the second start.
func TestMCPFactorySubmitPlansRefusesTwoPlansOnOneEntry(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	added := factoryToolOK(t, f.srv, f.token, factoryToolBacklogAdd, backlogAddBody(f.projectID, "submit-dup-1", "Ship it"))
	entryID := backlogEntryID(t, added)
	config := f.submitConfig()
	before := len(f.api.List())

	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("feature-dup",
		f.submittedPlan("api", map[string]any{"config": config, "backlogEntryId": entryID}),
		f.submittedPlan("ui", map[string]any{"config": config, "backlogEntryId": entryID}),
	))
	if !reply.IsError {
		t.Fatalf("two plans starting one entry were accepted: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
		t.Fatalf("the refusal answered %q, want %q: %v", code, factoryCodeInvalidInput, value)
	}
	if message, _ := value["message"].(string); !strings.Contains(message, `"ui"`) {
		t.Fatalf("the refusal does not name the plan that repeats the entry: %v", value)
	}
	// Nothing was written, and the entry is still open.
	if after := len(f.api.List()); after != before {
		t.Fatalf("a refused submission wrote %d items, want the %d it started with", after, before)
	}
	entry, err := f.fleet.backlogStore().Get(entryID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogOpen || entry.Started != nil {
		t.Fatalf("the entry is %q with start %+v, want it untouched and open", entry.State, entry.Started)
	}
}

// TestMCPFactorySubmitPlansApprovesInOrder: a submission that asks to approve is
// approved in the order its list gives, after every draft is written, so the
// items are queued in that order — and take their ranks in it — under the
// authority the call asserted and the request id derived from the call's own.
func TestMCPFactorySubmitPlansApprovesInOrder(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()
	args := f.submitArgs("feature-approve-order",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
		f.submittedPlan("docs", map[string]any{"config": config, "needs": []string{"key:ui"}}),
	)
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}

	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)
	if id, _ := result["submissionId"].(string); id == "" {
		t.Fatalf("the submission carries no id: %v", result)
	}
	keys := []string{"api", "ui", "docs"}
	plans := submittedPlans(t, result)
	if len(plans) != len(keys) {
		t.Fatalf("the submission answered %d plans, want %d", len(plans), len(keys))
	}
	ids := make([]string, len(keys))
	for at, plan := range plans {
		if plan["key"] != keys[at] {
			t.Fatalf("plan %d is %v, want %q", at, plan["key"], keys[at])
		}
		if plan["state"] != "approved" || plan["version"] != float64(2) {
			t.Fatalf("plan %q answered %v, want an approved item at version 2", keys[at], plan)
		}
		if _, refused := plan["refused"]; refused {
			t.Fatalf("an approved plan reports a refusal: %v", plan)
		}
		ids[at] = plan["itemId"].(string)
	}

	// Every item is queued, one approval each, and the ranks follow the list.
	previous := ""
	for at, key := range keys {
		item, err := f.store.Get(ids[at])
		if err != nil {
			t.Fatalf("read the item of plan %q: %v", key, err)
		}
		if item.State != "queued" || len(item.Approvals) != 1 || item.Version != 2 {
			t.Fatalf("plan %q was left as %s at version %d with %d approvals", key, item.State, item.Version, len(item.Approvals))
		}
		if item.Approvals[0].Plan != "implement "+key {
			t.Fatalf("plan %q queued %q, want its own draft", key, item.Approvals[0].Plan)
		}
		if item.Rank == "" || (previous != "" && !(previous < item.Rank)) {
			t.Fatalf("plan %q holds rank %q, which does not follow %q", key, item.Rank, previous)
		}
		previous = item.Rank
		last := item.History[len(item.History)-1]
		if last.Kind != "approve" || last.Provenance == nil {
			t.Fatalf("plan %q's approval entry is %+v", key, last)
		}
		want := FactoryProvenance{
			ClientID: f.clientID, ProjectID: f.projectID,
			Action:    factoryCapabilityApproveAndQueue,
			RequestID: "feature-approve-order:" + key + ":approve",
			Authority: factoryAuthorityUserDirected,
		}
		if *last.Provenance != want {
			t.Fatalf("plan %q's approval provenance = %+v, want %+v", key, *last.Provenance, want)
		}
	}
}

// TestMCPFactorySubmitPlansRefusesApprovalWithoutTheCapability: a client whose
// grant does not carry approveAndQueue is refused whole, and the plans it sent
// are not written at all — an approval it cannot give is not a set it may make.
func TestMCPFactorySubmitPlansRefusesApprovalWithoutTheCapability(t *testing.T) {
	grant := fullGrant()
	grant.ApproveAndQueue = false
	grant.ApprovalAuthority = factoryAuthorityNone
	f := newMCPFactoryToolFixture(t, grant)
	args := f.submitArgs("feature-approve-denied",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}))
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}

	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSubmitPlans, args)
	if !reply.IsError {
		t.Fatalf("a submission asking to approve was accepted: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeNotFound {
		t.Fatalf("an approval this grant cannot give = %q, want %q", code, factoryCodeNotFound)
	}
	if n := len(f.api.List()); n != 0 {
		t.Fatalf("the refused call wrote %d items, want none", n)
	}
}

// TestMCPFactorySubmitPlansRefusesAMismatchedAuthority: the authority a
// submission asks to approve under has to be the one stored for the client, in
// every repository its plans name, so a claim that differs is a denial before
// anything is written.
func TestMCPFactorySubmitPlansRefusesAMismatchedAuthority(t *testing.T) {
	for _, configured := range []string{factoryAuthorityUserDirected, factoryAuthorityStanding} {
		t.Run(configured, func(t *testing.T) {
			grant := fullGrant()
			grant.ApprovalAuthority = configured
			f := newMCPFactoryToolFixture(t, grant)
			claimed := factoryAuthorityStanding
			if configured == factoryAuthorityStanding {
				claimed = factoryAuthorityUserDirected
			}
			args := f.submitArgs("feature-approve-mismatch",
				f.submittedPlan("api", map[string]any{"config": f.submitConfig()}))
			args["approve"] = map[string]any{"authority": claimed}

			reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSubmitPlans, args)
			if !reply.IsError {
				t.Fatalf("a submission claiming %q against a %q grant was accepted: %v", claimed, configured, value)
			}
			if code, _ := value["code"].(string); code != factoryCodeDenied {
				t.Fatalf("a mismatched authority = %q, want %q", code, factoryCodeDenied)
			}
			if n := len(f.api.List()); n != 0 {
				t.Fatalf("the refused call wrote %d items, want none", n)
			}
		})
	}
}

// TestMCPFactorySubmitPlansStopsAtARefusedApprovalAndResumes: an approval that
// is refused part way through the list stops there — the drafts before it stay
// approved, the refused plan and the ones after it stay drafts, and a repeat of
// the same call approves the rest without approving anything twice.
//
// The draft whose approval is refused is one edited between two attempts: a
// call that itself states an unsettled plan is refused whole before it writes
// anything (factory manager design D2).
func TestMCPFactorySubmitPlansStopsAtARefusedApprovalAndResumes(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()
	args := f.submitArgs("feature-approve-stop",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config}),
		f.submittedPlan("docs", map[string]any{"config": config}),
	)

	// The first call writes the drafts. A draft that stops acknowledging CI
	// between two attempts is then one the approval refuses, so the approving
	// call stops at that plan and leaves it a draft.
	written := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(written) != 3 {
		t.Fatalf("the first call answered %d plans, want 3", len(written))
	}
	uiID := written[1]["itemId"].(string)
	ui, err := f.store.Get(uiID)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := f.store.Update(ui.ID, "unack-ui", ui.Version, json.RawMessage(`{"rewrite":true}`), func(dst *FactoryItem) error {
		dst.Draft.Config.ExpectedChecks = nil
		dst.Draft.Config.NoRequiredCIAcknowledged = false
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("remove the acknowledgement: %v", err)
	}

	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}
	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(plans) != 3 {
		t.Fatalf("the submission answered %d plans, want 3", len(plans))
	}
	if plans[0]["state"] != "approved" {
		t.Fatalf("the plan before the refusal is %v, want approved", plans[0])
	}
	if plans[1]["state"] != "draft" || !strings.Contains(plans[1]["refused"].(string), factoryChecksRefusalText) {
		t.Fatalf("the refused plan answered %v, want a draft naming its refusal", plans[1])
	}
	if plans[2]["state"] != "draft" {
		t.Fatalf("the plan after the refusal is %v, want the draft it was written as", plans[2])
	}
	refusedID, docsID := plans[1]["itemId"].(string), plans[2]["itemId"].(string)
	item, err := f.store.Get(refusedID)
	if err != nil {
		t.Fatal(err)
	}
	if item.State != "draft" || len(item.Approvals) != 0 || item.Version != edited.Version {
		t.Fatalf("a refused approval left %s at version %d with %d approvals", item.State, item.Version, len(item.Approvals))
	}
	if after, err := f.store.Get(docsID); err != nil || after.State != "draft" {
		t.Fatalf("the plan after the refusal is %v, %v; want a draft", after.State, err)
	}

	// The draft is fixed the way a person would fix it, and the same call made
	// again approves the rest: the plan already approved is skipped.
	factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(refusedID, "fix-ui", item.Version, "Add ui"))
	resumed := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	for at, plan := range resumed {
		if plan["state"] != "approved" {
			t.Fatalf("the repeat left plan %d as %v, want it approved", at, plan)
		}
		if _, refused := plan["refused"]; refused {
			t.Fatalf("the repeat reports a refusal on plan %d: %v", at, plan)
		}
	}
	first, err := f.store.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.store.Get(refusedID)
	if err != nil {
		t.Fatal(err)
	}
	third, err := f.store.Get(docsID)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Approvals) != 1 {
		t.Fatalf("the repeat approved the first plan %d times, want one", len(first.Approvals))
	}
	if second.State != "queued" || third.State != "queued" {
		t.Fatalf("the repeat left the refused plan %s and the last %s, want both queued", second.State, third.State)
	}
	if !(first.Rank < second.Rank && second.Rank < third.Rank) {
		t.Fatalf("the ranks %q, %q, %q do not follow the list", first.Rank, second.Rank, third.Rank)
	}
	if n := len(f.api.List()); n != 3 {
		t.Fatalf("the call wrote %d items in total, want the three plans once", n)
	}
}

// TestFactorySubmitPlansApprovalRefusesUnsettledChecksBeforeWriting pins
// module D2: a submission that asks to approve is refused whole when one plan's
// resolved configuration leaves the approval unsettled, naming that plan's key
// and both fields, and nothing is written.
func TestFactorySubmitPlansApprovalRefusesUnsettledChecksBeforeWriting(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	unsettled := f.submitConfig()
	delete(unsettled, "noRequiredCiAcknowledged")
	args := f.submitArgs("feature-approve-unsettled",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}),
		f.submittedPlan("ui", map[string]any{"config": unsettled}),
	)
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}
	before := f.journalBytes(t)

	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSubmitPlans, args)
	if !reply.IsError {
		t.Fatalf("a submission approving an unsettled plan succeeded: %v", value)
	}
	if value["code"] != factoryCodeUnsupported {
		t.Fatalf("the refusal code = %v, want %q", value["code"], factoryCodeUnsupported)
	}
	message, _ := value["message"].(string)
	for _, want := range []string{`"ui"`, "expectedChecks", "noRequiredCIAcknowledged"} {
		if !strings.Contains(message, want) {
			t.Fatalf("the refusal %q does not name %s", message, want)
		}
	}
	if after := f.journalBytes(t); string(before) != string(after) {
		t.Fatalf("a refused submission appended to the journal:\nbefore %s\nafter  %s", before, after)
	}
	if n := len(f.api.List()); n != 0 {
		t.Fatalf("a refused submission wrote %d items, want none", n)
	}
}

// TestFactorySubmitPlansApprovalWithExpectedChecksQueues pins the other half
// of module D2: an expected check in the plan's configuration settles the
// approval, and the call approves and queues the plan.
func TestFactorySubmitPlansApprovalWithExpectedChecksQueues(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	checked := f.submitConfig()
	delete(checked, "noRequiredCiAcknowledged")
	checked["expectedChecks"] = []any{map[string]any{"kind": "commit_status", "name": "gate"}}
	args := f.submitArgs("feature-approve-checked",
		f.submittedPlan("api", map[string]any{"config": checked}),
	)
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}

	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(plans) != 1 || plans[0]["state"] != "approved" {
		t.Fatalf("the submission answered %v, want one approved plan", plans)
	}
	stored, err := f.store.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "queued" || len(stored.Approvals) != 1 {
		t.Fatalf("the item is %s with %d approvals, want queued with one", stored.State, len(stored.Approvals))
	}
}

// TestFactoryDryRunSubmitApprovalAnswersTheRefusal pins module D2's dry run
// half: a dry run that asks to approve answers the same refusal on the plan
// whose resolved configuration leaves the approval unsettled, and writes
// nothing.
func TestFactoryDryRunSubmitApprovalAnswersTheRefusal(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	unsettled := f.submitConfig()
	delete(unsettled, "noRequiredCiAcknowledged")
	args := f.submitArgs("feature-approve-dry",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}),
		f.submittedPlan("ui", map[string]any{"config": unsettled}),
	)
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}
	args["dryRun"] = true
	before := f.journalBytes(t)

	items := dryRunItems(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(items) != 2 {
		t.Fatalf("the dry run answered %d plans, want 2", len(items))
	}
	if _, refused := items["api"]["refusal"]; refused {
		t.Fatalf("plan api was refused: %v", items["api"])
	}
	refusal, ok := items["ui"]["refusal"].(map[string]any)
	if !ok {
		t.Fatalf("plan ui was not refused: %v", items["ui"])
	}
	if refusal["code"] != factoryCodeUnsupported {
		t.Fatalf("the refusal code = %v, want %q", refusal["code"], factoryCodeUnsupported)
	}
	reason, _ := refusal["reason"].(string)
	if !strings.Contains(reason, factoryChecksRefusalText) {
		t.Fatalf("the refusal reason %q does not carry the one wording", reason)
	}
	if after := f.journalBytes(t); string(before) != string(after) {
		t.Fatal("a dry run of an approving submission appended to the journal")
	}
	if n := len(f.api.List()); n != 0 {
		t.Fatalf("a dry run wrote %d items, want none", n)
	}
}

// builtinSubmitArgs is a factory_submit_plans argument object for the built-in
// fixture: the plan configuration names no project root, which the tool refuses
// from any caller.
func builtinSubmitArgs(fx *marshalUserDirectionFixture, requestID, authority string, keys ...string) map[string]any {
	plans := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		plans = append(plans, map[string]any{
			"key": key, "title": "Add " + key,
			"plan": "implement " + key, "spec": "the specification for " + key,
			"config": map[string]any{
				"repoId":                   "repo-1",
				"targetBranch":             "main",
				"native":                   true,
				"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
				"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
				"noRequiredCiAcknowledged": true,
			},
		})
	}
	args := map[string]any{"projectId": fx.projectID, "requestId": requestID, "title": "The feature", "plans": plans}
	if authority != "" {
		args["approve"] = map[string]any{"authority": authority}
	}
	return args
}

// enrollBuiltin makes the fixture's session a live enrollment on this bridge,
// the way the control plane's trusted session association does. The built-in
// submit path resolves its verified binding from that record, never from a tool
// argument, so a submission from a session without one has no authority at all.
func enrollBuiltin(t *testing.T, fx *marshalUserDirectionFixture) {
	t.Helper()
	fx.srv.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	fx.binding.Generation = marshalGeneration(testMarshalPID, testMarshalStarted)
	now := time.Now().UTC()
	fx.srv.marshalEnroll.put(marshalEnrollmentClientID(fx.binding), fx.binding, now.Add(time.Hour), now)
}

// TestMCPFactorySubmitPlansBuiltinApprovesOnlyUnderStanding: a built-in session
// approves a submission under the standing authority its project configured, and
// a user-directed one is refused — that authority needs a receipt minted for one
// operation, which stays factory_approve_and_queue's.
func TestMCPFactorySubmitPlansBuiltinApprovesOnlyUnderStanding(t *testing.T) {
	standing := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityStanding))
	enrollBuiltin(t, standing)
	reply, value := standing.callBuiltin(t, "", factoryToolSubmitPlans,
		builtinSubmitArgs(standing, "feature-standing", factoryAuthorityStanding, "api", "ui"))
	if reply.IsError {
		t.Fatalf("a standing built-in submission was refused: %v", value)
	}
	plans := submittedPlans(t, value)
	if len(plans) != 2 {
		t.Fatalf("the submission answered %d plans, want 2", len(plans))
	}
	previous := ""
	for at, plan := range plans {
		if plan["state"] != "approved" || plan["version"] != float64(2) {
			t.Fatalf("plan %d answered %v, want an approved item at version 2", at, plan)
		}
		item, err := standing.store.Get(plan["itemId"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if item.State != "queued" {
			t.Fatalf("plan %d is %s, want it queued", at, item.State)
		}
		if previous != "" && !(previous < item.Rank) {
			t.Fatalf("plan %d holds rank %q, which does not follow %q", at, item.Rank, previous)
		}
		previous = item.Rank
		last := item.History[len(item.History)-1]
		if last.Kind != "approve" || last.Provenance == nil {
			t.Fatalf("plan %d's approval entry is %+v", at, last)
		}
		key := plans[at]["key"].(string)
		provenance := *last.Provenance
		if provenance.SessionID != standing.binding.SessionID || provenance.InstanceID != standing.binding.InstanceID ||
			provenance.ClientID != "" || provenance.Action != factoryCapabilityApproveAndQueue ||
			provenance.RequestID != "feature-standing:"+key+":approve" ||
			provenance.Authority != factoryAuthorityStanding ||
			provenance.AuthorityOrigin != factoryAuthorityOriginStanding {
			t.Fatalf("plan %d's approval provenance = %+v", at, provenance)
		}
	}
	if n := standing.srv.factoryAuth.pendingUserDirections(); n != 0 {
		t.Fatalf("a standing approval minted %d receipts, want none", n)
	}

	// A user-directed session cannot approve a set: one confirmation covers one
	// operation, so the call is refused and writes nothing.
	directed := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityUserDirected))
	reply, value = directed.callBuiltin(t, "", factoryToolSubmitPlans,
		builtinSubmitArgs(directed, "feature-directed", factoryAuthorityUserDirected, "api"))
	refused(t, reply, value)
	if n := len(directed.api.List()); n != 0 {
		t.Fatalf("the refused call wrote %d items, want none", n)
	}
	if n := directed.srv.factoryAuth.pendingUserDirections(); n != 0 {
		t.Fatalf("the refused call minted %d receipts, want none", n)
	}
}

// queuedItem creates one draft through the tool and approves it, so the item is
// in the queue at the rank approval gave it.
func (f *mcpFactoryToolFixture) queuedItem(t *testing.T, requestID string) (string, uint64) {
	t.Helper()
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal(requestID))
	id, _ := created["itemId"].(string)
	if id == "" {
		t.Fatalf("factory_create_draft answered %v", created)
	}
	approved := factoryToolOK(t, f.srv, f.token, factoryToolApproveAndQueue,
		f.approve(id, requestID+"-approve", 1, factoryAuthorityUserDirected))
	version, _ := approved["version"].(float64)
	return id, uint64(version)
}

// seedLiveWorker gives an item a worker that is not parked, so it holds a lane:
// the fixture's controller never ticks, and nothing else would.
func (f *mcpFactoryToolFixture) seedLiveWorker(t *testing.T, itemID string) {
	t.Helper()
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Update(itemID, "seed-live-worker-"+itemID, item.Version,
		json.RawMessage(`{"seed":"live-worker"}`), func(dst *FactoryItem) error {
			dst.State = "implementing"
			dst.Workers = []FactoryWorker{{AgentID: "agent-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer"}}
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatalf("seed a live worker on %s: %v", itemID, err)
	}
}

// queueItems reads factory_queue's entries in the order the queue runs in.
func queueItems(t *testing.T, value map[string]any) []map[string]any {
	t.Helper()
	raw, ok := value["items"].([]any)
	if !ok {
		t.Fatalf("factory_queue returned no items: %v", value)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, entry := range raw {
		item, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("a queue entry is not an object: %v", entry)
		}
		items = append(items, item)
	}
	return items
}

// queueToolIDs names the items factory_queue listed, in the order it listed
// them.
func queueToolIDs(t *testing.T, value map[string]any) []string {
	t.Helper()
	ids := []string{}
	for _, item := range queueItems(t, value) {
		id, _ := item["itemId"].(string)
		if id == "" {
			t.Fatalf("a queue entry carries no itemId: %v", item)
		}
		ids = append(ids, id)
	}
	return ids
}

// queueEntry reads one item's queue entry back by its id.
func queueEntry(t *testing.T, value map[string]any, itemID string) map[string]any {
	t.Helper()
	for _, item := range queueItems(t, value) {
		if item["itemId"] == itemID {
			return item
		}
	}
	t.Fatalf("factory_queue does not list %s: %v", itemID, value)
	return nil
}

// queueOn reads one entry's "on" list.
func queueOn(t *testing.T, entry map[string]any) []string {
	t.Helper()
	raw, ok := entry["on"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		out = append(out, id.(string))
	}
	return out
}

// readQueue reads the project's queue through the tool.
func (f *mcpFactoryToolFixture) readQueue(t *testing.T) map[string]any {
	t.Helper()
	return factoryToolOK(t, f.srv, f.token, factoryToolQueue, map[string]any{"projectId": f.projectID})
}

// TestMCPFactoryQueueShowsWhyItemsWait proves factory_queue answers plan 1's
// queue for this project: the lanes the host runs, the lane an item holds, the
// rank, the reason each waiting item waits — with the items that reason names —
// the needs it was approved against with their states, and the submission it
// came from.
func TestMCPFactoryQueueShowsWhyItemsWait(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()
	args := f.submitArgs("queue-waits",
		f.submittedPlan("api", map[string]any{"config": config}),
		f.submittedPlan("ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
		f.submittedPlan("docs", map[string]any{"config": config, "notAlongside": []string{"key:api"}}),
		f.submittedPlan("cli", map[string]any{"config": config}),
	)
	args["approve"] = map[string]any{"authority": factoryAuthorityUserDirected}
	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)
	plans := submittedPlans(t, result)
	keys := []string{"api", "ui", "docs", "cli"}
	ids := map[string]string{}
	for at, plan := range plans {
		ids[keys[at]] = plan["itemId"].(string)
	}
	submissionID, _ := result["submissionId"].(string)
	if submissionID == "" {
		t.Fatalf("the submission carries no id: %v", result)
	}

	// api holds the host's one lane, which is what the other items wait on.
	f.seedLiveWorker(t, ids["api"])

	// A draft is not work the controller owns, so the queue never lists it.
	draft := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("queue-draft"))
	draftID := draft["itemId"].(string)

	queue := f.readQueue(t)
	if lanes, _ := queue["lanes"].(float64); int(lanes) != 1 {
		t.Fatalf("the queue runs %v lanes, want the host's one", queue["lanes"])
	}
	if held, _ := queue["held"].(float64); int(held) != 1 {
		t.Fatalf("the queue reports %v lanes held, want the one api holds", queue["held"])
	}
	if total, _ := queue["total"].(float64); int(total) != 4 {
		t.Fatalf("the queue holds %v items, want the four approved plans: %v", queue["total"], queue)
	}
	if _, ok := queue["truncated"]; ok {
		t.Fatalf("an untruncated queue reported truncation: %v", queue)
	}

	// The queue runs in the order the approval gave the plans their ranks.
	want := []string{ids["api"], ids["ui"], ids["docs"], ids["cli"]}
	if got := queueToolIDs(t, queue); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the queue runs %v, want the approval order %v", got, want)
	}
	if got := queueToolIDs(t, queue); strings.Contains(strings.Join(got, ","), draftID) {
		t.Fatalf("the queue lists the draft %s: %v", draftID, got)
	}

	previous := ""
	for at, key := range keys {
		entry := queueEntry(t, queue, ids[key])
		rank, _ := entry["rank"].(string)
		if rank == "" {
			t.Fatalf("%q holds no rank: %v", key, entry)
		}
		if previous != "" && !(previous < rank) {
			t.Fatalf("%q holds rank %q, which does not follow %q", key, rank, previous)
		}
		previous = rank
		submission, _ := entry["submission"].(map[string]any)
		if submission["id"] != submissionID {
			t.Fatalf("%q carries submission %v, want %s", key, submission, submissionID)
		}
		if position, _ := submission["position"].(float64); int(position) != at+1 {
			t.Fatalf("%q sits at position %v of its submission, want %d", key, submission["position"], at+1)
		}
		if size, _ := submission["size"].(float64); int(size) != len(keys) {
			t.Fatalf("%q is one of %v plans, want %d", key, submission["size"], len(keys))
		}
	}

	// api holds the lane and waits for nothing.
	api := queueEntry(t, queue, ids["api"])
	if held, _ := api["lane"].(bool); !held {
		t.Fatalf("the item holding a worker reports no lane: %v", api)
	}
	if waiting, ok := api["waiting"]; ok {
		t.Fatalf("the item holding the lane waits for %v: %v", waiting, api)
	}

	// ui waits on the need it was approved against, and the need's state is
	// the one the item it names gives it.
	ui := queueEntry(t, queue, ids["ui"])
	if ui["waiting"] != "need" {
		t.Fatalf("ui waits for %v, want its need on api: %v", ui["waiting"], ui)
	}
	if on := queueOn(t, ui); len(on) != 1 || on[0] != ids["api"] {
		t.Fatalf("ui's need names %v, want [%s]", on, ids["api"])
	}
	states := edgeNeedStates(t, ui)
	if len(states) != 1 || states[ids["api"]] != "waiting" {
		t.Fatalf("ui's needs read %v, want %s waiting", states, ids["api"])
	}

	// docs is not alongside api, which holds the lane it may not share.
	docs := queueEntry(t, queue, ids["docs"])
	if docs["waiting"] != "not_alongside" {
		t.Fatalf("docs waits for %v, want its not-alongside edge on api: %v", docs["waiting"], docs)
	}
	if on := queueOn(t, docs); len(on) != 1 || on[0] != ids["api"] {
		t.Fatalf("docs' not-alongside wait names %v, want [%s]", on, ids["api"])
	}

	// cli needs nothing and is not alongside anything: the one lane api holds
	// is the whole of what it waits for.
	cli := queueEntry(t, queue, ids["cli"])
	if cli["waiting"] != "lane" {
		t.Fatalf("cli waits for %v, want the lane api holds: %v", cli["waiting"], cli)
	}
	if on := queueOn(t, cli); len(on) != 0 {
		t.Fatalf("a lane wait names %v, want nothing", on)
	}

	// factory_get and factory_list carry the same rank and submission, so a
	// client can navigate from either to the queue's order.
	got := factoryToolOK(t, f.srv, f.token, factoryToolGet, map[string]any{"projectId": f.projectID, "itemId": ids["ui"]})
	if got["rank"] != ui["rank"] {
		t.Fatalf("factory_get reports rank %v, want the queue's %v", got["rank"], ui["rank"])
	}
	if submission, _ := got["submission"].(map[string]any); submission["id"] != submissionID {
		t.Fatalf("factory_get reports submission %v, want %s", got["submission"], submissionID)
	}
	list := factoryToolOK(t, f.srv, f.token, factoryToolList, map[string]any{"projectId": f.projectID})
	listed := ""
	for _, entry := range list["items"].([]any) {
		item := entry.(map[string]any)
		if item["itemId"] == ids["ui"] {
			listed = item["rank"].(string)
			if submission, _ := item["submission"].(map[string]any); submission["id"] != submissionID {
				t.Fatalf("factory_list reports submission %v, want %s", item["submission"], submissionID)
			}
		}
	}
	if listed != ui["rank"] {
		t.Fatalf("factory_list reports rank %q, want the queue's %v", listed, ui["rank"])
	}
}

// TestMCPFactoryRankMovesAnItem proves factory_rank moves one item of the
// project's queue beside the neighbour it names, to the bottom when it names
// none, and that the move is what the queue then reads.
func TestMCPFactoryRankMovesAnItem(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	first, firstVersion := f.queuedItem(t, "rank-first")
	second, _ := f.queuedItem(t, "rank-second")
	third, thirdVersion := f.queuedItem(t, "rank-third")
	if got := queueToolIDs(t, f.readQueue(t)); strings.Join(got, ",") != strings.Join([]string{first, second, third}, ",") {
		t.Fatalf("the queue runs %v, want the approval order", got)
	}

	// third goes before first, which is the top of the queue.
	moved := factoryToolOK(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": third, "requestId": "rank-third-before-first",
		"expectedVersion": thirdVersion, "before": first,
	})
	rank, _ := moved["rank"].(string)
	if rank == "" {
		t.Fatalf("the move answered no rank: %v", moved)
	}
	if version, _ := moved["version"].(float64); uint64(version) != thirdVersion+1 {
		t.Fatalf("the move answered version %v, want %d", moved["version"], thirdVersion+1)
	}
	stored, err := f.store.Get(third)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Rank != rank || stored.Version != thirdVersion+1 {
		t.Fatalf("the journal holds rank %q at version %d, want %q at %d", stored.Rank, stored.Version, rank, thirdVersion+1)
	}
	if got := queueToolIDs(t, f.readQueue(t)); strings.Join(got, ",") != strings.Join([]string{third, first, second}, ",") {
		t.Fatalf("the queue runs %v, want third, first, second", got)
	}

	// first goes after second, which is the bottom of the queue now.
	moved = factoryToolOK(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": first, "requestId": "rank-first-after-second",
		"expectedVersion": firstVersion, "after": second,
	})
	if got := queueToolIDs(t, f.readQueue(t)); strings.Join(got, ",") != strings.Join([]string{third, second, first}, ",") {
		t.Fatalf("the queue runs %v, want third, second, first", got)
	}

	// Naming neither neighbour puts the item at the bottom of the queue.
	lastVersion := uint64(moved["version"].(float64))
	moved = factoryToolOK(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": third, "requestId": "rank-third-bottom",
		"expectedVersion": lastVersion,
	})
	if got := queueToolIDs(t, f.readQueue(t)); strings.Join(got, ",") != strings.Join([]string{second, first, third}, ",") {
		t.Fatalf("the queue runs %v, want the moved item at the bottom", got)
	}
	if rank, _ := moved["rank"].(string); rank == "" {
		t.Fatalf("a move to the bottom answered no rank: %v", moved)
	}

	// A move of a version the item never had is a conflict, not a move.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": third, "requestId": "rank-stale",
		"expectedVersion": 1, "before": second,
	}); code != factoryCodeConflict {
		t.Fatalf("a stale move = %q, want %q", code, factoryCodeConflict)
	}
}

// TestMCPFactoryRankRefusesAnotherProject: a neighbour of another project is
// not found, and another project's item cannot be moved through this project at
// all — the project a client holds is the whole of its queue.
func TestMCPFactoryRankRefusesAnotherProject(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	otherRoot := t.TempDir()
	if err := f.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	foreign, err := f.store.Create(FactoryCreate{
		RequestID: "rank-other-project", Title: "other project work", Plan: "plan", Spec: "spec",
		Config: FactoryConfig{RepoID: "repo-1", ProjectRoot: otherRoot, TargetBranch: "main", Native: true},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	mine, version := f.queuedItem(t, "rank-mine")
	before, err := f.store.Get(mine)
	if err != nil {
		t.Fatal(err)
	}

	// A neighbour in another project is refused, and nothing is written.
	for _, args := range []map[string]any{
		{"projectId": f.projectID, "itemId": mine, "requestId": "rank-foreign-before",
			"expectedVersion": version, "before": foreign.ID},
		{"projectId": f.projectID, "itemId": mine, "requestId": "rank-foreign-after",
			"expectedVersion": version, "after": foreign.ID},
	} {
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRank, args); code != factoryCodeNotFound {
			t.Fatalf("a rank beside another project's item = %q, want %q", code, factoryCodeNotFound)
		}
	}
	after, err := f.store.Get(mine)
	if err != nil {
		t.Fatal(err)
	}
	if after.Rank != before.Rank || after.Version != before.Version {
		t.Fatalf("a refused move changed the item: rank %q (was %q) at version %d (was %d)",
			after.Rank, before.Rank, after.Version, before.Version)
	}

	// Another project's item cannot be ranked through this project.
	if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRank, map[string]any{
		"projectId": f.projectID, "itemId": foreign.ID, "requestId": "rank-foreign-item",
		"expectedVersion": foreign.Version,
	}); code != factoryCodeNotFound {
		t.Fatalf("moving another project's item = %q, want %q", code, factoryCodeNotFound)
	}
	untouched, err := f.store.Get(foreign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Rank != "" || untouched.Version != foreign.Version {
		t.Fatalf("a refused move wrote to another project's item: rank %q at version %d", untouched.Rank, untouched.Version)
	}
}

// TestMCPFactorySetEdgesRefusesANeedOnAStartedItem: a started item's needs no
// longer move, and the refusal answers the command's own reason as invalid
// input. Its not-alongside edges may still move, and nothing is written by the
// refusal.
func TestMCPFactorySetEdgesRefusesANeedOnAStartedItem(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	started := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("edges-started"))
	startedID := started["itemId"].(string)
	needed := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("edges-needed"))
	neededID := needed["itemId"].(string)

	// The item has started: it carries an effect, so the base its needs decided
	// is running work.
	item, err := f.store.Get(startedID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Update(startedID, "seed-started-"+startedID, item.Version,
		json.RawMessage(`{"seed":"started"}`), func(dst *FactoryItem) error {
			dst.State = "implementing"
			dst.Effects = []FactoryEffect{{ID: "op-" + dst.ID, Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
			return nil
		}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	seeded, err := f.store.Get(startedID)
	if err != nil {
		t.Fatal(err)
	}

	reply, value := runFactoryTool(t, f.srv, f.token, factoryToolSetEdges, map[string]any{
		"projectId": f.projectID, "itemId": startedID, "requestId": "edges-started-needs",
		"expectedVersion": seeded.Version, "needs": []string{neededID},
	})
	if !reply.IsError {
		t.Fatalf("a started item's needs were changed: %v", value)
	}
	if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
		t.Fatalf("a refused need change = %q, want %q", code, factoryCodeInvalidInput)
	}
	message, _ := value["message"].(string)
	if !strings.Contains(message, "has started") {
		t.Fatalf("a refused need change answered %q, want the command's reason", message)
	}
	refused, err := f.store.Get(startedID)
	if err != nil {
		t.Fatal(err)
	}
	if len(refused.Needs) != 0 || refused.Version != seeded.Version {
		t.Fatalf("the refused edge set was written anyway: needs %v at version %d", refused.Needs, refused.Version)
	}

	// Not-alongside says only which items never share a lane, so it moves on a
	// started item — the refusal above is about the needs, not the edges.
	moved := factoryToolOK(t, f.srv, f.token, factoryToolSetEdges, map[string]any{
		"projectId": f.projectID, "itemId": startedID, "requestId": "edges-started-alongside",
		"expectedVersion": seeded.Version, "notAlongside": []string{neededID},
	})
	if version, _ := moved["version"].(float64); uint64(version) != seeded.Version+1 {
		t.Fatalf("the not-alongside move answered version %v, want %d", moved["version"], seeded.Version+1)
	}
	stored, err := f.store.Get(startedID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Needs) != 0 || len(stored.NotAlongside) != 1 || stored.NotAlongside[0] != neededID {
		t.Fatalf("the moved edges are needs %v and notAlongside %v, want the one not-alongside edge", stored.Needs, stored.NotAlongside)
	}
	if notAlongside, _ := moved["notAlongside"].([]any); len(notAlongside) != 1 || notAlongside[0] != neededID {
		t.Fatalf("the move answered notAlongside %v, want [%s]", moved["notAlongside"], neededID)
	}
}

// TestMCPFactoryQueueToolsNeedTheirCapabilities: the queue is a read and the
// two edits are drafts', and neither answers an item to a client whose grant
// does not carry the capability the tool names.
func TestMCPFactoryQueueToolsNeedTheirCapabilities(t *testing.T) {
	t.Run("read only", func(t *testing.T) {
		f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{Read: true})
		if queue := f.readQueue(t); len(queueItems(t, queue)) != 0 {
			t.Fatalf("an empty project listed %v", queue)
		}
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolRank, map[string]any{
			"projectId": f.projectID, "itemId": "an-item", "requestId": "rank-denied", "expectedVersion": 1,
		}); code != factoryCodeNotFound {
			t.Fatalf("factory_rank without editDraft = %q, want %q", code, factoryCodeNotFound)
		}
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolSetEdges, map[string]any{
			"projectId": f.projectID, "itemId": "an-item", "requestId": "edges-denied", "expectedVersion": 1,
		}); code != factoryCodeNotFound {
			t.Fatalf("factory_set_edges without editDraft = %q, want %q", code, factoryCodeNotFound)
		}
	})

	t.Run("editDraft only", func(t *testing.T) {
		f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{EditDraft: true})
		// The item is written straight to the journal: this grant may not
		// create one, and what is under test is which tool answers.
		item, err := f.store.Create(f.handoff("queue-capability-item"), time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolQueue,
			map[string]any{"projectId": f.projectID}); code != factoryCodeNotFound {
			t.Fatalf("factory_queue without read = %q, want %q", code, factoryCodeNotFound)
		}
		moved := factoryToolOK(t, f.srv, f.token, factoryToolRank, map[string]any{
			"projectId": f.projectID, "itemId": item.ID, "requestId": "rank-edit-only",
			"expectedVersion": item.Version,
		})
		if rank, _ := moved["rank"].(string); rank == "" {
			t.Fatalf("a move under editDraft answered no rank: %v", moved)
		}
	})

	t.Run("no capability", func(t *testing.T) {
		f := newMCPFactoryToolFixture(t, MCPFactoryProjectGrant{})
		item, err := f.store.Create(f.handoff("queue-ungranted-item"), time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []struct {
			tool string
			args map[string]any
		}{
			{factoryToolQueue, map[string]any{"projectId": f.projectID}},
			{factoryToolRank, map[string]any{"projectId": f.projectID, "itemId": item.ID,
				"requestId": "rank-ungranted", "expectedVersion": item.Version}},
			{factoryToolSetEdges, map[string]any{"projectId": f.projectID, "itemId": item.ID,
				"requestId": "edges-ungranted", "expectedVersion": item.Version}},
		} {
			if code := factoryToolErrorCode(t, f.srv, f.token, call.tool, call.args); code != factoryCodeNotFound {
				t.Fatalf("%s without a grant = %q, want %q", call.tool, code, factoryCodeNotFound)
			}
		}
		untouched, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if untouched.Rank != "" || untouched.Version != item.Version {
			t.Fatalf("a denied call wrote to the item: rank %q at version %d", untouched.Rank, untouched.Version)
		}
	})
}

// accept builds a factory_accept argument object: the stop the call answers,
// the person's reason, and the authority it claims.
func (f *mcpFactoryToolFixture) accept(itemID, requestID string, expectedVersion uint64, decisionID, authority string) map[string]any {
	return map[string]any{
		"projectId": f.projectID, "itemId": itemID, "requestId": requestID,
		"expectedVersion": expectedVersion, "decisionId": decisionID,
		"reason": "the narrowing is cosmetic; ship the known finding", "authority": authority,
	}
}

// TestMCPFactoryAccept proves accepting known findings is the approval
// authority's act, and that an acceptance records the same provenance an
// approval does (design C4, task 4): a client whose grant may approve accepts
// and the round carries its attribution, while a client holding answerQuestion
// alone is refused and nothing is journalled.
func TestMCPFactoryAccept(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	const reason = "the narrowing is cosmetic; ship the known finding"
	stopped := func(requestID string) (string, FactoryItem) {
		t.Helper()
		created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal(requestID))
		itemID, _ := created["itemId"].(string)
		if itemID == "" {
			t.Fatalf("create_draft returned no item id: %v", created)
		}
		current, err := f.store.Get(itemID)
		if err != nil {
			t.Fatal(err)
		}
		return itemID, factoryAcceptanceStop(t, f.store, current, f.root)
	}

	itemID, item := stopped("create-accept-1")
	factoryToolOK(t, f.srv, f.token, factoryToolAccept,
		f.accept(itemID, "accept-1", item.Version, "decision-1", factoryAuthorityUserDirected))

	accepted, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Decision != nil {
		t.Fatalf("the decision survived the acceptance: %+v", *accepted.Decision)
	}
	acceptance := accepted.Rounds[len(accepted.Rounds)-1].Acceptance
	if acceptance == nil {
		t.Fatalf("the acceptance was not recorded on the round: %+v", accepted.Rounds)
	}
	if acceptance.Reason != reason {
		t.Fatalf("the acceptance recorded %q, want the person's reason", acceptance.Reason)
	}
	want := FactoryProvenance{
		ClientID: f.clientID, ProjectID: f.projectID,
		Action: factoryCapabilityApproveAndQueue, RequestID: "accept-1",
		Authority: factoryAuthorityUserDirected, DecisionID: "decision-1",
	}
	if acceptance.Provenance == nil || *acceptance.Provenance != want {
		t.Fatalf("provenance = %+v, want %+v", acceptance.Provenance, want)
	}
	attributed := false
	for _, ev := range accepted.History {
		if ev.Kind == "accept" && ev.Provenance != nil && *ev.Provenance == want {
			attributed = true
		}
	}
	if !attributed {
		t.Fatalf("the acceptance's own entry carries no provenance: %+v", accepted.History)
	}

	// Answering a question and accepting known findings are different acts: a
	// client granted only the answer capability cannot accept.
	_, answerToken := testAddClient(t, f.srv, MCPClient{
		ID: "c2", Name: "answerer",
		FactoryGrants: []MCPFactoryProjectGrant{{
			ProjectID: f.projectID, Read: true, AnswerQuestion: true,
			ApprovalAuthority: factoryAuthorityNone,
		}},
	})
	otherID, other := stopped("create-accept-2")
	// A client that lacks the capability is answered exactly as one that cannot
	// see the item: a denial may not be used to learn which items exist, so the
	// refusal is not_found rather than denied.
	if code := factoryToolErrorCode(t, f.srv, answerToken, factoryToolAccept,
		f.accept(otherID, "accept-2", other.Version, "decision-1", factoryAuthorityUserDirected)); code != factoryCodeNotFound {
		t.Fatalf("an answer-only client's acceptance was refused as %q, want %q", code, factoryCodeNotFound)
	}
	refused, err := f.store.Get(otherID)
	if err != nil {
		t.Fatal(err)
	}
	if refused.Decision == nil || refused.Decision.ID != "decision-1" {
		t.Fatalf("a refused acceptance resolved the decision: %+v", refused.Decision)
	}
	for _, r := range refused.Rounds {
		if r.Acceptance != nil {
			t.Fatalf("a refused acceptance was journalled: %+v", r.Acceptance)
		}
	}
}

// TestMCPCreateDraftWithPriorityAndDryRun: a create authors the draft's tier,
// stores it sparsely, and a dry run answers the tier it would store without
// writing anything (queue priority design D5, D7).
func TestMCPCreateDraftWithPriorityAndDryRun(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	args := f.proposal("create-priority")
	args["priority"] = "high"
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	if created["priority"] != "high" {
		t.Fatalf("create stored priority %v, want high", created["priority"])
	}
	draft, _ := created["draft"].(map[string]any)
	if draft["priority"] != "high" {
		t.Fatalf("create returned draft priority %v, want high", draft["priority"])
	}

	// A draft that states none stores the sparse default and omits the field.
	plain := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-normal"))
	if value, ok := plain["priority"]; ok {
		t.Fatalf("a draft authored at normal reported priority %v", value)
	}

	// A dry run answers the tier it would store and writes nothing.
	before := f.journalBytes(t)
	dryArgs := f.proposal("create-dry-priority")
	dryArgs["priority"] = "urgent"
	dryArgs["dryRun"] = true
	dry := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, dryArgs)
	if after := f.journalBytes(t); string(before) != string(after) {
		t.Fatal("a priority dry run appended to the journal")
	}
	items, ok := dry["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("dry run answered %v, want one item", dry)
	}
	item := items[0].(map[string]any)
	if item["priority"] != "urgent" {
		t.Fatalf("dry run answered priority %v, want urgent", item["priority"])
	}
}

// TestMCPUpdateDraftPreservesOrResetsPriority: an update that omits priority
// keeps the draft's current tier, and "normal" explicitly resets a prioritized
// draft back to normal (queue priority design D5, D7).
func TestMCPUpdateDraftPreservesOrResetsPriority(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	args := f.proposal("create-preserve")
	args["priority"] = "high"
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)
	version := uint64(created["version"].(float64))

	updated := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, f.update(itemID, "update-keep", version, "Kept tier"))
	if updated["priority"] != "high" {
		t.Fatalf("an update that omitted priority stored %v, want high", updated["priority"])
	}
	stored, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Priority != "high" || stored.Draft.Priority != "high" {
		t.Fatalf("an update that omitted priority left %q and %q, want high", stored.Priority, stored.Draft.Priority)
	}

	// "normal" explicitly resets a prioritized draft back to normal, stored
	// sparsely as an absent field.
	version = uint64(updated["version"].(float64))
	reset := f.update(itemID, "update-reset", version, "Reset tier")
	reset["priority"] = "normal"
	updated = factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, reset)
	if value, ok := updated["priority"]; ok {
		t.Fatalf("an explicit normal left priority %v", value)
	}
	stored, err = f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Priority != "" || stored.Draft.Priority != "" {
		t.Fatalf("an explicit normal left %q and %q, want the sparse default", stored.Priority, stored.Draft.Priority)
	}

	// A retry of an update that omitted priority replays the item it made even
	// after the item's tier moved in between: an omitted priority is not part of
	// the request the journal identifies, so the retry is still the request the
	// first call sent and is not refused on the tier it now carries (queue
	// priority design D5, D7).
	version = uint64(updated["version"].(float64))
	replay := f.update(itemID, "update-replay", version, "Replay tier")
	replayed := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, replay)
	version = uint64(replayed["version"].(float64))
	moved := f.update(itemID, "update-replay-move", version, "Moved tier")
	moved["priority"] = "low"
	movedItem := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, moved)
	if movedItem["priority"] != "low" {
		t.Fatalf("the tier move stored %v, want low", movedItem["priority"])
	}
	again := factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, replay)
	// A patch record answers the item at its current version, so the retry is
	// not refused on the tier it now carries and writes nothing (design D5).
	if again["title"] != movedItem["title"] || again["version"] != movedItem["version"] {
		t.Fatalf("the retry answered %v, want the item at its current version %v", again, movedItem)
	}
	stored, err = f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Priority != "low" || stored.Title != "Moved tier" {
		t.Fatalf("the retry wrote %q / %q, want the tier move left at low / Moved tier", stored.Priority, stored.Title)
	}
}

// TestMCPSubmitPlansSubmissionAndPerPlanPriority: a plan that states no
// priority inherits the submission's, a plan that states its own keeps it, and
// a dry run reports each plan's resolved tier without writing anything (queue
// priority design D5, D7).
func TestMCPSubmitPlansSubmissionAndPerPlanPriority(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	args := f.submitArgs("feature-priority",
		f.submittedPlan("inherits", map[string]any{"config": config}),
		f.submittedPlan("overrides", map[string]any{"config": config, "priority": "low"}),
		f.submittedPlan("normal", map[string]any{"config": config, "priority": "normal"}),
	)
	args["priority"] = "high"
	plans := submittedPlans(t, factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args))
	if len(plans) != 3 {
		t.Fatalf("the submission answered %d plans, want 3", len(plans))
	}
	for at, want := range []string{"high", "low", ""} {
		item, err := f.store.Get(plans[at]["itemId"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if item.Priority != want || item.Draft.Priority != want {
			t.Fatalf("plan %d stored %q and %q, want %q", at, item.Priority, item.Draft.Priority, want)
		}
	}

	// A dry run reports each plan's resolved tier, overriding plans
	// included, and writes nothing.
	before := f.journalBytes(t)
	dryArgs := f.submitArgs("feature-priority-dry",
		f.submittedPlan("inherits", map[string]any{"config": config}),
		f.submittedPlan("overrides", map[string]any{"config": config, "priority": "urgent"}),
	)
	dryArgs["priority"] = "high"
	dryArgs["dryRun"] = true
	dry := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, dryArgs)
	if after := f.journalBytes(t); string(before) != string(after) {
		t.Fatal("a submission priority dry run appended to the journal")
	}
	items, ok := dry["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("dry run answered %v, want two items", dry)
	}
	for at, want := range []string{"high", "urgent"} {
		item := items[at].(map[string]any)
		if item["priority"] != want {
			t.Fatalf("dry run plan %d priority = %v, want %s", at, item["priority"], want)
		}
	}
}

// TestMCPAuthoringRefusesInvalidPriorityWithField: an unknown tier is a
// structured refusal naming the field where the caller wrote it — "priority"
// for a create, an update or the submission's own, and "plans[N].priority"
// for a plan's own — and nothing is written (queue priority design D5).
func TestMCPAuthoringRefusesInvalidPriorityWithField(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	requireField := func(tool string, args map[string]any, field string) {
		t.Helper()
		reply, value := runFactoryTool(t, f.srv, f.token, tool, args)
		if !reply.IsError {
			t.Fatalf("%s accepted an unknown priority: %v", tool, value)
		}
		if value["code"] != factoryCodeInvalidInput {
			t.Fatalf("%s code = %v, want %s", tool, value["code"], factoryCodeInvalidInput)
		}
		if value["field"] != field {
			t.Fatalf("%s field = %v, want %s", tool, value["field"], field)
		}
	}

	create := f.proposal("create-bad-priority")
	create["priority"] = "whenever"
	requireField(factoryToolCreateDraft, create, "priority")

	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal("create-valid"))
	itemID, _ := created["itemId"].(string)
	update := f.update(itemID, "update-bad-priority", 1, "Bad priority")
	update["priority"] = "whenever"
	requireField(factoryToolUpdateDraft, update, "priority")

	submit := f.submitArgs("submit-bad-priority",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}))
	submit["priority"] = "whenever"
	requireField(factoryToolSubmitPlans, submit, "priority")

	requireField(factoryToolSubmitPlans, f.submitArgs("submit-bad-plan-priority",
		f.submittedPlan("api", map[string]any{"config": f.submitConfig()}),
		f.submittedPlan("ui", map[string]any{"config": f.submitConfig(), "priority": "whenever"}),
	), "plans[1].priority")

	if items := f.store.List(); len(items) != 1 {
		t.Fatalf("the refused calls wrote %d items, want only the valid create", len(items))
	}
}

// TestFactoryActSetRoutesMatchesHTTP proves the host-scoped action and the HTTP
// route are one implementation: the same request sent through each surface
// answers the same result object, down to the counts and the roles that moved.
func TestFactoryActSetRoutesMatchesHTTP(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityStanding))
	overHTTP := routeChangeItem(t, f.factoryDefaultsFixture, f.root, "create-http", nil)
	overMCP := routeChangeItem(t, f.factoryDefaultsFixture, f.root, "create-mcp", nil)

	// One request, sent through each surface: only the item it names differs, so
	// the two answers may differ only in the id they report.
	request := func(requestID, itemID string) map[string]any {
		return map[string]any{
			"requestId": requestID,
			"reason":    "the reviewer model stalls",
			"routes":    map[string]any{"reviewer": map[string]any{"model": "test/alternate"}},
			"itemIds":   []string{itemID},
		}
	}
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/routes", request("routes-http", overHTTP.ID), f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("the route answered %d %s", rec.Code, rec.Body.String())
	}
	var overHTTPResult map[string]any
	decodeBody(t, rec, &overHTTPResult)

	args := request("routes-mcp", overMCP.ID)
	args["projectId"] = f.projectID
	args["action"] = "set_routes"
	overMCPResult := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)

	// The item each surface reported is its own, so it is cleared before the two
	// answers are compared: everything else is the operation's answer. The
	// entries are ordered by their item's id, which the two fixtures draw at
	// random, so the comparison sorts them by what they report.
	shape := func(value map[string]any) string {
		t.Helper()
		results, _ := value["results"].([]any)
		for _, entry := range results {
			if result, ok := entry.(map[string]any); ok {
				delete(result, "itemId")
			}
		}
		sort.Slice(results, func(a, b int) bool {
			left, right := results[a].(map[string]any), results[b].(map[string]any)
			if outcome, _ := left["outcome"].(string); outcome != right["outcome"] {
				other, _ := right["outcome"].(string)
				return outcome < other
			}
			return false
		})
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal the result: %v", err)
		}
		return string(raw)
	}
	if got, want := shape(overMCPResult), shape(overHTTPResult); got != want {
		t.Fatalf("the surfaces answered differently:\n MCP: %s\nHTTP: %s", got, want)
	}
	if changed, _ := overMCPResult["changed"].(float64); changed != 1 {
		t.Fatalf("the action changed %v items, want one: %v", overMCPResult["changed"], overMCPResult)
	}
	// Both items really moved, so the parity above is two writes and not two
	// reports of nothing.
	for _, item := range []FactoryItem{overHTTP, overMCP} {
		saved, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := saved.Approvals[len(saved.Approvals)-1]
		if string(last.Config.ReviewerRouting) != `{"model":"test/alternate"}` {
			t.Fatalf("item %s kept reviewer route %s", item.ID, last.Config.ReviewerRouting)
		}
	}
}

// stateOf decodes a tool's answer into the settings state both pause routes
// answer, so a call's answer is compared with a route's as one object.
func stateOf(t *testing.T, value map[string]any) FactoryHostSettingsState {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal the answer: %v", err)
	}
	var state FactoryHostSettingsState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("decode the answer %s: %v", raw, err)
	}
	return state
}

// TestFactoryActPauseAuditsTransitions: a pause is a host decision whichever
// door reaches it. The MCP action must append the same one audit line the HTTP
// route does on a change, and none on a repeat.
func TestFactoryActPauseAuditsTransitions(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityStanding))

	act := func(action, reason string) {
		t.Helper()
		args := map[string]any{
			"projectId": f.projectID, "requestId": "pause-audit-" + action, "action": action,
			"reason": reason,
		}
		if action == "pause" {
			args["by"] = "alec"
		}
		factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	}

	act("pause", "investigating the disk")
	act("pause", "investigating the disk again")
	if got := pauseAuditEvents(t, f.factoryDefaultsFixture, "factory_pause"); got != 1 {
		t.Fatalf("pause audit lines = %d, want one for the transition", got)
	}

	act("resume", "the disk is fine")
	act("resume", "the disk is fine again")
	if got := pauseAuditEvents(t, f.factoryDefaultsFixture, "factory_resume"); got != 1 {
		t.Fatalf("resume audit lines = %d, want one for the transition", got)
	}
}

// TestFactoryActPauseMatchesHTTP proves the host-scoped pause and resume actions
// and the two HTTP routes are one implementation: each surface writes the record
// the other reads, and both answer the same settings state.
func TestFactoryActPauseMatchesHTTP(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityStanding))

	viaTool := stateOf(t, factoryToolOK(t, f.srv, f.token, factoryToolAct, map[string]any{
		"projectId": f.projectID, "requestId": "pause-mcp", "action": "pause",
		"by": "alec", "reason": "investigating the disk",
	}))
	if !viaTool.Settings.Paused || viaTool.Settings.PausedBy != "alec" || viaTool.Settings.PausedReason != "investigating the disk" {
		t.Fatalf("the tool answered %+v, want the pause it was asked for", viaTool.Settings)
	}
	// The route reads the record the tool wrote: one durable switch, two doors.
	read := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if read.Code != http.StatusOK {
		t.Fatalf("host settings: status %d, body %s", read.Code, read.Body.String())
	}
	var viaGet FactoryHostSettingsState
	decodeBody(t, read, &viaGet)
	if !viaGet.Settings.Paused || viaGet.Settings.PausedBy != viaTool.Settings.PausedBy || viaGet.Settings.PausedReason != viaTool.Settings.PausedReason {
		t.Fatalf("the settings read %+v, want the tool's %+v", viaGet.Settings, viaTool.Settings)
	}

	// Resume through the route and pause through it again with the tool's words:
	// the answer is the tool's, because the two surfaces are one operation.
	if rec := pauseRoute(t, f.factoryDefaultsFixture, "/api/factory/resume", `{"reason":"the pause is over"}`); rec.Code != http.StatusOK {
		t.Fatalf("resume: status %d, body %s", rec.Code, rec.Body.String())
	}
	rec := pauseRoute(t, f.factoryDefaultsFixture, "/api/factory/pause", `{"by":"alec","reason":"investigating the disk"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: status %d, body %s", rec.Code, rec.Body.String())
	}
	var viaRoute FactoryHostSettingsState
	decodeBody(t, rec, &viaRoute)
	if !viaRoute.Settings.Paused ||
		viaRoute.Settings.PausedBy != viaTool.Settings.PausedBy ||
		viaRoute.Settings.PausedReason != viaTool.Settings.PausedReason ||
		viaRoute.SlotLimit != viaTool.SlotLimit || viaRoute.Effective != viaTool.Effective {
		t.Fatalf("the route answered %+v, want the tool's %+v", viaRoute, viaTool)
	}

	// A resume through the tool clears the record the route just wrote.
	factoryToolOK(t, f.srv, f.token, factoryToolAct, map[string]any{
		"projectId": f.projectID, "requestId": "resume-mcp", "action": "resume", "reason": "the disk is fine",
	})
	after := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if after.Code != http.StatusOK {
		t.Fatalf("host settings after the resume: status %d, body %s", after.Code, after.Body.String())
	}
	var resumed FactoryHostSettingsState
	decodeBody(t, after, &resumed)
	if resumed.Settings.Paused || resumed.Settings.PausedBy != "" || resumed.Settings.PausedReason != "" {
		t.Fatalf("a resume through the tool left %+v", resumed.Settings)
	}
}

// TestFactoryActItemResumeContinuesTheItem proves an item-scoped resume over
// MCP continues the paused items and leaves the host's own pause alone
// (factory pause and close D1): the same word names both controls, and a call
// that names items is the item control.
func TestFactoryActItemResumeContinuesTheItem(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityStanding))
	draft := f.createDraft(t, "c1", f.handoff("resume-item"))
	paused, err := f.store.Update(draft.ID, "seed-paused", draft.Version, json.RawMessage(`{"seed":"stopped"}`), func(dst *FactoryItem) error {
		dst.State = "stopped"
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// The host is paused first: a resume that reached the host's own switch
	// would release it instead of continuing the item.
	factoryToolOK(t, f.srv, f.token, factoryToolAct, map[string]any{
		"projectId": f.projectID, "requestId": "pause-host", "action": "pause",
		"by": "alec", "reason": "investigating the disk",
	})
	value := factoryToolOK(t, f.srv, f.token, factoryToolAct, map[string]any{
		"projectId": f.projectID, "requestId": "resume-item", "action": "resume",
		"reason": "carry on",
		"items":  []map[string]any{{"itemId": paused.ID, "expectedVersion": paused.Version}},
	})
	if items, _ := value["items"].([]any); len(items) != 1 {
		t.Fatalf("the resume answered %v, want the one item", value)
	}
	current, err := f.store.Get(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.State != "queued" || !historyHas(current, "resumed") {
		t.Fatalf("the item is %q with history %+v, want queued and resumed", current.State, current.History)
	}
	read := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if read.Code != http.StatusOK {
		t.Fatalf("host settings: status %d, body %s", read.Code, read.Body.String())
	}
	var settings FactoryHostSettingsState
	decodeBody(t, read, &settings)
	if !settings.Settings.Paused {
		t.Fatalf("an item-scoped resume released the host's pause: %+v", settings.Settings)
	}
}

// TestFactoryNativeIsNotAWorkspace: a workspace named "native" is refused before
// the workspace reference is parsed, naming config.workspace and telling the
// caller to set config.native instead.
func TestFactoryNativeIsNotAWorkspace(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	for _, value := range []string{"native", "Native", " native "} {
		args := f.proposal("native-workspace-" + strings.TrimSpace(value))
		config := args["config"].(map[string]any)
		config["workspace"] = value
		delete(config, "native")
		args["dryRun"] = true
		reply, failure := runFactoryTool(t, f.srv, f.token, factoryToolCreateDraft, args)
		if !reply.IsError {
			t.Fatalf("workspace %q was accepted: %v", value, failure)
		}
		if failure["code"] != factoryCodeUnsupported {
			t.Fatalf("workspace %q code = %v, want %s", value, failure["code"], factoryCodeUnsupported)
		}
		if failure["field"] != "config.workspace" {
			t.Fatalf("workspace %q field = %v, want config.workspace", value, failure["field"])
		}
		message, _ := failure["message"].(string)
		if !strings.Contains(message, factoryNativeWorkspaceReason) {
			t.Fatalf("workspace %q message = %q, want %q", value, message, factoryNativeWorkspaceReason)
		}
	}
}
