package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// newThreadReadyFixture is a thread with a real factory journal, one project,
// a thread credential and a repository that cannot be reached (so a plan check
// fails fast and the card says it was unchecked).
func newThreadReadyFixture(t *testing.T) *threadAccessFixture {
	t.Helper()
	fx := newThreadAccessFixture(t)
	if err := fx.fleet.ws.PutRepo(Repo{
		ID:      "repo-1",
		URL:     filepath.Join(t.TempDir(), "missing.git"),
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "github",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatalf("put repo: %v", err)
	}
	return fx
}

func threadReadyPlanConfig() map[string]any {
	return map[string]any{
		"repoId":                   "repo-1",
		"targetBranch":             "main",
		"native":                   true,
		"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
		"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
		"noRequiredCIAcknowledged": true,
	}
}

func (fx *threadAccessFixture) saveReadyDoc(t *testing.T, token, kind, title, text string, order int) string {
	t.Helper()
	args := map[string]any{"kind": kind, "title": title, "text": text}
	if kind == "plan" {
		args["order"] = order
	}
	return fx.saveDocument(t, token, args)
}

func readyPlan(doc, key string, extra map[string]any) map[string]any {
	plan := map[string]any{
		"document": doc,
		"key":      key,
		"config":   threadReadyPlanConfig(),
	}
	for k, v := range extra {
		plan[k] = v
	}
	return plan
}

// clearPending drops a thread's waiting first message so its state is the card's.
// It repeats until the thread settles: a background delivery may already have
// started the child and dispatched the turn, whose end records "bridge: child
// stopped" after the failure was cleared.
func (fx *threadAccessFixture) clearPending(t *testing.T, rec threadRecord) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatalf("thread %s did not settle after stopping its child", rec.ID)
		}
		// Hold the thread's lock while stopping the child, clearing the failure
		// and dropping the waiting message: an in-flight delivery would
		// otherwise record "bridge: child stopped" after the failure was
		// cleared.
		release := fx.threads().lockThread(rec.ID)
		if pc := fx.fleet.projectChild(fx.threads().store.WorkDir(rec.ID)); pc != nil {
			pc.stop()
			fx.fleet.forgetProjectChild(pc)
		}
		if _, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
			if r.Failure == "" {
				return false
			}
			r.Failure = ""
			return true
		}); err != nil {
			release()
			t.Fatalf("clear failure: %v", err)
		}
		msg, ok, err := fx.threads().store.Pending(rec.ID)
		if err != nil {
			release()
			t.Fatalf("pending: %v", err)
		}
		if ok {
			if err := fx.threads().store.DropPending(rec.ID, msg.RequestID); err != nil {
				release()
				t.Fatalf("drop pending: %v", err)
			}
		}
		release()
		settled, err := fx.threads().store.Get(rec.ID)
		if err != nil {
			t.Fatalf("thread record: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
		after, err := fx.threads().store.Get(rec.ID)
		if err != nil {
			t.Fatalf("thread record: %v", err)
		}
		_, pending, perr := fx.threads().store.Pending(rec.ID)
		if perr != nil {
			t.Fatalf("pending: %v", perr)
		}
		if after.Failure == "" && after.Revision == settled.Revision && !pending {
			return
		}
	}
}

// threadReadyCard makes a card and answers it.
func (fx *threadAccessFixture) makeReadyCard(t *testing.T, token, title string, plans ...map[string]any) map[string]any {
	t.Helper()
	return fx.ok(t, token, threadToolReady, map[string]any{"title": title, "plans": plans})
}

func TestThreadReadyMakesACard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)

	result := fx.makeReadyCard(t, token, "Add the thing",
		readyPlan(plan1, "one", nil),
		readyPlan(plan2, "two", map[string]any{"needs": []string{"key:one"}}),
	)
	card, _ := result["card"].(map[string]any)
	if card == nil || card["id"] == "" {
		t.Fatalf("thread_ready result = %v, want a card", result)
	}
	if msg, _ := result["message"].(string); msg != "The card is shown. Say in one line what it holds, and stop." {
		t.Fatalf("message = %q", msg)
	}
	plans, _ := card["plans"].([]any)
	if len(plans) != 2 {
		t.Fatalf("card plans = %v, want 2", card["plans"])
	}
	first, _ := plans[0].(map[string]any)
	second, _ := plans[1].(map[string]any)
	if first["key"] != "one" || second["key"] != "two" {
		t.Fatalf("plan order = %v, %v", first["key"], second["key"])
	}
	if first["documentId"] != plan1 || second["documentId"] != plan2 {
		t.Fatalf("document ids = %v, %v", first["documentId"], second["documentId"])
	}
	if first["sha256"] == "" || second["sha256"] == "" {
		t.Fatalf("plan hashes missing: %v", plans)
	}
	if first["projectId"] != fx.projectID {
		t.Fatalf("project id = %v, want %s", first["projectId"], fx.projectID)
	}
	config, _ := first["config"].(map[string]any)
	if config["repoId"] != "repo-1" {
		t.Fatalf("resolved config = %v", config)
	}
	needs, _ := second["needs"].([]any)
	if len(needs) != 1 || needs[0] != "key:one" {
		t.Fatalf("second needs = %v", second["needs"])
	}
	spec, _ := card["spec"].(map[string]any)
	if spec == nil || spec["id"] != specID {
		t.Fatalf("card spec = %v, want %s", card["spec"], specID)
	}
	if fp, _ := card["fingerprint"].(string); fp == "" {
		t.Fatal("card has no fingerprint")
	}

	// The thread view carries the card and says plans are ready.
	fx.clearPending(t, rec)
	resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
	var view contract.Thread
	decodeBody(t, resp, &view)
	if view.Ready == nil || view.Ready.ID != card["id"] {
		t.Fatalf("thread ready = %+v", view.Ready)
	}
	if view.State != contract.ThreadPlansReady || view.Line != "2 plans ready for you" {
		t.Fatalf("thread state = %q %q", view.State, view.Line)
	}
}

func TestThreadReadyRefusals(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	_ = specID

	good := fx.makeReadyCard(t, token, "Good", readyPlan(plan1, "one", nil))
	goodCard, _ := good["card"].(map[string]any)
	goodID, _ := goodCard["id"].(string)

	cases := []struct {
		name  string
		plans []map[string]any
		want  string
	}{
		{"no plans", nil, "at least one plan"},
		{"unknown document", []map[string]any{readyPlan("no-such", "one", nil)}, "not in this thread"},
		{"a spec as a plan", []map[string]any{readyPlan(specID, "one", nil)}, "not a plan"},
		{"same document twice", []map[string]any{
			readyPlan(plan1, "one", nil), readyPlan(plan1, "two", nil),
		}, "already names"},
		{"forward key need", []map[string]any{
			readyPlan(plan1, "one", map[string]any{"needs": []string{"key:two"}}),
			readyPlan(plan2, "two", nil),
		}, "earlier plan"},
		{"forward bare key need", []map[string]any{
			readyPlan(plan1, "one", map[string]any{"needs": []string{"two"}}),
			readyPlan(plan2, "two", nil),
		}, "earlier plan"},
		{"unsettled checks", []map[string]any{{
			"document": plan1, "key": "one",
			"config": map[string]any{
				"repoId": "repo-1", "targetBranch": "main", "native": true,
				"implementerRouting": json.RawMessage(`{"model":"test/model"}`),
				"reviewerRouting":    json.RawMessage(`{"model":"test/model"}`),
			},
		}}, "expected CI checks"},
		{"bad config", []map[string]any{{
			"document": plan1, "key": "one",
			"config": map[string]any{
				"repoId": "missing-repo", "targetBranch": "main", "native": true,
				"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
				"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
				"noRequiredCIAcknowledged": true,
			},
		}}, "Plan \"one\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code := factoryToolErrorCode(t, fx.srv, token, threadToolReady, map[string]any{
				"title": "Bad", "plans": tc.plans,
			})
			if code == "" {
				t.Fatalf("%s: the card was not refused", tc.name)
			}
		})
	}

	// Two wrong plans are both named in one answer.
	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Bad",
		"plans": []map[string]any{
			readyPlan("no-such-one", "one", nil),
			readyPlan("no-such-two", "two", nil),
		},
	})
	if !strings.Contains(failure, "one") || !strings.Contains(failure, "two") {
		t.Fatalf("failure names both plans? %q", failure)
	}

	// A project that denies Marshal createDraft gets no card.
	fx.setDefault(t, MarshalFactoryAccess{Read: boolPtr(true), CreateDraft: boolPtr(false)})
	if code := factoryToolErrorCode(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Denied", "plans": []map[string]any{readyPlan(plan2, "two", nil)},
	}); code == "" {
		t.Fatal("a denied project accepted a card")
	}
	fx.setDefault(t, MarshalFactoryAccess{Read: boolPtr(true), CreateDraft: boolPtr(true)})

	// The earlier card is untouched by every refusal.
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("ready after refusals = (%v, %v)", ok, err)
	}
	if stored.Card.ID != goodID {
		t.Fatalf("card was replaced: %s, want %s", stored.Card.ID, goodID)
	}
}

func TestThreadReadyRefusesADocumentWithAnItem(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	created := fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "create-1", map[string]any{
		"planDocument": plan1, "spec": "the spec",
	}))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatal("create made no item")
	}
	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Card", "plans": []map[string]any{readyPlan(plan1, "one", nil)},
	})
	if !strings.Contains(failure, itemID) || !strings.Contains(failure, "factory_update_draft") {
		t.Fatalf("refusal = %q, want the item id and factory_update_draft", failure)
	}
}

func TestThreadReadyReplacesAnOpenCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)

	first := fx.makeReadyCard(t, token, "First", readyPlan(plan1, "one", nil))
	firstCard, _ := first["card"].(map[string]any)
	firstID, _ := firstCard["id"].(string)
	second := fx.makeReadyCard(t, token, "Second", readyPlan(plan2, "two", nil))
	secondCard, _ := second["card"].(map[string]any)
	secondID, _ := secondCard["id"].(string)
	if firstID == secondID {
		t.Fatalf("replacement reused the card id %s", firstID)
	}
	// The old card is gone.
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+firstID+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: "x"}, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("old card press = %d %s, want 404", resp.Code, resp.Body.String())
	}
}

func TestThreadReadyWithoutASpec(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	result := fx.makeReadyCard(t, token, "No spec", readyPlan(plan1, "one", nil))
	card, _ := result["card"].(map[string]any)
	if card["spec"] != nil {
		t.Fatalf("card spec = %v, want nil", card["spec"])
	}
}

func TestThreadReadyIsNotForOthers(t *testing.T) {
	// thread_ready is not offered to any other tool list.
	for _, def := range mcpToolDefinitions() {
		if def["name"] == threadToolReady {
			t.Fatal("thread_ready is in the general tool list")
		}
	}
	for _, def := range factoryMCPToolDefinitions() {
		if def["name"] == threadToolReady {
			t.Fatal("thread_ready is in the factory tool list")
		}
	}
	offered := false
	for _, def := range threadMCPToolDefinitions() {
		if def["name"] == threadToolReady {
			offered = true
		}
	}
	if !offered {
		t.Fatal("thread_ready is not offered to a thread")
	}

}

func TestCreateDraftMarksItsDocument(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	created := fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "mark-1", map[string]any{
		"planDocument": plan1, "spec": "the spec",
	}))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatal("create made no item")
	}
	docs := fx.ok(t, token, threadToolDocuments, map[string]any{})
	raw, _ := json.Marshal(docs)
	var list contract.ThreadDocuments
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("documents = %v", docs)
	}
	if len(list.Documents) != 1 || list.Documents[0].ItemID != itemID {
		t.Fatalf("document itemId = %+v, want %s", list.Documents, itemID)
	}
}

// TestCreateDraftClearsAPendingPlanDocument checks that a dry run, a refused
// create and a plain create leave no plan document behind for the next draft.
func TestCreateDraftClearsAPendingPlanDocument(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)

	// A dry run names the plan document but writes nothing.
	fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "dry-1", map[string]any{
		"planDocument": plan1, "spec": "the spec", "dryRun": true,
	}))
	// A refused create names a plan document and fails.
	if code := factoryToolErrorCode(t, fx.srv, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "bad-1", map[string]any{
		"planDocument": plan1, "spec": "the spec",
		"config": map[string]any{
			"repoId": "missing-repo", "targetBranch": "main", "native": true,
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCIAcknowledged": true,
		},
	})); code == "" {
		t.Fatal("the bad create succeeded")
	}
	// A plain create with inline plan text must not record itself on plan 1.
	created := fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "plain-1", map[string]any{
		"plan": "an inline plan", "spec": "the spec",
	}))
	if itemID, _ := created["itemId"].(string); itemID == "" {
		t.Fatal("the plain create made no item")
	}
	docs := fx.ok(t, token, threadToolDocuments, map[string]any{})
	raw, _ := json.Marshal(docs)
	var list contract.ThreadDocuments
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("documents = %v", docs)
	}
	if len(list.Documents) != 2 {
		t.Fatalf("documents = %d, want 2", len(list.Documents))
	}
	for _, doc := range list.Documents {
		if doc.ItemID != "" {
			t.Fatalf("document %s was linked to item %q by a draft it made no plan document for", doc.ID, doc.ItemID)
		}
	}
	// The dry run's and the refused create's plan documents are still free for
	// a card: neither was recorded on plan 2 either.
	if _, _, err := fx.threads().store.Document(rec.ID, plan2, 0); err != nil {
		t.Fatal(err)
	}
}

// TestThreadReadyMissingNames checks the plan check's missing names and the
// plans they are dropped for.
func TestThreadReadyMissingNames(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git not installed")
	}
	src := newSourceFixtureFor(t)
	fx := newThreadAccessFixture(t)
	if err := fx.fleet.ws.PutRepo(Repo{
		ID: "repo-1", URL: src.bare, Branch: "main", OwnerID: DefaultOwnerID,
		Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	src.commit(t, "main", map[string]string{
		"web/bridge/present.go": "package bridge\n\nfunc existingFunc() {}\n",
	})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	_ = specID
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1",
		"## Files\n\n- `web/bridge/present.go`\n- `existingFunc`\n- `web/bridge/missing_a.go`\n- `laterFunc` is added here\n", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2",
		"## Files\n\n- `laterFunc`\n- `web/bridge/missing_b.go`\n", 2)
	plan3 := fx.saveReadyDoc(t, token, "plan", "Plan 3",
		"## Files\n\n- `laterFunc`\n", 3)

	result := fx.makeReadyCard(t, token, "Missing", readyPlan(plan1, "one", nil),
		readyPlan(plan2, "two", map[string]any{"needs": []string{"key:one"}}),
		readyPlan(plan3, "three", nil))
	card, _ := result["card"].(map[string]any)
	plans, _ := card["plans"].([]any)
	if len(plans) != 3 {
		t.Fatalf("plans = %v", card["plans"])
	}
	missingOf := func(plan map[string]any) []string {
		raw, _ := json.Marshal(plan["missing"])
		var names []contract.FactoryPlanCheckName
		_ = json.Unmarshal(raw, &names)
		out := []string{}
		for _, n := range names {
			out = append(out, n.Name)
		}
		return out
	}
	p1, _ := plans[0].(map[string]any)
	p2, _ := plans[1].(map[string]any)
	p3, _ := plans[2].(map[string]any)
	if got := missingOf(p1); strings.Join(got, ",") != "web/bridge/missing_a.go,laterFunc" {
		t.Fatalf("plan 1 missing = %v, want missing_a.go and laterFunc", got)
	}
	if got := missingOf(p2); strings.Join(got, ",") != "web/bridge/missing_b.go" {
		t.Fatalf("plan 2 missing = %v, want only missing_b.go (laterFunc is added by its need)", got)
	}
	if got := missingOf(p3); strings.Join(got, ",") != "laterFunc" {
		t.Fatalf("plan 3 missing = %v, want laterFunc (it does not need plan 1)", got)
	}
}

// TestThreadReadyTakesABareKey: a plan's key names another plan of the card with
// or without the "key:" prefix, in needs and in not-alongside alike, and the card
// and its stored arguments hold the prefixed form everywhere.
func TestThreadReadyTakesABareKey(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)

	result := fx.makeReadyCard(t, token, "Bare key",
		readyPlan(plan1, "one", nil),
		readyPlan(plan2, "two", map[string]any{"needs": []string{"one"}, "notAlongside": []string{"one"}}),
	)
	card, _ := result["card"].(map[string]any)
	plans, _ := card["plans"].([]any)
	if len(plans) != 2 {
		t.Fatalf("card plans = %v, want 2", card["plans"])
	}
	second, _ := plans[1].(map[string]any)
	needs, _ := second["needs"].([]any)
	if len(needs) != 1 || needs[0] != "key:one" {
		t.Fatalf("second needs = %v, want key:one", second["needs"])
	}
	alongside, _ := second["notAlongside"].([]any)
	if len(alongside) != 1 || alongside[0] != "key:one" {
		t.Fatalf("second notAlongside = %v, want key:one", second["notAlongside"])
	}

	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("stored card = (%v, %v)", ok, err)
	}
	if len(stored.Args) != 2 {
		t.Fatalf("stored args = %+v, want 2", stored.Args)
	}
	if got := stored.Args[1].Needs; len(got) != 1 || got[0] != "key:one" {
		t.Fatalf("stored needs = %v, want key:one", got)
	}
	if got := stored.Args[1].NotAlongside; len(got) != 1 || got[0] != "key:one" {
		t.Fatalf("stored notAlongside = %v, want key:one", got)
	}
}

// TestThreadReadyNamesAnUnknownEdge: a need that names no plan of the card and no
// item of the plan's project is refused, naming the plan and the edge.
func TestThreadReadyNamesAnUnknownEdge(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Bad",
		"plans": []map[string]any{readyPlan(plan1, "one", map[string]any{"needs": []string{"nothing"}})},
	})
	if !strings.Contains(failure, `Plan "one"`) || !strings.Contains(failure, `"nothing"`) {
		t.Fatalf("refusal = %q, want the plan's key and the unknown edge", failure)
	}
	if !strings.Contains(failure, "not a plan on this card or a work item of this project") {
		t.Fatalf("refusal = %q, want the unknown-edge sentence", failure)
	}
}

// TestThreadReadyHidesAnotherProjectsItem: an edge on an item of a project the
// thread does not have gets the same sentence as an edge on a name nothing
// holds, so the refusal says nothing about the other project's items.
func TestThreadReadyHidesAnotherProjectsItem(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	otherDoc := fx.saveReadyDoc(t, token, "plan", "Other", "do the other thing", 1)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 2)

	created := fx.ok(t, token, factoryToolCreateDraft, threadTestProposal(fx.projectID, "other-item", map[string]any{
		"planDocument": otherDoc, "spec": "the spec",
	}))
	itemID, _ := created["itemId"].(string)
	if itemID == "" {
		t.Fatal("create made no item")
	}
	item, err := fx.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Update(item.ID, "move-item", item.Version, json.RawMessage(`{"move":true}`), func(dst *FactoryItem) error {
		dst.ProjectRoot = filepath.Join(t.TempDir(), "other-project")
		return nil
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	unknown := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Bad",
		"plans": []map[string]any{readyPlan(plan1, "one", map[string]any{"needs": []string{"nothing"}})},
	})
	hidden := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Bad",
		"plans": []map[string]any{readyPlan(plan1, "one", map[string]any{"needs": []string{itemID}})},
	})
	const sentence = "which is not a plan on this card or a work item of this project"
	if !strings.Contains(unknown, `needs "nothing", `+sentence) {
		t.Fatalf("unknown edge refusal = %q", unknown)
	}
	if !strings.Contains(hidden, fmt.Sprintf("needs %q, %s", itemID, sentence)) {
		t.Fatalf("other-project item refusal = %q, want the same sentence as an unknown edge", hidden)
	}
}

func threadReadyFailureText(t *testing.T, srv *Server, token, tool string, args any) string {
	t.Helper()
	reply, value := runFactoryTool(t, srv, token, tool, args)
	if !reply.IsError {
		t.Fatalf("%s: succeeded, want a domain failure: %v", tool, value)
	}
	msg, _ := value["message"].(string)
	return msg
}

func TestThreadReadyStates(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	_ = specID
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	fx.makeReadyCard(t, token, "Two", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	fx.clearPending(t, rec)

	viewOf := func() contract.Thread {
		t.Helper()
		resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID, nil, nil)
		var view contract.Thread
		decodeBody(t, resp, &view)
		return view
	}
	if view := viewOf(); view.State != contract.ThreadPlansReady || view.Line != "2 plans ready for you" {
		t.Fatalf("open = %q %q", view.State, view.Line)
	}
	// A changed plan makes the card changed.
	if _, err := fx.threads().store.SaveDocument(rec.ID, plan1, contract.ThreadPlan, "Plan 1", "changed", 1, 1); err != nil {
		t.Fatal(err)
	}
	if view := viewOf(); view.State != contract.ThreadPlansReady || view.Line != "The plans changed since they were shown" {
		t.Fatalf("changed = %q %q", view.State, view.Line)
	}
	if view := viewOf(); view.Ready == nil || view.Ready.State != contract.ThreadReadyChanged {
		t.Fatalf("card state = %+v", view.Ready)
	}
	// A partly submitted card says so, and thread_ready is refused while it is.
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	stored.Card.Press = contract.ThreadPressDrafts
	stored.Card.PressedBy = &contract.Actor{Kind: ActorOwner}
	stored.Card.Plans[0].ItemID = "item-x"
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	if view := viewOf(); view.State != contract.ThreadPlansReady || view.Line != "1 of 2 plans submitted" {
		t.Fatalf("partial = %q %q", view.State, view.Line)
	}
	msg := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Again", "plans": []map[string]any{readyPlan(plan2, "two", nil)},
	})
	if !strings.Contains(msg, "last press is not finished") {
		t.Fatalf("partial refusal = %q", msg)
	}
	// A done drafts card is idle and says what was created.
	stored.Card.Plans[1].ItemID = "item-y"
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	if view := viewOf(); view.State != contract.ThreadIdle || view.Line != "Created 2 drafts" {
		t.Fatalf("done drafts = %q %q", view.State, view.Line)
	}
}

func TestThreadReadyListStartsNothing(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	fx.makeReadyCard(t, token, "Card", readyPlan(plan1, "one", nil))
	fx.clearPending(t, rec)
	resp := doReq(t, fx.srv, http.MethodGet, "/api/threads", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET /api/threads = %d %s", resp.Code, resp.Body.String())
	}
	if pc := fx.fleet.projectChild(fx.threads().store.WorkDir(rec.ID)); pc != nil {
		t.Fatalf("listing started a child: %+v", pc)
	}
}

func TestThreadReadyWaitsForTheThreadLock(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	raw, err := json.Marshal(threadReadyPlanConfig())
	if err != nil {
		t.Fatal(err)
	}

	release := fx.threads().lockThread(rec.ID)
	done := make(chan error, 1)
	go func() {
		_, err := fx.srv.threadReadyMake(context.Background(), rec, "Card", []threadReadyPlanArgs{{
			Document: plan1,
			Key:      "one",
			Config:   raw,
		}})
		done <- err
	}()
	select {
	case err := <-done:
		release()
		t.Fatalf("thread_ready ran while the thread was locked: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("thread_ready: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("thread_ready did not finish after the lock was released")
	}
}

func TestAnUnrelatedSettingLeavesTheCardOpen(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok || stored.Resolved[fx.projectID] == "" {
		t.Fatalf("card record = (%+v, %v, %v), want a resolved digest", stored, ok, err)
	}
	// A budget the plans do not use moves the settings file.
	fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		Escalation: &FactoryEscalation{Rounds: 3},
	}})
	view := fx.srv.threadReadyView(rec)
	if view == nil || view.ID != cardID {
		t.Fatalf("card view = %+v, want %s", view, cardID)
	}
	if view.State != contract.ThreadReadyOpen {
		t.Fatalf("card state = %q, want open (changed = %v)", view.State, view.Changed)
	}
	for _, name := range view.Changed {
		if name == "settings" {
			t.Fatalf("an unrelated setting named settings as changed: %v", view.Changed)
		}
	}
}

func TestAChangedReviewerChangesTheCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	fx.reportSubagents(t, true, true, "", 2, "digest-1")
	fx.putSubagentDefaults(t, &FactoryDefaults{
		ReviewerSubagents: &FactorySubagentOverrides{Model: factoryTestString("prov/one")},
	})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.makeTwoPlanCard(t, rec, token)

	fx.putSubagentDefaults(t, &FactoryDefaults{
		ReviewerSubagents: &FactorySubagentOverrides{Model: factoryTestString("prov/two")},
	})
	view := fx.srv.threadReadyView(rec)
	if view == nil || view.State != contract.ThreadReadyChanged {
		t.Fatalf("card after the reviewer changed = %+v, want changed", view)
	}
	namedSettings := false
	for _, name := range view.Changed {
		if name == "settings" {
			namedSettings = true
		}
	}
	if !namedSettings {
		t.Fatalf("changed = %v, want settings", view.Changed)
	}
}

func TestAChangedCheckProfileChangesTheCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	catalog := "sha256:catalog-one"
	fx.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "host/verification_profiles" {
			return verificationProfileResult(fx.root, "sha256:profile-one", catalog), nil, true
		}
		return nil, nil, false
	}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.makeTwoPlanCard(t, rec, token)

	catalog = "sha256:catalog-two"
	view := fx.srv.threadReadyView(rec)
	if view == nil || view.State != contract.ThreadReadyChanged {
		t.Fatalf("card after the check profile changed = %+v, want changed", view)
	}
	namedSettings := false
	for _, name := range view.Changed {
		if name == "settings" {
			namedSettings = true
		}
	}
	if !namedSettings {
		t.Fatalf("changed = %v, want settings", view.Changed)
	}
}

func TestAnOlderCardIsStillComparedByVersion(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.makeTwoPlanCard(t, rec, token)

	stored, _, err := fx.threads().store.Ready(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A card recorded before Resolved existed has none.
	stored.Resolved = nil
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		Escalation: &FactoryEscalation{Rounds: 3},
	}})
	view := fx.srv.threadReadyView(rec)
	if view == nil || view.State != contract.ThreadReadyChanged {
		t.Fatalf("older card after settings moved = %+v, want changed by version", view)
	}
}

// TestThreadReadyFillsTheOnlyRepository: a plan that states only its routes and
// the checks choice gets the project's registered repository, that repository's
// default branch and native, in the card and in the arguments the press keeps.
func TestThreadReadyFillsTheOnlyRepository(t *testing.T) {
	fx := newThreadReadyFixture(t)
	fx.putSettings(t, fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	result := fx.makeReadyCard(t, token, "Filled", map[string]any{
		"document": plan1,
		"key":      "one",
		"config": map[string]any{
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCIAcknowledged": true,
		},
	})
	card, _ := result["card"].(map[string]any)
	plans, _ := card["plans"].([]any)
	if len(plans) != 1 {
		t.Fatalf("card plans = %v, want 1", card["plans"])
	}
	config, _ := plans[0].(map[string]any)["config"].(map[string]any)
	if config["repoId"] != "repo-1" || config["targetBranch"] != "main" || config["native"] != true {
		t.Fatalf("filled config = %v, want repo-1, main and native", config)
	}
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("stored card = (%v, %v)", ok, err)
	}
	var argsConfig FactoryConfig
	if err := json.Unmarshal(stored.Args[0].Config, &argsConfig); err != nil {
		t.Fatalf("stored args config: %v", err)
	}
	if argsConfig.RepoID != "repo-1" || argsConfig.TargetBranch != "main" || !argsConfig.Native {
		t.Fatalf("stored args config = %+v, want repo-1, main and native", argsConfig)
	}
}

// TestThreadReadyKeepsAStatedWorkspace: a plan that states a workspace keeps it
// and native is never set beside it. The fixture has no such workspace to
// resolve, so preflight refuses it as unavailable — never as the cross-source
// native/workspace conflict a filled native would cause.
func TestThreadReadyKeepsAStatedWorkspace(t *testing.T) {
	fx := newThreadReadyFixture(t)
	fx.putSettings(t, fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	config := threadReadyPlanConfig()
	config["workspace"] = "example"
	config["native"] = false
	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Workspace",
		"plans": []map[string]any{readyPlan(plan1, "one", map[string]any{"config": config})},
	})
	if strings.Contains(failure, "mutually exclusive") {
		t.Fatalf("refusal = %q, want no native/workspace conflict", failure)
	}
	if !strings.Contains(failure, "workspace unavailable") {
		t.Fatalf("refusal = %q, want the stated workspace refused as unavailable", failure)
	}
}

// TestThreadReadyKeepsAProjectWorkspace: a project that states a workspace at
// either precedence level keeps it, and the card does not fill native beside
// it. The fixture has no such workspace to resolve, so preflight refuses it as
// unavailable — never as the cross-source native/workspace conflict.
func TestThreadReadyKeepsAProjectWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings func() ProjectSettings
	}{
		{"factory default workspace", func() ProjectSettings {
			return ProjectSettings{
				Intake: ProjectIntake{RepoID: "repo-1"},
				FactoryDefaults: &FactoryDefaults{
					Workspace:          "repo:mine",
					ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
					ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
					ExpectedChecks:     []FactoryCheckKey{{Kind: "commit_status", Name: "gate"}},
				},
			}
		}},
		{"project agent workspace", func() ProjectSettings {
			return ProjectSettings{
				Intake:    ProjectIntake{RepoID: "repo-1"},
				Workspace: "repo:mine",
				FactoryDefaults: &FactoryDefaults{
					ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
					ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
					ExpectedChecks:     []FactoryCheckKey{{Kind: "commit_status", Name: "gate"}},
				},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newThreadReadyFixture(t)
			fx.putSettings(t, fx.root, tc.settings())
			rec := fx.newThread(fx.projectID)
			token := fx.enroll(t, rec)
			plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

			failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
				"title": "Workspace",
				"plans": []map[string]any{{"document": plan1, "key": "one"}},
			})
			if strings.Contains(failure, "mutually exclusive") {
				t.Fatalf("refusal = %q, want no native/workspace conflict", failure)
			}
			if !strings.Contains(failure, "workspace") {
				t.Fatalf("refusal = %q, want the project's workspace reached preflight", failure)
			}
		})
	}
}

// TestThreadReadyDoesNotGuessBetweenRepositories: a project that names no
// repository, with two registered on the host and none stated in the plan, is
// refused naming config.repoId rather than guessing one of them.
func TestThreadReadyDoesNotGuessBetweenRepositories(t *testing.T) {
	fx := newThreadReadyFixture(t)
	if err := fx.fleet.ws.PutRepo(Repo{
		ID:      "repo-2",
		URL:     filepath.Join(t.TempDir(), "other.git"),
		Branch:  "develop",
		OwnerID: DefaultOwnerID,
		Forge:   "github",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Ambiguous",
		"plans": []map[string]any{{
			"document": plan1,
			"key":      "one",
			"config": map[string]any{
				"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
				"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
				"noRequiredCIAcknowledged": true,
			},
		}},
	})
	if !strings.Contains(failure, "config.repoId") {
		t.Fatalf("refusal = %q, want config.repoId named", failure)
	}
}

// TestThreadReadyListsEverythingMissing: a card whose plans state no configuration
// and a project with no defaults is refused once, naming every setting each plan
// lacks, and the settings advice appears once.
func TestThreadReadyListsEverythingMissing(t *testing.T) {
	fx := newThreadReadyFixture(t)
	fx.putSettings(t, fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)

	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Missing",
		"plans": []map[string]any{
			{"document": plan1, "key": "one"},
			{"document": plan2, "key": "two"},
		},
	})
	const needs = "still needs: an implementer model (config.implementerRouting), a reviewer model (config.reviewerRouting), the expected checks (config.expectedChecks)."
	for _, key := range []string{"one", "two"} {
		if !strings.Contains(failure, fmt.Sprintf("Plan %q %s", key, needs)) {
			t.Fatalf("refusal = %q, want what Plan %q needs", failure, key)
		}
	}
	if got := strings.Count(failure, "Ask the person which to use."); got != 1 {
		t.Fatalf("the settings line appears %d times, want once: %q", got, failure)
	}
}

// TestThreadReadyUsesProjectDefaults: a plan that states no configuration is made
// when the project's defaults supply an implementer pool, a reviewer route and
// the expected checks.
func TestThreadReadyUsesProjectDefaults(t *testing.T) {
	fx := newThreadReadyFixture(t)
	if _, _, err := fx.store.PutHostSettings(FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "test/model"}},
		}},
	}, ""); err != nil {
		t.Fatal(err)
	}
	fx.putSettings(t, fx.root, ProjectSettings{
		Intake: ProjectIntake{RepoID: "repo-1"},
		FactoryDefaults: &FactoryDefaults{
			ImplementerPool: "pilot",
			ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
			ExpectedChecks:  []FactoryCheckKey{{Kind: "commit_status", Name: "gate"}},
		},
	})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	result := fx.makeReadyCard(t, token, "Defaults", map[string]any{"document": plan1, "key": "one"})
	card, _ := result["card"].(map[string]any)
	plans, _ := card["plans"].([]any)
	if len(plans) != 1 {
		t.Fatalf("card plans = %v, want 1", card["plans"])
	}
	config, _ := plans[0].(map[string]any)["config"].(map[string]any)
	if config["repoId"] != "repo-1" || config["implementerPool"] != "pilot" || config["native"] != true {
		t.Fatalf("resolved config = %v, want repo-1, the pilot pool and native", config)
	}
	if checks, _ := config["expectedChecks"].([]any); len(checks) != 1 {
		t.Fatalf("expectedChecks = %v, want the project's one check", config["expectedChecks"])
	}
}
