package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// TestPlanNamesReadsPathsAndSymbols proves a plan's inline code spans naming a
// path or a symbol are read, each with its line and the heading above it.
func TestPlanNamesReadsPathsAndSymbols(t *testing.T) {
	plan := "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n" +
		"- `web/bridge/other.go:12`\n" +
		"- `factory_plan_check_test.go`\n" +
		"- `factoryPlanNames`\n" +
		"- `api.PlanCheck`\n" +
		"- `item.ItemID`\n"
	got := factoryPlanNames(plan)
	want := []factoryPlanName{
		{Kind: "path", Name: "web/bridge/factory_plan_check.go", Line: 3, Section: "Files"},
		{Kind: "path", Name: "web/bridge/other.go", Line: 4, Section: "Files"},
		{Kind: "path", Name: "factory_plan_check_test.go", Line: 5, Section: "Files"},
		{Kind: "symbol", Name: "factoryPlanNames", Line: 6, Section: "Files"},
		{Kind: "symbol", Name: "PlanCheck", Line: 7, Section: "Files"},
		{Kind: "symbol", Name: "ItemID", Line: 8, Section: "Files"},
	}
	if len(got) != len(want) {
		t.Fatalf("names = %+v, want %d names", got, len(want))
	}
	for n := range want {
		if got[n] != want[n] {
			t.Fatalf("name %d = %+v, want %+v", n, got[n], want[n])
		}
	}
}

// TestPlanNamesSkipsWhatThePlanAdds proves a name the plan declares in a fenced
// block, a path it marks as new and a test named outside Assumptions are left
// out: the plan says it adds them, so they are expected to be missing.
func TestPlanNamesSkipsWhatThePlanAdds(t *testing.T) {
	plan := "## Files\n" +
		"\n" +
		"- `web/bridge/added.go` (new)\n" +
		"- `declaredSymbol`\n" +
		"- `TestThatIsNotAssumed`\n" +
		"\n" +
		"```go\n" +
		"func declaredSymbol() {}\n" +
		"```\n"
	if got := factoryPlanNames(plan); len(got) != 0 {
		t.Fatalf("names = %+v, want none", got)
	}
}

// TestPlanNamesKeepsCallsToExistingCode proves "add a call to" a function still
// checks that function, while a name right after "Add" is the plan's own.
func TestPlanNamesKeepsCallsToExistingCode(t *testing.T) {
	plan := "## Files\n" +
		"\n" +
		"- add a call to `existingFunc`\n" +
		"- Add `secondFunc`\n"
	got := factoryPlanNames(plan)
	if len(got) != 1 || got[0].Name != "existingFunc" || got[0].Line != 3 {
		t.Fatalf("names = %+v, want only existingFunc on line 3", got)
	}
}

// TestPlanNamesKeepsAssumptions proves a test and a symbol the plan declares are
// checked under Assumptions: there a plan names what the base already has.
func TestPlanNamesKeepsAssumptions(t *testing.T) {
	plan := "## Assumptions\n" +
		"\n" +
		"- `TestPlanNamesKeepsAssumptions` passes\n" +
		"- `declaredHelper` exists\n" +
		"\n" +
		"```go\n" +
		"func declaredHelper() {}\n" +
		"```\n"
	got := factoryPlanNames(plan)
	if len(got) != 2 {
		t.Fatalf("names = %+v, want the test and declaredHelper", got)
	}
	if got[0].Name != "TestPlanNamesKeepsAssumptions" || got[1].Name != "declaredHelper" {
		t.Fatalf("names = %+v", got)
	}
	if got[0].Section != "Assumptions" || got[1].Section != "Assumptions" {
		t.Fatalf("sections = %q, %q", got[0].Section, got[1].Section)
	}
}

// TestPlanNamesSkipsProse proves words that are not names are left out: a bare
// word, a literal, a flag, a URL and a shell command.
func TestPlanNamesSkipsProse(t *testing.T) {
	plan := "## Files\n" +
		"\n" +
		"- `main` and `true`\n" +
		"- `--flag`\n" +
		"- `https://example.com/web/bridge`\n" +
		"- `go test ./web/bridge`\n"
	if got := factoryPlanNames(plan); len(got) != 0 {
		t.Fatalf("names = %+v, want none", got)
	}
}

// planCheckItem is a draft on repo-1 whose plan names what it is given.
func planCheckItem(plan string) FactoryItem {
	return FactoryItem{
		ID:    "item-1",
		Draft: FactoryCreate{Plan: plan, Config: FactoryConfig{RepoID: "repo-1"}},
	}
}

// TestPlanCheckFindsMissingNames proves a present path and function count as
// found, and a missing path and function are answered with their lines and
// sections.
func TestPlanCheckFindsMissingNames(t *testing.T) {
	fx := newSourceFixture(t)
	commit := fx.commit(t, "main", map[string]string{
		"web/bridge/factory_plan_check.go": "package bridge\n\nfunc factoryPlanNames() {}\n",
	})
	plan := "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n" +
		"- `factoryPlanNames`\n" +
		"- `web/bridge/missing.go`\n" +
		"- `missingFunc`\n"
	got, err := fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.ItemID != "item-1" || got.TargetBranch != "main" || got.Commit != commit {
		t.Fatalf("check = %+v, want item-1 on main at %s", got, commit)
	}
	if got.Checked != 4 || len(got.Missing) != 2 {
		t.Fatalf("check = %+v, want 4 checked and 2 missing", got)
	}
	if got.Missing[0].Kind != "path" || got.Missing[0].Name != "web/bridge/missing.go" ||
		got.Missing[0].Line != 5 || got.Missing[0].Section != "Files" {
		t.Fatalf("first missing = %+v", got.Missing[0])
	}
	if got.Missing[1].Kind != "symbol" || got.Missing[1].Name != "missingFunc" ||
		got.Missing[1].Line != 6 || got.Missing[1].Section != "Files" {
		t.Fatalf("second missing = %+v", got.Missing[1])
	}
}

// TestPlanCheckAcceptsPartOfAPath proves a file is found by its last two path
// parts, and is not found by a suffix that is not a path part of its own.
func TestPlanCheckAcceptsPartOfAPath(t *testing.T) {
	fx := newSourceFixture(t)
	fx.commit(t, "main", map[string]string{
		"web/bridge/factory_plan_check.go": "package bridge\n",
	})
	plan := "## Files\n" +
		"\n" +
		"- `bridge/factory_plan_check.go`\n"
	got, err := fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Checked != 1 || len(got.Missing) != 0 {
		t.Fatalf("check = %+v, want the path parts found", got)
	}
	plan = "## Files\n" +
		"\n" +
		"- `other_plan_check.go`\n"
	got, err = fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Checked != 1 || len(got.Missing) != 1 || got.Missing[0].Name != "other_plan_check.go" {
		t.Fatalf("check = %+v, want the end of a name not to match a file", got)
	}
}

// TestPlanCheckIgnoresDocuments proves a function named only in a document is
// not proof that the code has it.
func TestPlanCheckIgnoresDocuments(t *testing.T) {
	fx := newSourceFixture(t)
	fx.commit(t, "main", map[string]string{
		"docs/notes.md": "The plan names `factoryPlanDocFunction`.\n",
	})
	plan := "## Files\n" +
		"\n" +
		"- `factoryPlanDocFunction`\n"
	got, err := fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Checked != 1 || len(got.Missing) != 1 || got.Missing[0].Name != "factoryPlanDocFunction" {
		t.Fatalf("check = %+v, want the function missing", got)
	}
}

// TestPlanCheckFollowsTheBranch proves a name a moved main gained is found on
// the next check, which names the new commit.
func TestPlanCheckFollowsTheBranch(t *testing.T) {
	fx := newSourceFixture(t)
	first := fx.commit(t, "main", map[string]string{"web/bridge/a.go": "package bridge\n"})
	plan := "## Files\n" +
		"\n" +
		"- `laterFunc`\n"
	got, err := fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Commit != first || len(got.Missing) != 1 {
		t.Fatalf("check = %+v, want laterFunc missing at %s", got, first)
	}
	second := fx.commit(t, "main", map[string]string{
		"web/bridge/b.go": "package bridge\n\nfunc laterFunc() {}\n",
	})
	got, err = fx.api.PlanCheck(context.Background(), planCheckItem(plan))
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Commit != second || got.Commit == first {
		t.Fatalf("commit = %q, want the new head %s", got.Commit, second)
	}
	if len(got.Missing) != 0 {
		t.Fatalf("check = %+v, want laterFunc found", got)
	}
}

// TestPlanCheckUsesTheNewestApproval proves an approved plan is checked, not
// the draft that differs from it.
func TestPlanCheckUsesTheNewestApproval(t *testing.T) {
	fx := newSourceFixture(t)
	fx.commit(t, "main", map[string]string{
		"web/bridge/factory_plan_check.go": "package bridge\n",
	})
	config := FactoryConfig{RepoID: "repo-1"}
	item := FactoryItem{
		ID:    "item-1",
		Draft: FactoryCreate{Plan: "## Files\n\n- `web/bridge/draft_only.go`\n", Config: config},
		Approvals: []FactoryApproval{
			{Revision: 1, Plan: "## Files\n\n- `web/bridge/older.go`\n", Config: config},
			{Revision: 2, Plan: "## Files\n\n- `web/bridge/factory_plan_check.go`\n", Config: config},
		},
	}
	got, err := fx.api.PlanCheck(context.Background(), item)
	if err != nil {
		t.Fatalf("plan check: %v", err)
	}
	if got.Checked != 1 || len(got.Missing) != 0 {
		t.Fatalf("check = %+v, want the newest approval's plan checked", got)
	}
}

// TestPlanCheckUnknownRepository proves a configuration naming a repository the
// fleet does not hold is refused, and nothing panics.
func TestPlanCheckUnknownRepository(t *testing.T) {
	fx := newSourceFixture(t)
	plan := "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n"
	item := FactoryItem{
		ID:    "item-1",
		Draft: FactoryCreate{Plan: plan, Config: FactoryConfig{RepoID: "repo-unknown"}},
	}
	_, err := fx.api.PlanCheck(context.Background(), item)
	if err == nil {
		t.Fatal("a check on an unknown repository succeeded")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "config.repoId" {
		t.Fatalf("error = %v, want a refusal on config.repoId", err)
	}
	if errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("an unknown repository answered as not found: %v", err)
	}
}

// TestPlanCheckRoute proves the route answers an item's missing names with 200,
// and an unknown item with 404.
func TestPlanCheckRoute(t *testing.T) {
	fx := newSourceSubmitFixture(t)
	fx.remote.commit(t, "main", map[string]string{
		"web/bridge/factory_plan_check.go": "package bridge\n",
	})
	args := fx.proposal("plan-check-route")
	args["plan"] = "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n" +
		"- `missingFunc`\n"
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatalf("the create answered no item: %v", created)
	}

	resp := doReq(t, fx.srv, http.MethodGet, "/api/factory/items/"+itemID+"/plan-check", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("plan-check route answered %d %s", resp.Code, resp.Body.String())
	}
	var out contract.FactoryPlanCheck
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode plan check: %v\n%s", err, resp.Body.String())
	}
	if out.ItemID != itemID || out.TargetBranch != "main" || out.Commit == "" {
		t.Fatalf("plan check = %+v, want the item on main at a commit", out)
	}
	if out.Checked != 2 || len(out.Missing) != 1 || out.Missing[0].Name != "missingFunc" {
		t.Fatalf("plan check = %+v, want missingFunc reported missing", out)
	}

	missing := doReq(t, fx.srv, http.MethodGet, "/api/factory/items/unknown-item/plan-check", nil, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown item answered %d %s", missing.Code, missing.Body.String())
	}
	if !strings.Contains(missing.Body.String(), "unknown factory item") {
		t.Fatalf("unknown item body = %s", missing.Body.String())
	}
}

// TestCreateDraftReportsPlanCheck proves the create_draft answer carries the
// plan check, and a repository whose mirror cannot be read still creates the
// draft with no check in the answer.
func TestCreateDraftReportsPlanCheck(t *testing.T) {
	fx := newSourceSubmitFixture(t)
	commit := fx.remote.commit(t, "main", map[string]string{
		"web/bridge/factory_plan_check.go": "package bridge\n",
	})
	args := fx.proposal("plan-check-create")
	args["plan"] = "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n" +
		"- `missingFunc`\n"
	created := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	check, ok := created["planCheck"].(map[string]any)
	if !ok {
		t.Fatalf("the answer carried no planCheck: %v", created)
	}
	if check["commit"] != commit || check["checked"] != float64(2) {
		t.Fatalf("planCheck = %v, want checked 2 at %s", check, commit)
	}
	missing, _ := check["missing"].([]any)
	if len(missing) != 1 {
		t.Fatalf("planCheck missing = %v, want one name", check["missing"])
	}
	first, _ := missing[0].(map[string]any)
	if first["name"] != "missingFunc" || first["kind"] != "symbol" {
		t.Fatalf("planCheck missing = %v, want missingFunc an absent symbol", missing)
	}

	// A repository whose mirror cannot be read still stores the draft, and the
	// answer simply carries no planCheck.
	if err := fx.fleet.ws.PutRepo(Repo{
		ID: "repo-1", URL: "/nonexistent/marshal-plan-check-repo.git", Branch: "main",
		OwnerID: DefaultOwnerID, Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	args = fx.proposal("plan-check-unreadable")
	args["plan"] = "## Files\n" +
		"\n" +
		"- `web/bridge/factory_plan_check.go`\n"
	unread := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
	if unread["itemId"] == "" {
		t.Fatalf("the draft was not created: %v", unread)
	}
	if _, present := unread["planCheck"]; present {
		t.Fatalf("the answer carried a planCheck for an unreadable mirror: %v", unread)
	}
}
