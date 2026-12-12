package bridge

import (
	"testing"
	"time"
)

// discardArgs builds one factory_discard argument object: the items, each at
// the version the caller read, and an optional reason.
func discardArgs(projectID, requestID, reason string, items ...FactoryDiscardItem) map[string]any {
	args := map[string]any{"projectId": projectID, "requestId": requestID}
	if reason != "" {
		args["reason"] = reason
	}
	named := make([]map[string]any, 0, len(items))
	for _, item := range items {
		named = append(named, map[string]any{"itemId": item.ID, "expectedVersion": item.ExpectedVersion})
	}
	args["items"] = named
	return args
}

// testDiscardDraft creates one draft through the tool surface and answers it at
// the version it was written.
func testDiscardDraft(t *testing.T, f *mcpFactoryToolFixture, requestID string) FactoryDiscardItem {
	t.Helper()
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, f.proposal(requestID))
	id, _ := created["itemId"].(string)
	if id == "" {
		t.Fatalf("factory_create_draft answered %v", created)
	}
	version, _ := created["version"].(float64)
	return FactoryDiscardItem{ID: id, ExpectedVersion: uint64(version)}
}

// TestFactoryDiscardNeedsEditDraft proves the capability the tool requires: a
// client that may read and create drafts but not edit them cannot throw one
// away.
//
// The refusal is answered as not_found rather than a distinct denial, which is
// the rule every factory tool follows: a denial may not be used to learn which
// items exist.
func TestFactoryDiscardNeedsEditDraft(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	draft := testDiscardDraft(t, f, "create-no-edit")
	_, token := testAddClient(t, f.srv, MCPClient{
		ID: "c2", Name: "reader",
		FactoryGrants: []MCPFactoryProjectGrant{{ProjectID: f.projectID, Read: true, CreateDraft: true}},
	})

	code := factoryToolErrorCode(t, f.srv, token, factoryToolDiscard,
		discardArgs(f.projectID, "discard-no-edit", "", draft))
	if code != factoryCodeNotFound {
		t.Fatalf("a discard without editDraft = %q, want %q", code, factoryCodeNotFound)
	}
	after, err := f.store.Get(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "draft" {
		t.Fatalf("a refused discard moved the item to %q", after.State)
	}
}

// TestFactoryDiscardManyItems proves the tool ends a whole set in one call,
// answers each item's id, version and state, journals the reason, and replays
// on the same request id.
func TestFactoryDiscardManyItems(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	first := testDiscardDraft(t, f, "create-first")
	second := testDiscardDraft(t, f, "create-second")

	args := discardArgs(f.projectID, "discard-two", "the split was wrong", first, second)
	result := factoryToolOK(t, f.srv, f.token, factoryToolDiscard, args)
	items, ok := result["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("factory_discard answered %v, want two items", result)
	}
	for at, want := range []FactoryDiscardItem{first, second} {
		got, _ := items[at].(map[string]any)
		if got["itemId"] != want.ID || got["state"] != "discarded" {
			t.Fatalf("item %d answered %v, want %s discarded", at, got, want.ID)
		}
		if version, _ := got["version"].(float64); uint64(version) != want.ExpectedVersion+1 {
			t.Fatalf("item %d answered version %v, want %d", at, got["version"], want.ExpectedVersion+1)
		}
	}

	// The journal carries the reason with the discard it describes.
	stored, err := f.store.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := stored.History[len(stored.History)-1]
	if last.Kind != "discarded" || last.Message != "the split was wrong" {
		t.Fatalf("the discard journalled %q %q", last.Kind, last.Message)
	}
	if stored.Rank != "" {
		t.Fatalf("the discarded item kept rank %q", stored.Rank)
	}

	// A repeat of the same call answers the same items and writes nothing.
	again := factoryToolOK(t, f.srv, f.token, factoryToolDiscard, args)
	repeated, _ := again["items"].([]any)
	if len(repeated) != 2 {
		t.Fatalf("the repeat answered %d items, want 2", len(repeated))
	}
	for at, want := range []FactoryDiscardItem{first, second} {
		got, _ := repeated[at].(map[string]any)
		if got["itemId"] != want.ID {
			t.Fatalf("the repeat answered %v at %d, want %s", got, at, want.ID)
		}
		if version, _ := got["version"].(float64); uint64(version) != want.ExpectedVersion+1 {
			t.Fatalf("the repeat rewrote item %d: version %v, want %d", at, got["version"], want.ExpectedVersion+1)
		}
	}
}

// TestFactoryDiscardAnotherProjectsItemIsNotFound proves the project a client
// holds is the whole of what it can discard: another project's draft is not
// found, and it stays as it was.
func TestFactoryDiscardAnotherProjectsItemIsNotFound(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	otherRoot := t.TempDir()
	if err := f.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	foreign, err := f.store.Create(FactoryCreate{
		RequestID: "create-foreign", Title: "other project work", Plan: "plan", Spec: "spec",
		Config: FactoryConfig{RepoID: "repo-1", ProjectRoot: otherRoot, TargetBranch: "main", Native: true},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}

	code := factoryToolErrorCode(t, f.srv, f.token, factoryToolDiscard, discardArgs(f.projectID, "discard-foreign", "",
		FactoryDiscardItem{ID: foreign.ID, ExpectedVersion: foreign.Version}))
	if code != factoryCodeNotFound {
		t.Fatalf("discarding another project's item = %q, want %q", code, factoryCodeNotFound)
	}
	after, err := f.store.Get(foreign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "draft" {
		t.Fatalf("a refused discard moved another project's item to %q", after.State)
	}
}

// TestFactoryListIncludesDiscardedOnRequest proves the list leaves a discarded
// draft out by default and returns it, as discarded, when the call asks for it.
func TestFactoryListIncludesDiscardedOnRequest(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	kept := testDiscardDraft(t, f, "create-kept")
	gone := testDiscardDraft(t, f, "create-gone")
	if reply, value := runFactoryTool(t, f.srv, f.token, factoryToolDiscard,
		discardArgs(f.projectID, "discard-gone", "", gone)); reply.IsError {
		t.Fatalf("discard: %v", value)
	}

	listedIDs := func(args map[string]any) map[string]string {
		t.Helper()
		out := factoryToolOK(t, f.srv, f.token, factoryToolList, args)
		items, _ := out["items"].([]any)
		states := make(map[string]string, len(items))
		for _, entry := range items {
			item, _ := entry.(map[string]any)
			id, _ := item["itemId"].(string)
			state, _ := item["state"].(string)
			states[id] = state
		}
		return states
	}

	live := listedIDs(map[string]any{"projectId": f.projectID})
	if _, found := live[gone.ID]; found {
		t.Fatal("the default list holds a discarded item")
	}
	if _, found := live[kept.ID]; !found {
		t.Fatal("the default list lost a live draft")
	}
	all := listedIDs(map[string]any{"projectId": f.projectID, "includeDiscarded": true})
	if all[gone.ID] != "discarded" {
		t.Fatalf("the include list reads the discarded item as %q", all[gone.ID])
	}
	if _, found := all[kept.ID]; !found {
		t.Fatal("the include list lost a live draft")
	}
}
