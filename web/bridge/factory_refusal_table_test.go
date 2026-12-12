package bridge

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// createRefusal is one refusal the factory's create path can give, and the two
// surfaces it is driven through: factory_create_draft (or factory_submit_plans
// for a per-plan row) and POST /api/factory/items.
type createRefusal struct {
	name string
	// setup adjusts the fixture before the call: the project's trust, a
	// published template, or nothing at all.
	setup func(t *testing.T, f *mcpFactoryToolFixture)
	// create is the handoff the HTTP route is sent and, unless submit is set,
	// the one the MCP create tool is sent as arguments.
	create func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate
	// submit, when set, is a factory_submit_plans call the row is about: the
	// MCP surface drives it instead of a single create.
	submit func(t *testing.T, f *mcpFactoryToolFixture) map[string]any
	// code and reason are what both surfaces answer with.
	code   string
	reason string
	status int
	// field is what the MCP failure names. httpField is the field the same
	// defect names in one create, for the rows whose MCP surface is a
	// submission — that call has no HTTP twin of its own.
	field     string
	httpField string
	// httpOnly is set on a row the MCP create tool cannot carry: it takes no
	// editSnapshot, so a selection's refusal is only the route's to give.
	httpOnly bool
	// leaks are strings the refusal must not carry: cause text and values a
	// client may not learn. Paths and credential references are always checked.
	leaks []string
}

// createRefusalCases covers the refusals the plan's table names, plus the
// selection, the limits and the target branch this round's review asked for.
// It is not every refusal the create path can give: the project defaults'
// checks, the thinking-level and credential refusals, and the submission's
// shape check have their own tests, and a row here is one the two surfaces
// answer with a code, a reason and a field.
func createRefusalCases() []createRefusal {
	invalidModel := json.RawMessage(`{"model":"nonsense"}`)
	tooLong := strings.Repeat("x", factoryImportLimit+1)
	handoff := func(t *testing.T, f *mcpFactoryToolFixture, id string) FactoryCreate {
		t.Helper()
		return f.handoff(id)
	}
	return []createRefusal{
		{
			name: "missing implementer model",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-missing-implementer")
				req.Config.ImplementerRouting = nil
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "explicit implementer model required", field: "config.implementerRouting",
		},
		{
			name: "missing reviewer model",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-missing-reviewer")
				req.Config.ReviewerRouting = nil
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "explicit reviewer model required", field: "config.reviewerRouting",
		},
		{
			name: "invalid model",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-invalid-model")
				req.Config.ImplementerRouting = invalidModel
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "invalid implementer model", field: "config.implementerRouting",
		},
		{
			name: "unregistered repository",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-unregistered-repo")
				req.Config.RepoID = "repo-2"
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "repository is not registered", field: "config.repoId",
		},
		{
			name: "untrusted project",
			setup: func(t *testing.T, f *mcpFactoryToolFixture) {
				scriptedTrust(f.fleet, func(string) bool { return false })
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				return handoff(t, f, "refusal-untrusted-project")
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "trusted registered project required", field: "config.projectRoot",
		},
		{
			name: "missing workspace image",
			setup: func(t *testing.T, f *mcpFactoryToolFixture) {
				// Published and never built: resolution succeeds, the image
				// does not exist.
				publishDoc(t, f.fleet, "unbuilt", sampleDoc("unbuilt"))
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-unbuilt-image")
				req.Config.Native = false
				req.Config.Workspace = "unbuilt"
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "workspace image unavailable", field: "config.workspace",
			leaks: []string{"Build it first", "is not built", "unbuilt@"},
		},
		{
			name: "workspace unavailable",
			setup: func(t *testing.T, f *mcpFactoryToolFixture) {
				// The project is trusted, so the resolver reaches the template
				// file and fails on it rather than refusing the project.
				scriptedTrust(f.fleet, func(string) bool { return true })
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-unavailable-workspace")
				req.Config.Native = false
				req.Config.Workspace = "repo:missing-template"
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "workspace unavailable", field: "config.workspace",
			leaks: []string{"missing-template", "not found", "trusted"},
		},
		{
			name: "plan and spec over the limit",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-plan-over-limit")
				req.Plan = tooLong
				return req
			},
			code: factoryCodeInvalidInput, status: http.StatusBadRequest,
			reason: "plan and spec together exceed 1 MiB", field: "plan",
		},
		{
			name: "missing title",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-missing-title")
				req.Title = ""
				return req
			},
			code: factoryCodeInvalidInput, status: http.StatusBadRequest,
			reason: "title required", field: "title",
		},
		{
			name: "a second plan over the limit",
			submit: func(t *testing.T, f *mcpFactoryToolFixture) map[string]any {
				config := f.submitConfig()
				plans := []map[string]any{
					f.submittedPlan("first", map[string]any{"config": config}),
					f.submittedPlan("second", map[string]any{"config": config}),
				}
				plans[1]["plan"] = tooLong
				return f.submitArgs("refusal-second-plan-over-limit", plans...)
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-second-plan-over-limit-http")
				req.Plan = tooLong
				return req
			},
			code: factoryCodeInvalidInput, status: http.StatusBadRequest,
			reason: "plan and spec together exceed 1 MiB", field: "plans[1].plan", httpField: "plan",
		},
		{
			name: "a second plan's own route",
			submit: func(t *testing.T, f *mcpFactoryToolFixture) map[string]any {
				config := f.submitConfig()
				// The plan states its whole configuration itself and is wrong in
				// exactly one field, so the refusal is about that plan's own
				// value rather than one the call's defaults supplied.
				own := f.submitConfig()
				own["implementerRouting"] = invalidModel
				plans := []map[string]any{
					f.submittedPlan("first", map[string]any{"config": config}),
					f.submittedPlan("second", map[string]any{"config": own}),
				}
				return f.submitArgs("refusal-second-plan-route", plans...)
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-second-plan-route-http")
				req.Config.ImplementerRouting = invalidModel
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "invalid implementer model",
			field:  "plans[1].config.implementerRouting", httpField: "config.implementerRouting",
		},
		{
			name: "a route the call's defaults supply",
			submit: func(t *testing.T, f *mcpFactoryToolFixture) map[string]any {
				defaults := f.submitConfig()
				defaults["reviewerRouting"] = invalidModel
				args := f.submitArgs("refusal-defaults-route",
					f.submittedPlan("first", nil), f.submittedPlan("second", nil))
				args["defaults"] = defaults
				return args
			},
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-defaults-route-http")
				req.Config.ReviewerRouting = invalidModel
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "invalid reviewer model",
			field:  "defaults.reviewerRouting", httpField: "config.reviewerRouting",
		},
		{
			// The MCP create tool takes no editSnapshot, so a selection is only
			// the route's to refuse.
			name:     "an edit snapshot that is not a commit",
			httpOnly: true,
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-edit-snapshot")
				req.EditSnapshot = &EditSnapshot{BaseCommit: "not-a-commit"}
				return req
			},
			code: factoryCodeInvalidInput, status: http.StatusBadRequest,
			reason: "edit snapshot base commit is not a commit id", field: "editSnapshot.baseCommit",
		},
		{
			name: "a negative CI poll limit",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-negative-poll")
				req.Config.CIPollSeconds = -1
				return req
			},
			code: factoryCodeInvalidInput, status: http.StatusBadRequest,
			reason: "limits must be positive", field: "config.ciPollSeconds",
		},
		{
			// ProjectRoot is supplied by the tool on the MCP path, so the
			// missing branch is what both surfaces have to name.
			name: "a missing target branch",
			create: func(t *testing.T, f *mcpFactoryToolFixture) FactoryCreate {
				req := handoff(t, f, "refusal-missing-target-branch")
				req.Config.TargetBranch = ""
				return req
			},
			code: factoryCodeUnsupported, status: http.StatusUnprocessableEntity,
			reason: "target branch required", field: "config.targetBranch",
		},
	}
}

// TestCreateRefusalsSayWhy drives each row of createRefusalCases through the
// surfaces that can give it — both of them, unless the row is HTTP-only — and
// checks that it says why, names the field, and carries nothing the caller must
// not learn.
func TestCreateRefusalsSayWhy(t *testing.T) {
	grant := MCPFactoryProjectGrant{Read: true, CreateDraft: true, ApprovalAuthority: factoryAuthorityNone}
	for _, tc := range createRefusalCases() {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			f := newMCPFactoryToolFixture(t, grant)
			// Trust is scripted so no row starts a project child, and every row
			// that is not about trust runs on a trusted project.
			scriptedTrust(f.fleet, func(string) bool { return true })
			if tc.setup != nil {
				tc.setup(t, f)
			}
			req := tc.create(t, f)

			if !tc.httpOnly {
				tool, args := factoryToolCreateDraft, createDraftArgs(t, f, req)
				if tc.submit != nil {
					tool, args = factoryToolSubmitPlans, tc.submit(t, f)
				}
				reply, value := runFactoryTool(t, f.srv, f.token, tool, args)
				if !reply.IsError {
					t.Fatalf("%s accepted the request: %v", tool, value)
				}
				if got := refusalText(value, "code"); got != tc.code {
					t.Fatalf("%s code = %q, want %q (%v)", tool, got, tc.code, value)
				}
				if got := refusalText(value, "message"); !strings.Contains(got, tc.reason) {
					t.Fatalf("%s message = %q, want it to say %q", tool, got, tc.reason)
				}
				if got := refusalText(value, "field"); got != tc.field {
					t.Fatalf("%s field = %q, want %q (%v)", tool, got, tc.field, value)
				}
				assertRefusalLeaksNothing(t, "the tool failure", reply.Content[0].Text, f, tc.leaks)
			}

			// POST /api/factory/items answers the same sentence, with the field
			// this call's own JSON uses.
			rec := f.create(t, req)
			if rec.Code != tc.status {
				t.Fatalf("POST /api/factory/items status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			var body struct {
				Code   string `json:"code"`
				Error  string `json:"error"`
				Reason string `json:"reason"`
				Field  string `json:"field"`
			}
			decodeBody(t, rec, &body)
			if body.Code != tc.code || body.Reason != tc.reason {
				t.Fatalf("POST /api/factory/items answered %+v, want code %q and reason %q", body, tc.code, tc.reason)
			}
			if !strings.Contains(body.Error, tc.reason) {
				t.Fatalf("POST /api/factory/items error = %q, want it to say %q", body.Error, tc.reason)
			}
			wantField := tc.field
			if tc.httpField != "" {
				wantField = tc.httpField
			}
			if body.Field != wantField {
				t.Fatalf("POST /api/factory/items field = %q, want %q", body.Field, wantField)
			}
			assertRefusalLeaksNothing(t, "the HTTP body", rec.Body.String(), f, tc.leaks)

			// A refusal writes nothing, whichever surface gave it.
			if items := f.store.List(); len(items) != 0 {
				t.Fatalf("a refused call wrote %d work items", len(items))
			}
		})
	}
}

// createDraftArgs encodes a handoff the way factory_create_draft takes it: the
// configuration without the project root, which the tool supplies from the
// authorized project.
func createDraftArgs(t *testing.T, f *mcpFactoryToolFixture, req FactoryCreate) map[string]any {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	if config, ok := args["config"].(map[string]any); ok {
		delete(config, "projectRoot")
	}
	args["projectId"] = f.projectID
	return args
}

// refusalText reads one string member of a domain failure.
func refusalText(value map[string]any, key string) string {
	text, _ := value[key].(string)
	return text
}

// assertRefusalLeaksNothing checks that a refusal carries no path from the
// test's own directories, no credential reference, and none of the row's own
// cause text.
func assertRefusalLeaksNothing(t *testing.T, surface, text string, f *mcpFactoryToolFixture, extra []string) {
	t.Helper()
	leaks := append([]string{f.root, f.dir, "test-pat", "FACTORY_DEFAULTS_TEST_PAT"}, extra...)
	for _, leak := range leaks {
		if leak != "" && strings.Contains(text, leak) {
			t.Fatalf("%s carries %q: %s", surface, leak, text)
		}
	}
}
