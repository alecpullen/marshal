package bridge

import (
	"strings"
	"testing"
)

// TestBuiltinLargeInlineSubmissionIsRefused: a built-in session that carries a
// submission's text inline instead of by reference is refused as input once the
// text passes the limit, and the refusal names the plan list and the flow to use
// (factory-manager design D7). The call is refused before any source is read or
// any draft written, so nothing is left behind.
func TestBuiltinLargeInlineSubmissionIsRefused(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityStanding))
	enrollBuiltin(t, fx)

	args := builtinSubmitArgs(fx, "big-inline", "", "api")
	plan := args["plans"].([]map[string]any)[0]
	plan["plan"] = strings.Repeat("p", factoryBuiltinInlineLimit+1)

	reply, value := fx.callBuiltin(t, "", factoryToolSubmitPlans, args)
	if !reply.IsError {
		t.Fatalf("a %d-byte inline submission from a built-in session was accepted: %v",
			factoryBuiltinInlineLimit+1, value)
	}
	if value["code"] != factoryCodeInvalidInput {
		t.Fatalf("the refusal code is %v, want %s", value["code"], factoryCodeInvalidInput)
	}
	if value["field"] != "plans" {
		t.Fatalf("the refusal names field %v, want plans", value["field"])
	}
	reason, _ := value["message"].(string)
	if !strings.Contains(reason, "submit plans by reference") {
		t.Fatalf("the refusal does not point at the flow: %q", reason)
	}
	if n := len(fx.api.List()); n != 0 {
		t.Fatalf("the refused call wrote %d items, want none", n)
	}
}

// TestBuiltinInlineSubmissionAtLimitIsAccepted pins which side of the limit is
// refused. The guard is "more than the limit", not "at least the limit": a
// built-in call whose plan and spec text together come to exactly the limit is
// stored, so a later change of > to >= fails here instead of silently shrinking
// what a session may send.
func TestBuiltinInlineSubmissionAtLimitIsAccepted(t *testing.T) {
	fx := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityStanding))
	enrollBuiltin(t, fx)

	args := builtinSubmitArgs(fx, "limit-inline", "", "api")
	plan := args["plans"].([]map[string]any)[0]
	// The measured total is the plan's text plus its spec's, which
	// builtinSubmitArgs already filled in: pad the plan so the two together
	// come to the limit exactly.
	padding := factoryBuiltinInlineLimit - len(plan["spec"].(string))
	if padding < 0 {
		t.Fatalf("the fixture's spec text is longer than the whole limit")
	}
	plan["plan"] = strings.Repeat("p", padding)

	reply, value := fx.callBuiltin(t, "", factoryToolSubmitPlans, args)
	if reply.IsError {
		t.Fatalf("a submission of exactly %d inline bytes was refused: %v", factoryBuiltinInlineLimit, value)
	}
	plans := submittedPlans(t, value)
	if len(plans) != 1 {
		t.Fatalf("the call answered %d plans, want 1", len(plans))
	}
	item, err := fx.api.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(item.Draft.Plan); got != padding {
		t.Fatalf("the stored plan is %d bytes, want the %d the call sent", got, padding)
	}
}

// TestBuiltinSubmissionBySourceIsAccepted: the same built-in session submits the
// same size of plan by reference, and it is accepted — the guard measures the
// text the call carries, not the size of the work behind it. The stored draft
// carries the file's text and the record of where it was read.
func TestBuiltinSubmissionBySourceIsAccepted(t *testing.T) {
	remote := newSourceFixtureFor(t)
	fx := newMarshalUserDirectionFixture(t, directionAccess(factoryAuthorityStanding))
	// The same repository, reachable: the mirror clone reads a local path, while
	// the forge preflight keeps the constructed credential and never calls it.
	if err := fx.fleet.ws.PutRepo(Repo{
		ID: "repo-1", URL: remote.bare, Branch: "main", OwnerID: DefaultOwnerID,
		Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	enrollBuiltin(t, fx)
	big := strings.Repeat("p", factoryBuiltinInlineLimit+1)
	commit := remote.commit(t, "docs/big", map[string]string{"docs/plan.md": big})

	args := builtinSubmitArgs(fx, "sourced-builtin", "", "api")
	plan := args["plans"].([]map[string]any)[0]
	delete(plan, "plan")
	delete(plan, "spec")
	plan["planSource"] = map[string]any{"ref": "docs/big", "path": "docs/plan.md"}
	plan["specSource"] = map[string]any{"ref": "docs/big", "path": "docs/plan.md"}

	reply, value := fx.callBuiltin(t, "", factoryToolSubmitPlans, args)
	if reply.IsError {
		t.Fatalf("a submission by reference was refused: %v", value)
	}
	plans := submittedPlans(t, value)
	if len(plans) != 1 {
		t.Fatalf("the call answered %d plans, want 1", len(plans))
	}
	item, err := fx.api.Get(plans[0]["itemId"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != big {
		t.Fatalf("the stored plan is %d bytes, want the %d bytes the source holds", len(item.Draft.Plan), len(big))
	}
	from := item.Draft.PlanFrom
	if from == nil {
		t.Fatal("the draft recorded no source for its plan")
	}
	if from.Ref != "docs/big" || from.Path != "docs/plan.md" || from.Commit != commit {
		t.Fatalf("record = %+v, want the ref, path and commit that were read", *from)
	}
}

// TestExternalLargeInlineSubmissionIsUnchanged: the guard is a built-in
// session's, not the tool's. An external client may have no checkout to commit
// from, so the same inline call it always made is still accepted.
func TestExternalLargeInlineSubmissionIsUnchanged(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	plan := f.submittedPlan("api", map[string]any{"config": f.submitConfig()})
	plan["plan"] = strings.Repeat("p", factoryBuiltinInlineLimit+1)

	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("big-external", plan))
	plans := submittedPlans(t, result)
	if len(plans) != 1 {
		t.Fatalf("the call answered %d plans, want 1", len(plans))
	}
	if state := plans[0]["state"]; state != "draft" {
		t.Fatalf("the plan is %v, want a draft", state)
	}
}
