package bridge

import (
	"net/http"
	"strings"
	"testing"
)

// discardHTTPFixture is a factory fixture whose project states the target
// branch and routing a create needs, so a test can make drafts through the
// route and then discard them.
func discardHTTPFixture(t *testing.T) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	routing := factoryDefaultsRouting()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		ImplementerRouting: routing,
		ReviewerRouting:    routing,
	}})
	return f
}

// discardRouteBody posts one multi-item discard and answers the decoded body
// and status, so a test reads what a client reads.
func discardRouteBody(t *testing.T, f *factoryDefaultsFixture, body FactoryDiscardRequest) (int, map[string]any) {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/discard", body, f.headers())
	var decoded map[string]any
	if rec.Body.Len() > 0 {
		decodeBody(t, rec, &decoded)
	}
	return rec.Code, decoded
}

// readItem reads one item through the get route, which is what a client
// following a link does.
func readItem(t *testing.T, f *factoryDefaultsFixture, id string) FactoryItem {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+id, nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("read item %s: status %d, body %s", id, rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	return body.Item
}

// TestDiscardRouteDiscardsSeveral proves the route ends a whole set in one
// request and answers the items it ended, in the request's order.
func TestDiscardRouteDiscardsSeveral(t *testing.T) {
	f := discardHTTPFixture(t)
	first := f.created(t, f.handoff("create-first", f.root))
	second := f.created(t, f.handoff("create-second", f.root))

	code, body := discardRouteBody(t, f, FactoryDiscardRequest{
		RequestID: "discard-two",
		Reason:    "the split was wrong",
		Items: []FactoryDiscardItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("discard route: status %d, body %v", code, body)
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("the route answered %v, want two items", body)
	}
	for at, want := range []FactoryItem{first, second} {
		got, _ := items[at].(map[string]any)
		if got["id"] != want.ID || got["state"] != "discarded" {
			t.Fatalf("item %d answered %v, want %s discarded", at, got, want.ID)
		}
	}

	// Read back through the get route: the plan is still there, and the reason
	// is journalled with the discard it describes.
	read := readItem(t, f, first.ID)
	if read.State != "discarded" || read.Draft.Plan != first.Draft.Plan {
		t.Fatalf("the discarded item reads %q with plan %q", read.State, read.Draft.Plan)
	}
	last := read.History[len(read.History)-1]
	if last.Kind != "discarded" || last.Message != "the split was wrong" {
		t.Fatalf("the discard journalled %q %q", last.Kind, last.Message)
	}
}

// TestDiscardRouteRefusalWritesNothing proves a refusal is all or nothing: the
// request answers 409 naming the item that blocked it, and no item of the
// request moves.
func TestDiscardRouteRefusalWritesNothing(t *testing.T) {
	f := discardHTTPFixture(t)
	needed := f.created(t, f.handoff("create-needed", f.root))
	other := f.created(t, f.handoff("create-other", f.root))
	dependent := f.created(t, f.handoff("create-dependent", f.root))
	// The dependent needs the draft the request tries to discard.
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+dependent.ID+"/commands", FactoryCommand{
		RequestID: "dependent-needs", Kind: "set_edges", ExpectedVersion: dependent.Version,
		Queue: &FactoryQueueCommand{Needs: []string{needed.ID}},
	}, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("set the need: status %d, body %s", rec.Code, rec.Body.String())
	}

	code, body := discardRouteBody(t, f, FactoryDiscardRequest{
		RequestID: "discard-blocked",
		Items: []FactoryDiscardItem{
			{ID: other.ID, ExpectedVersion: other.Version},
			{ID: needed.ID, ExpectedVersion: needed.Version},
		},
	})
	if code != http.StatusConflict {
		t.Fatalf("a blocked discard answered %d, body %v", code, body)
	}
	if body["itemId"] != needed.ID {
		t.Fatalf("the conflict names %v, want the blocked item %s", body["itemId"], needed.ID)
	}
	reason, _ := body["reason"].(string)
	if !strings.Contains(reason, dependent.Title) || !strings.Contains(reason, "discard it in the same request") {
		t.Fatalf("the reason %q does not name the dependent and what to do", reason)
	}
	for _, item := range []FactoryItem{other, needed} {
		if got := readItem(t, f, item.ID); got.State != "draft" {
			t.Fatalf("%q is %q after a refused request", got.Title, got.State)
		}
	}
}

// TestDiscardCommandThroughTheCommandsRoute proves one draft goes through the
// existing commands route with kind discard, which is what the work item page's
// action posts.
func TestDiscardCommandThroughTheCommandsRoute(t *testing.T) {
	f := discardHTTPFixture(t)
	draft := f.created(t, f.handoff("create-command", f.root))

	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+draft.ID+"/commands", FactoryCommand{
		RequestID: "discard-command", Kind: "discard", ExpectedVersion: draft.Version, Reason: "not needed",
	}, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("discard command: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	if body.Item.State != "discarded" {
		t.Fatalf("the command answered %q, want discarded", body.Item.State)
	}
	if last := body.Item.History[len(body.Item.History)-1]; last.Kind != "discarded" || last.Message != "not needed" {
		t.Fatalf("the command journalled %q %q", last.Kind, last.Message)
	}

	// The same item again is a conflict: only a draft can be discarded.
	again := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+draft.ID+"/commands", FactoryCommand{
		RequestID: "discard-again", Kind: "discard", ExpectedVersion: body.Item.Version,
	}, f.headers())
	if again.Code != http.StatusConflict {
		t.Fatalf("a second discard answered %d, body %s", again.Code, again.Body.String())
	}
	if !strings.Contains(again.Body.String(), "only a draft can be discarded") {
		t.Fatalf("the second refusal is %s", again.Body.String())
	}
}

// TestItemsRouteIncludesDiscardedOnRequest proves the list leaves a discarded
// item out by default and returns it when the caller asks, and that an unknown
// include is refused rather than silently treated as the default.
func TestItemsRouteIncludesDiscardedOnRequest(t *testing.T) {
	f := discardHTTPFixture(t)
	kept := f.created(t, f.handoff("create-kept", f.root))
	gone := f.created(t, f.handoff("create-gone", f.root))
	if code, body := discardRouteBody(t, f, FactoryDiscardRequest{
		RequestID: "discard-gone",
		Items:     []FactoryDiscardItem{{ID: gone.ID, ExpectedVersion: gone.Version}},
	}); code != http.StatusOK {
		t.Fatalf("discard: status %d, body %v", code, body)
	}

	listed := func(query string) []FactoryItem {
		t.Helper()
		rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items"+query, nil, f.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("list %q: status %d, body %s", query, rec.Code, rec.Body.String())
		}
		var body struct {
			Items []FactoryItem `json:"items"`
		}
		decodeBody(t, rec, &body)
		return body.Items
	}

	live := listed("")
	if len(live) != 1 || live[0].ID != kept.ID {
		t.Fatalf("the default list holds %v, want only %s", live, kept.ID)
	}
	all := listed("?include=discarded")
	if len(all) != 2 {
		t.Fatalf("the include list holds %d items, want 2", len(all))
	}
	var sawDiscarded bool
	for _, item := range all {
		if item.ID == gone.ID {
			sawDiscarded = item.State == "discarded"
		}
	}
	if !sawDiscarded {
		t.Fatal("the include list does not hold the discarded item as discarded")
	}

	// An include value this route does not know is the caller's mistake.
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items?include=everything", nil, f.headers())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown include answered %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestDiscardRouteStaleNamesTheItem proves a stale refusal names the item that
// moved on and the version it is at now, so a client that named several drafts
// knows which one to read again instead of searching the reason's prose (spec 1
// §4.1, D3).
func TestDiscardRouteStaleNamesTheItem(t *testing.T) {
	f := discardHTTPFixture(t)
	first := f.created(t, f.handoff("create-first", f.root))
	second := f.created(t, f.handoff("create-second", f.root))
	// The caller reads the set, then someone changes the second draft.
	if rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+second.ID+"/commands", FactoryCommand{
		RequestID: "change-second", Kind: "set_edges", ExpectedVersion: second.Version, Queue: &FactoryQueueCommand{},
	}, f.headers()); rec.Code != http.StatusOK {
		t.Fatalf("change the second draft: status %d, body %s", rec.Code, rec.Body.String())
	}
	moved := readItem(t, f, second.ID)

	code, body := discardRouteBody(t, f, FactoryDiscardRequest{
		RequestID: "discard-stale",
		Items: []FactoryDiscardItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version},
		},
	})
	if code != http.StatusConflict {
		t.Fatalf("a stale discard answered %d, body %v", code, body)
	}
	if body["itemId"] != second.ID {
		t.Fatalf("the stale conflict names %v, want the item that moved on %s", body["itemId"], second.ID)
	}
	if body["stale"] != true {
		t.Fatalf("the stale conflict is %v, which does not say stale", body)
	}
	if current, _ := body["currentVersion"].(float64); uint64(current) != moved.Version {
		t.Fatalf("the conflict names version %v, want %d", body["currentVersion"], moved.Version)
	}
	if got := readItem(t, f, first.ID); got.State != "draft" {
		t.Fatalf("the stale request discarded the item beside it: %s is %q", first.ID, got.State)
	}
}

// TestDiscardRouteNotifiesTheItemObserver proves the multi-item route reports
// every item it stored to the controller's item observer, so the backlog entry
// a discarded draft started reopens at the time of the discard (spec 1 D6). The
// single-item command route notes its own item; this route writes through the
// store, so it notes them itself.
func TestDiscardRouteNotifiesTheItemObserver(t *testing.T) {
	f := discardHTTPFixture(t)
	first := f.created(t, f.handoff("create-first", f.root))
	second := f.created(t, f.handoff("create-second", f.root))
	concrete, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	var observed []string
	concrete.controller.SetItemObserver(func(item FactoryItem) {
		observed = append(observed, item.ID+":"+item.State)
	})
	code, body := discardRouteBody(t, f, FactoryDiscardRequest{
		RequestID: "discard-observe",
		Items: []FactoryDiscardItem{
			{ID: first.ID, ExpectedVersion: first.Version},
			{ID: second.ID, ExpectedVersion: second.Version},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("discard: status %d, body %v", code, body)
	}
	want := []string{first.ID + ":discarded", second.ID + ":discarded"}
	if len(observed) != len(want) {
		t.Fatalf("the observer saw %v, want %v", observed, want)
	}
	for at := range want {
		if observed[at] != want[at] {
			t.Fatalf("the observer saw %v, want %v", observed, want)
		}
	}
}
