package bridge

import (
	"testing"
)

// sourceReplayFixture is the MCP tool harness over a local bare remote, which
// is how these tests reach a real fetch: a create, an update and a plan of a
// submission name a file, the file moves on its branch, and a repeat of the
// call is answered from the journal rather than from a second read.
type sourceReplayFixture struct {
	*sourceSubmitFixture
}

func newSourceReplayFixture(t *testing.T) *sourceReplayFixture {
	t.Helper()
	return &sourceReplayFixture{sourceSubmitFixture: newSourceSubmitFixture(t)}
}

// sourcedCreate is the fixture's create_draft arguments with the plan named as
// a file instead of sent as text.
func (fx *sourceReplayFixture) sourcedCreate(requestID, ref, path string) map[string]any {
	args := fx.proposal(requestID)
	delete(args, "plan")
	args["planSource"] = map[string]any{"ref": ref, "path": path}
	return args
}

// sourcedUpdate is the fixture's update_draft arguments with the plan named as
// a file instead of sent as text.
func (fx *sourceReplayFixture) sourcedUpdate(itemID, requestID string, expectedVersion uint64, ref, path string) map[string]any {
	args := fx.update(itemID, requestID, expectedVersion, "Revised")
	delete(args, "plan")
	args["planSource"] = map[string]any{"ref": ref, "path": path}
	return args
}

// refreshUpdate asks the draft to re-read the sources it records, sending no
// text or source for the field it refreshes.
func (fx *sourceReplayFixture) refreshUpdate(itemID, requestID string, expectedVersion uint64) map[string]any {
	args := fx.update(itemID, requestID, expectedVersion, "Revised")
	delete(args, "plan")
	args["refreshSources"] = true
	return args
}

// TestCreateReplayAfterTheSourceIsGoneReturnsTheOriginal proves the replay rule
// survives an unreadable source: a create that committed is answered by the item
// it made even after the branch it read has been deleted, because a retry is
// replayed by what it sent and never reads again (spec 4 D3).
func TestCreateReplayAfterTheSourceIsGoneReturnsTheOriginal(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "implement the sourced plan\n"})

	first := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.sourcedCreate("sourced-1", "docs/x", "docs/plan.md"))
	itemID, _ := first["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the create answered no item: %v", first)
	}

	// The branch is gone, so a second read would be refused. A replay must not
	// read at all.
	mustGit(t, fx.remote.work, "push", "origin", "--delete", "docs/x")
	replay := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.sourcedCreate("sourced-1", "docs/x", "docs/plan.md"))
	if replay["itemId"] != itemID {
		t.Fatalf("the replay answered %v, want the original item %s", replay["itemId"], itemID)
	}
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "implement the sourced plan\n" {
		t.Fatalf("stored plan = %q, want the text the first call read", item.Draft.Plan)
	}
}

// TestUpdateReplayAfterTheBranchMovesReturnsTheOriginal proves a replacement's
// replay identity is the request as sent, not the text it read: a repeat after
// the branch moved is answered with the item the first call made instead of the
// conflict a changed candidate would produce.
func TestUpdateReplayAfterTheBranchMovesReturnsTheOriginal(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("create-1"))
	itemID, _ := created["itemId"].(string)
	args := fx.sourcedUpdate(itemID, "edit-1", 1, "docs/x", "docs/plan.md")

	updated := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	if got := updated["version"].(float64); got != 2 {
		t.Fatalf("the update answered version %v, want 2", got)
	}

	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "a different plan\n"})
	replay := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	if got := replay["version"].(float64); got != 2 {
		t.Fatalf("the replay answered version %v, want the original 2", got)
	}
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "the first plan\n" {
		t.Fatalf("stored plan = %q, want the text the first call read", item.Draft.Plan)
	}
}

// TestUpdateReplayAfterTheSourceIsGoneReturnsTheOriginal proves the same for a
// source that has become unreadable: a branch deleted since the first call must
// not turn a retry into a refusal.
func TestUpdateReplayAfterTheSourceIsGoneReturnsTheOriginal(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("create-1"))
	itemID, _ := created["itemId"].(string)
	args := fx.sourcedUpdate(itemID, "edit-1", 1, "docs/x", "docs/plan.md")
	factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)

	mustGit(t, fx.remote.work, "push", "origin", "--delete", "docs/x")
	replay := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	if got := replay["version"].(float64); got != 2 {
		t.Fatalf("the replay answered version %v, want the original 2", got)
	}
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "the first plan\n" {
		t.Fatalf("stored plan = %q, want the text the first call read", item.Draft.Plan)
	}
}

// TestUpdateReplayOfDifferentContentsIsStillAConflict proves the fix does not
// widen the replay rule: a request id already spent on one replacement is not
// reusable for another, even when its own source is unreadable.
func TestUpdateReplayOfDifferentContentsIsStillAConflict(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.proposal("create-1"))
	itemID, _ := created["itemId"].(string)
	factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, fx.sourcedUpdate(itemID, "edit-1", 1, "docs/x", "docs/plan.md"))

	mustGit(t, fx.remote.work, "push", "origin", "--delete", "docs/x")
	different := fx.sourcedUpdate(itemID, "edit-1", 1, "docs/x", "docs/plan.md")
	different["title"] = "A different plan set"
	if code := factoryToolErrorCode(t, fx.srv, fx.token, factoryToolUpdateDraft, different); code != factoryCodeConflict {
		t.Fatalf("a reused request id with new contents = %q, want %q", code, factoryCodeConflict)
	}
}

// TestRefreshRepeatAfterTheBranchMovesAgainReturnsTheOriginal proves a refresh
// is replayed by the request that asked for it: after the branch moves a second
// time, a repeat of the refresh answers the item the first refresh made rather
// than reading again and reporting a conflict.
func TestRefreshRepeatAfterTheBranchMovesAgainReturnsTheOriginal(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, fx.sourcedCreate("create-1", "docs/x", "docs/plan.md"))
	itemID, _ := created["itemId"].(string)

	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})
	args := fx.refreshUpdate(itemID, "refresh-1", 1)
	factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "the second plan\n" {
		t.Fatalf("refreshed plan = %q, want the text the branch now holds", item.Draft.Plan)
	}
	version := item.Version

	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "a third plan\n"})
	replay := factoryToolOK(t, fx.srv, fx.token, factoryToolUpdateDraft, args)
	if got := replay["version"].(float64); got != float64(version) {
		t.Fatalf("the replay answered version %v, want the original %d", got, version)
	}
	after, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Draft.Plan != "the second plan\n" {
		t.Fatalf("stored plan = %q, want the text the first refresh read", after.Draft.Plan)
	}
}

// TestSubmissionReplayAfterTheSourceIsGoneReturnsTheOriginal proves a plan of a
// submission is replayed by what it sent too: the call's drafts are answered
// after their branch is gone, and no second read happens.
func TestSubmissionReplayAfterTheSourceIsGoneReturnsTheOriginal(t *testing.T) {
	fx := newSourceReplayFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "implement the sourced plan\n"})

	plan := fx.submittedPlan("api", map[string]any{"config": fx.submitConfig()})
	delete(plan, "plan")
	plan["planSource"] = map[string]any{"ref": "docs/x", "path": "docs/plan.md"}
	args := fx.submitArgs("sourced-set", plan)

	first := submittedPlans(t, factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, args))
	if len(first) != 1 {
		t.Fatalf("the call answered %d plans, want 1", len(first))
	}
	itemID, _ := first[0]["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the submission answered no item: %v", first[0])
	}

	mustGit(t, fx.remote.work, "push", "origin", "--delete", "docs/x")
	again := submittedPlans(t, factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, args))
	if len(again) != 1 {
		t.Fatalf("the replay answered %d plans, want 1", len(again))
	}
	if got, _ := again[0]["itemId"].(string); got != itemID {
		t.Fatalf("the replay answered item %q, want the original %q", got, itemID)
	}
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "implement the sourced plan\n" {
		t.Fatalf("stored plan = %q, want the text the first call read", item.Draft.Plan)
	}
}
