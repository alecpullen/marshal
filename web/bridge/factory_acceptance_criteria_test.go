package bridge

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// acceptanceCriteriaProfileResult builds the host/verification_profiles answer
// a test serves through its fake control agent, with stable case IDs the
// criteria may name.
func acceptanceCriteriaProfileResult(root, digest, catalogDigest string, capabilityAvailable bool) map[string]any {
	return map[string]any{
		"capability": map[string]any{
			"name":      "isolated-checkout",
			"available": capabilityAvailable,
			"backend":   "restricted",
		},
		"profiles": []map[string]any{{
			"name":                "marshal-prepush",
			"argv":                []string{"bash", "scripts/ci/prepush.sh"},
			"projects":            []string{root},
			"workspaceCapability": "isolated-checkout",
			"timeoutSeconds":      120,
			"executable":          "/usr/bin/bash",
			"executableDigest":    "sha256:exe",
			"digest":              digest,
			"available":           true,
			"cases":               []string{"prepublish-case", "second-case"},
		}},
		"catalogDigest": catalogDigest,
	}
}

// acceptanceCriteriaFixture serves an allowed profile with two stable cases on
// the fixture's project.
func acceptanceCriteriaFixture(t *testing.T) (*mcpFactoryToolFixture, string, string) {
	t.Helper()
	fx := newMCPFactoryToolFixture(t, fullGrant())
	canonical := fx.root
	if resolved, err := factoryCanonicalRoot(fx.root); err == nil {
		canonical = resolved
	}
	fx.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "host/verification_profiles" {
			return acceptanceCriteriaProfileResult(canonical, "sha256:profile-one", "sha256:catalog-one", true), nil, true
		}
		return nil, nil, false
	}
	return fx, fx.root, canonical
}

func testCriterion(id, profile, caseID, mode string) FactoryAcceptanceCriterion {
	return FactoryAcceptanceCriterion{
		ID:        id,
		Assertion: "the build passes its " + id + " check",
		Profile:   profile,
		CaseID:    caseID,
		Mode:      mode,
	}
}

// TestFactoryAcceptanceCriteriaDraft covers plan task 1: draft criteria are
// validated, stored, refused on an invalid case or profile, resolved against
// the host descriptors in a dry run, omitted for prose-only plans, and never
// leak a host path.
func TestFactoryAcceptanceCriteriaDraft(t *testing.T) {
	t.Run("create stores criteria", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		args := fx.proposal("criteria-create")
		args["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
			testCriterion("smoke", "marshal-prepush", "second-case", "required"),
		}
		created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
		id, _ := created["itemId"].(string)
		item, err := fx.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(item.Draft.AcceptanceCriteria) != 2 {
			t.Fatalf("stored criteria = %+v, want 2", item.Draft.AcceptanceCriteria)
		}
		got := item.Draft.AcceptanceCriteria[1]
		if got.ID != "smoke" || got.Profile != "marshal-prepush" || got.CaseID != "second-case" || got.Mode != "required" {
			t.Fatalf("stored criterion = %+v", got)
		}
		// The criterion text is carried, trimmed, and bounded.
		if got.Assertion != "the build passes its smoke check" {
			t.Fatalf("stored assertion = %q", got.Assertion)
		}
	})

	t.Run("replace stores criteria", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		args := fx.proposal("criteria-replace-seed")
		args["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
		}
		created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
		id, _ := created["itemId"].(string)

		update := fx.update(id, "criteria-replace", 1, "Add the thing")
		update["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("smoke", "marshal-prepush", "second-case", "observe"),
		}
		factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, update)
		item, err := fx.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(item.Draft.AcceptanceCriteria) != 1 || item.Draft.AcceptanceCriteria[0].ID != "smoke" {
			t.Fatalf("replaced criteria = %+v, want the replacement", item.Draft.AcceptanceCriteria)
		}
		if item.Draft.AcceptanceCriteria[0].CaseID != "second-case" {
			t.Fatalf("replaced case = %q", item.Draft.AcceptanceCriteria[0].CaseID)
		}
	})

	t.Run("batch dry run resolves evidence and writes nothing", func(t *testing.T) {
		fx, root, _ := acceptanceCriteriaFixture(t)
		config := fx.submitConfig()
		before := fx.journalBytes(t)
		args := fx.submitArgs("criteria-batch-dry",
			fx.submittedPlan("api", map[string]any{
				"config": config,
				"acceptanceCriteria": []FactoryAcceptanceCriterion{
					testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
				},
			}),
			fx.submittedPlan("ui", map[string]any{
				"config": config,
				"acceptanceCriteria": []FactoryAcceptanceCriterion{
					testCriterion("smoke", "marshal-prepush", "second-case", "required"),
				},
			}),
		)
		args["dryRun"] = true
		value := factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, args)
		if after := fx.journalBytes(t); string(before) != string(after) {
			t.Fatal("a batch dry run appended to the journal")
		}
		items, ok := value["items"].([]any)
		if !ok || len(items) != 2 {
			t.Fatalf("dry run answered %v, want two items", value)
		}
		for at, raw := range items {
			item := raw.(map[string]any)
			criteria, ok := item["acceptanceCriteria"].([]any)
			if !ok || len(criteria) != 1 {
				t.Fatalf("item %d criteria = %v", at, item["acceptanceCriteria"])
			}
			ev := criteria[0].(map[string]any)
			if ev["profileDigest"] != "sha256:profile-one" ||
				ev["workspaceCapability"] != "isolated-checkout" ||
				ev["runnable"] != true ||
				ev["mode"] == nil || ev["caseId"] == nil {
				t.Fatalf("item %d evidence = %v", at, ev)
			}
		}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		encoded := string(raw)
		for _, secret := range []string{root, "/usr/bin/bash", "scripts/ci/prepush.sh"} {
			if strings.Contains(encoded, secret) {
				t.Fatalf("dry run leaked %q: %s", secret, encoded)
			}
		}
	})

	t.Run("missing unknown and duplicate IDs refused", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		// A missing case ID is a shape refusal naming the field.
		missing := fx.proposal("criteria-missing-case")
		missing["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			{ID: "build", Assertion: "it passes", Profile: "marshal-prepush", CaseID: "", Mode: "observe"},
		}
		reply, value := runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, missing)
		if !reply.IsError {
			t.Fatalf("a criterion with no caseId was accepted: %v", value)
		}
		if value["field"] != "acceptanceCriteria[0].caseId" {
			t.Fatalf("missing case field = %v, want acceptanceCriteria[0].caseId", value["field"])
		}
		// A case ID the profile does not declare is an unknown case.
		unknown := fx.proposal("criteria-unknown-case")
		unknown["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "case-not-declared", "observe"),
		}
		reply, value = runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, unknown)
		if !reply.IsError {
			t.Fatalf("an undeclared case ID was accepted: %v", value)
		}
		if msg, _ := value["message"].(string); !strings.Contains(msg, "case") {
			t.Fatalf("undeclared case refusal = %v", value)
		}
		// Duplicate criterion IDs are refused.
		duplicate := fx.proposal("criteria-duplicate")
		duplicate["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
			testCriterion("build", "marshal-prepush", "second-case", "required"),
		}
		reply, value = runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, duplicate)
		if !reply.IsError {
			t.Fatalf("duplicate criterion IDs were accepted: %v", value)
		}
		if value["field"] != "acceptanceCriteria[1].id" {
			t.Fatalf("duplicate id field = %v, want acceptanceCriteria[1].id", value["field"])
		}
		// An ID that is not a stable token is refused too.
		badID := fx.proposal("criteria-bad-id")
		badID["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("bad id/with space", "marshal-prepush", "prepublish-case", "observe"),
		}
		if code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolCreateDraft, badID); code != factoryCodeInvalidInput {
			t.Fatalf("bad criterion id code = %q, want invalid input", code)
		}
	})

	t.Run("unsupported profile and unavailable capability", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		unknown := fx.proposal("criteria-unknown-profile")
		unknown["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "no-such-profile", "prepublish-case", "observe"),
		}
		reply, value := runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, unknown)
		if !reply.IsError {
			t.Fatalf("an unknown profile was accepted: %v", value)
		}
		if code, _ := value["code"].(string); code != factoryCodeUnsupported {
			t.Fatalf("unknown profile code = %q, want unsupported", code)
		}

		// With the capability unavailable, a draft accepts observation-only
		// selection and refuses a required one.
		canonical := fx.root
		if resolved, err := factoryCanonicalRoot(fx.root); err == nil {
			canonical = resolved
		}
		fx.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method == "host/verification_profiles" {
				return acceptanceCriteriaProfileResult(canonical, "sha256:profile-one", "sha256:catalog-one", false), nil, true
			}
			return nil, nil, false
		}
		observe := fx.proposal("criteria-observe-only")
		observe["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
		}
		if created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, observe); created["itemId"] == "" {
			t.Fatalf("an observation-only draft was refused: %v", created)
		}
		required := fx.proposal("criteria-required-unavailable")
		required["acceptanceCriteria"] = []FactoryAcceptanceCriterion{
			testCriterion("smoke", "marshal-prepush", "second-case", "required"),
		}
		reply, value = runFactoryTool(t, fx.srv, fx.token, factoryToolCreateDraft, required)
		if !reply.IsError {
			t.Fatalf("a required criterion was accepted without execution capability: %v", value)
		}
		if value["field"] != "acceptanceCriteria[0].mode" {
			t.Fatalf("unavailable required field = %v, want acceptanceCriteria[0].mode", value["field"])
		}
	})

	t.Run("bounds and unknown fields", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		many := fx.proposal("criteria-too-many")
		var list []FactoryAcceptanceCriterion
		for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
			list = append(list, testCriterion(id, "marshal-prepush", "prepublish-case", "observe"))
		}
		many["acceptanceCriteria"] = list
		if code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolCreateDraft, many); code != factoryCodeInvalidInput {
			t.Fatalf("nine criteria code = %q, want invalid input", code)
		}
		empty := fx.proposal("criteria-empty")
		empty["acceptanceCriteria"] = []FactoryAcceptanceCriterion{}
		if code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolCreateDraft, empty); code != factoryCodeInvalidInput {
			t.Fatalf("empty criteria list code = %q, want invalid input", code)
		}
		// An unknown structured field inside a criterion is refused at the MCP
		// boundary.
		unknownField := fx.proposal("criteria-unknown-field")
		unknownField["acceptanceCriteria"] = []map[string]any{{
			"id": "build", "assertion": "it passes", "profile": "marshal-prepush",
			"caseId": "prepublish-case", "mode": "observe", "command": "echo pwned",
		}}
		if code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolCreateDraft, unknownField); code != factoryCodeInvalidInput {
			t.Fatalf("unknown criterion field code = %q, want invalid input", code)
		}
		// And at the HTTP boundary.
		body := factoryHandoffBody(t, fx.handoff("criteria-http-unknown"))
		body["acceptanceCriteria"] = []map[string]any{{
			"id": "build", "assertion": "it passes", "profile": "marshal-prepush",
			"caseId": "prepublish-case", "mode": "observe", "argv": []string{"echo"},
		}}
		rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items", body, fx.headers())
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("HTTP unknown criterion field = %d, want 400: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("legacy omission and redaction", func(t *testing.T) {
		fx, _, _ := acceptanceCriteriaFixture(t)
		// A prose-only draft omits acceptanceCriteria entirely.
		created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("criteria-prose"))
		id, _ := created["itemId"].(string)
		item, err := fx.store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(item.Draft)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "acceptanceCriteria") {
			t.Fatalf("a prose-only draft wrote acceptanceCriteria: %s", raw)
		}
		// An approval that froze none writes neither key and keeps its old
		// digest; an old item still validates.
		legacy := FactoryApproval{
			Revision: 1, Plan: "p", Spec: "s", PlanHash: FactoryPlanHash("p", "s"),
			Config: FactoryConfig{RepoID: "r", Native: true}, ApprovedAt: item.CreatedAt,
		}
		raw, err = json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "acceptanceCriteria") {
			t.Fatalf("a legacy approval wrote acceptanceCriteria: %s", raw)
		}
		if err := validateFactoryItem(loopItem()); err != nil {
			t.Fatalf("legacy item rejected: %v", err)
		}
		// A dry run's evidence carries the descriptor digest, not the host's
		// executable or project root.
		dry := fx.handoff("criteria-dry-redaction")
		dry.AcceptanceCriteria = []FactoryAcceptanceCriterion{
			testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
		}
		result, err := fx.api.(*factoryAPI).DryRunDraft(dry, "criteria-dry-redaction", nil, nil)
		if err != nil {
			t.Fatalf("dry run: %v", err)
		}
		if len(result.Items) != 1 || len(result.Items[0].AcceptanceCriteria) != 1 {
			t.Fatalf("dry run evidence = %+v", result.Items)
		}
		ev := result.Items[0].AcceptanceCriteria[0]
		if ev.ProfileDigest != "sha256:profile-one" || !ev.Runnable && ev.Mode == "observe" {
			t.Fatalf("dry run criterion evidence = %+v", ev)
		}
		encoded, _ := json.Marshal(result)
		for _, secret := range []string{fx.root, "/usr/bin/bash", "scripts/ci/prepush.sh"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("dry run leaked %q: %s", secret, encoded)
			}
		}
		// The HTTP dry-run route answers the same resolved payload.
		rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items?dryRun=1&"+url.Values{}.Encode(), factoryHandoffBody(t, dry), fx.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP dry run = %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"acceptanceCriteria"`) || !strings.Contains(rec.Body.String(), "sha256:profile-one") {
			t.Fatalf("HTTP dry run did not answer criterion evidence: %s", rec.Body.String())
		}
	})
}

// TestAcceptanceCriteriaWorkingDraftCarries proves a kept working draft's
// criteria reach the factory request conversion builds, so a Studio handoff
// that selected criteria does not silently lose them on the way to the item.
func TestAcceptanceCriteriaWorkingDraftCarries(t *testing.T) {
	criteria := []FactoryAcceptanceCriterion{
		testCriterion("build", "marshal-prepush", "prepublish-case", "observe"),
	}
	content := WorkingDraftContent{
		Title: "Work item", Plan: "implement it", Spec: "the spec",
		RepoID: "repo-1", TargetBranchOverride: "main", Native: true,
		AcceptanceCriteria: criteria,
	}
	draft, err := workingDraftFactoryRequest(WorkingDraft{ProjectRoot: "/repo", Content: content}, "req-1")
	if err != nil {
		t.Fatalf("working draft request: %v", err)
	}
	if !factoryCriteriaInputEqual(draft.AcceptanceCriteria, criteria) {
		t.Fatalf("working draft request criteria = %+v, want %+v", draft.AcceptanceCriteria, criteria)
	}
}
