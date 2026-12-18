package bridge

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sourceJournalBytes is the whole factory journal as it stands, so a test can
// prove that a refresh which found nothing to read wrote nothing at all.
func (fx *sourceCreateFixture) sourceJournalBytes(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(fx.store.file.Name()), "journal.jsonl"))
	if err != nil {
		t.Fatalf("read the journal: %v", err)
	}
	return raw
}

// sourcedDraft creates one draft whose plan is the file at ref and path, which
// is the shape the Studio's Plan tab shows a source line for.
func (fx *sourceCreateFixture) sourcedDraft(t *testing.T, requestID, ref, path string) FactoryItem {
	t.Helper()
	req := fx.handoffWith(requestID)
	req.PlanSource = &FactorySourceRef{Ref: ref, Path: path}
	return fx.created(t, req)
}

// TestSourcesRefreshRouteReadsTheNewTextAndJournalsIt proves the Studio's
// refresh does what the MCP tool's does: the files the draft records are read
// again at the refs they recorded, the text is replaced where one moved, and the
// journal says so with an event of its own.
func TestSourcesRefreshRouteReadsTheNewTextAndJournalsIt(t *testing.T) {
	fx := newSourceCreateFixture(t)
	first := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")
	if item.Draft.PlanFrom == nil || item.Draft.PlanFrom.Commit != first {
		t.Fatalf("the draft records %+v, want commit %s", item.Draft.PlanFrom, first)
	}

	second := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-1", ExpectedVersion: item.Version}, fx.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body FactorySourcesRefreshResult
	decodeBody(t, rec, &body)

	if body.Item.Draft.Plan != "the second plan\n" {
		t.Fatalf("the refreshed plan is %q, want the text now at the branch", body.Item.Draft.Plan)
	}
	if body.Item.Draft.PlanFrom == nil || body.Item.Draft.PlanFrom.Commit != second {
		t.Fatalf("the record is %+v, want commit %s", body.Item.Draft.PlanFrom, second)
	}
	// Only the text and the record of where it came from move: a refresh reads
	// the files the draft already names and changes nothing else about it.
	if body.Item.Title != item.Title || body.Item.Draft.Spec != item.Draft.Spec {
		t.Fatalf("the refresh changed more than the plan: %q %q", body.Item.Title, body.Item.Draft.Spec)
	}
	if body.Item.Version <= item.Version {
		t.Fatalf("the refresh left the version at %d", body.Item.Version)
	}
	if len(body.Refreshed) != 1 {
		t.Fatalf("the answer reports %d refreshed fields, want 1", len(body.Refreshed))
	}
	if got := body.Refreshed[0]; got.Field != "plan" || got.OldCommit != first || got.NewCommit != second {
		t.Fatalf("the answer reports %+v, want plan %s -> %s", got, first, second)
	}
	if last := body.Item.History[len(body.Item.History)-1]; last.Kind != "sources" {
		t.Fatalf("the refresh journalled %q, want a sources event", last.Kind)
	}

	// Read back through the get route: the new text is what the journal holds,
	// not only what this answer said.
	if read := readItem(t, fx.factoryDefaultsFixture, item.ID); read.Draft.Plan != "the second plan\n" {
		t.Fatalf("the item reads plan %q after the refresh", read.Draft.Plan)
	}
}

// TestSourcesRefreshRouteWritesNothingWhenCurrent proves a refresh that finds
// every file unchanged writes no record at all: there is no new text, so there
// is no event, and the answer says so with an empty list.
func TestSourcesRefreshRouteWritesNothingWhenCurrent(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")

	before := fx.sourceJournalBytes(t)
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-current", ExpectedVersion: item.Version}, fx.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body FactorySourcesRefreshResult
	decodeBody(t, rec, &body)
	if len(body.Refreshed) != 0 {
		t.Fatalf("the answer reports %+v, want nothing refreshed", body.Refreshed)
	}
	if body.Item.Version != item.Version {
		t.Fatalf("a refresh that changed nothing moved the version %d -> %d", item.Version, body.Item.Version)
	}
	if after := fx.sourceJournalBytes(t); !bytes.Equal(before, after) {
		t.Fatalf("a refresh that changed nothing wrote to the journal:\n%s", after)
	}
}

// TestSourcesRefreshRouteRefusesWhatItCannotRefresh proves the route's own
// guards: a request that names no request id or no version is malformed, and a
// draft that records no source has nothing to read.
func TestSourcesRefreshRouteRefusesWhatItCannotRefresh(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})
	sourced := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")

	for _, tc := range []struct {
		name string
		id   string
		body FactorySourcesRefreshRequest
		want []string
	}{
		{"no request id", sourced.ID, FactorySourcesRefreshRequest{ExpectedVersion: sourced.Version},
			[]string{"requestId and expectedVersion required"}},
		{"no version", sourced.ID, FactorySourcesRefreshRequest{RequestID: "refresh-bare"},
			[]string{"requestId and expectedVersion required"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+tc.id+"/sources/refresh", tc.body, fx.headers())
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s answered %d, body %s", tc.name, rec.Code, rec.Body.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Fatalf("%s answered %s, want %q", tc.name, rec.Body.String(), want)
				}
			}
		})
	}

	// A draft whose text was sent inline records no source, so there is nothing
	// for a refresh to re-read.
	inline := fx.handoffWith("inline-1")
	inline.Plan = "implement the thing"
	plain := fx.created(t, inline)
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+plain.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-plain", ExpectedVersion: plain.Version}, fx.headers())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a draft with no source answered %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "records no source") {
		t.Fatalf("the refusal is %s, want it to say the draft records no source", rec.Body.String())
	}
}

// TestSourcesRefreshRouteRefusesANonDraftWithoutReading proves the state is
// checked before the repository is touched: a discarded draft is refused in the
// store's own words, and a refusal about state costs no fetch.
func TestSourcesRefreshRouteRefusesANonDraftWithoutReading(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")

	// A discard is the one way to take a draft out of draft state from here.
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/discard", FactoryDiscardRequest{
		RequestID: "discard-1",
		Items:     []FactoryDiscardItem{{ID: item.ID, ExpectedVersion: item.Version}},
	}, fx.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("discard: status %d, body %s", rec.Code, rec.Body.String())
	}

	ran := false
	fx.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		ran = true
		return nil, errFactoryInput
	}
	rec = doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-discarded", ExpectedVersion: item.Version}, fx.headers())
	if rec.Code != http.StatusConflict {
		t.Fatalf("refreshing a discarded draft answered %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "only a draft can be refreshed") {
		t.Fatalf("the refusal is %s", rec.Body.String())
	}
	if ran {
		t.Fatal("a refusal about state reached git before it was refused")
	}
}

// TestSourcesRefreshReplaysItsOwnRequest proves the journal write's identity is
// the refresh and not the text the files hold: a retry of the same request, with
// the same version, replays the append the first call made even after the branch
// moved again, and a different request naming the version that moved on is
// refused as stale.
func TestSourcesRefreshReplaysItsOwnRequest(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")

	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})
	first := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-1", ExpectedVersion: item.Version}, fx.headers())
	if first.Code != http.StatusOK {
		t.Fatalf("refresh: status %d, body %s", first.Code, first.Body.String())
	}
	var saved FactorySourcesRefreshResult
	decodeBody(t, first, &saved)
	if saved.Item.Draft.Plan != "the second plan\n" {
		t.Fatalf("the first refresh stored %q", saved.Item.Draft.Plan)
	}
	afterFirst := fx.sourceJournalBytes(t)

	// The branch moves a third time, and the caller retries what it already
	// sent: the same request and the same version it read.
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the third plan\n"})
	replay := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-1", ExpectedVersion: item.Version}, fx.headers())
	if replay.Code != http.StatusOK {
		t.Fatalf("the replay answered %d, body %s", replay.Code, replay.Body.String())
	}
	var again FactorySourcesRefreshResult
	decodeBody(t, replay, &again)
	if again.Item.Draft.Plan != "the second plan\n" {
		t.Fatalf("the replay answered %q, want the text the first call stored", again.Item.Draft.Plan)
	}
	if again.Item.Version != saved.Item.Version {
		t.Fatalf("the replay moved the version %d -> %d", saved.Item.Version, again.Item.Version)
	}
	if after := fx.sourceJournalBytes(t); !bytes.Equal(afterFirst, after) {
		t.Fatalf("the replay wrote to the journal:\n%s", after)
	}

	// The version is part of what the request id names, not only the item: a
	// retry that restates the request id with a version it did not send is a
	// different command, and is refused rather than silently replayed.
	spent := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-1", ExpectedVersion: again.Item.Version}, fx.headers())
	if spent.Code != http.StatusConflict {
		t.Fatalf("the request id with another version answered %d, body %s", spent.Code, spent.Body.String())
	}
	if !strings.Contains(spent.Body.String(), "different command") {
		t.Fatalf("the refusal is %s, want it to say the request id was used for a different command", spent.Body.String())
	}

	// A request that has not been spent still names the version the item is no
	// longer at, and is the client's own read having moved on.
	stale := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-2", ExpectedVersion: item.Version}, fx.headers())
	if stale.Code != http.StatusConflict {
		t.Fatalf("a stale refresh answered %d, body %s", stale.Code, stale.Body.String())
	}
	if !strings.Contains(stale.Body.String(), `"stale":true`) {
		t.Fatalf("the stale refusal is %s, want it to say stale", stale.Body.String())
	}
}

// advanceSourcedDraftVersion moves a sourced draft's version without changing
// its state or its recorded file, so a refresh made against the version read
// before it is stale. set_priority is one command a draft accepts that keeps it
// a draft and appends an event.
func advanceSourcedDraftVersion(t *testing.T, fx *sourceCreateFixture, item FactoryItem) FactoryItem {
	t.Helper()
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/commands",
		FactoryCommand{
			RequestID:       "advance-" + item.ID,
			ExpectedVersion: item.Version,
			Kind:            "set_priority",
			Queue:           &FactoryQueueCommand{Priority: "high"},
		}, fx.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("advance the draft version: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	if body.Item.Version <= item.Version {
		t.Fatalf("set_priority left the version at %d, want it advanced", body.Item.Version)
	}
	if body.Item.State != "draft" {
		t.Fatalf("the version advance left the item %s, want draft", body.Item.State)
	}
	return body.Item
}

// TestFactorySourcesRefreshRefusesAStaleVersionWhenNothingChanged proves a
// stale expectedVersion is refused before the repository is read, even when the
// file did not move (factory-polish R11).
func TestFactorySourcesRefreshRefusesAStaleVersionWhenNothingChanged(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")
	advanceSourcedDraftVersion(t, fx, item)

	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-stale-unchanged", ExpectedVersion: item.Version}, fx.headers())
	if rec.Code != http.StatusConflict {
		t.Fatalf("a stale refresh with an unchanged file answered %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("the stale refusal is %s, want code conflict", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"stale":true`) {
		t.Fatalf("the stale refusal is %s, want it to say stale", rec.Body.String())
	}
}

// TestFactorySourcesRefreshRefusesAStaleVersionWhenTheFileMoved proves the
// moved-file case is refused in the same class (factory-polish R11).
func TestFactorySourcesRefreshRefusesAStaleVersionWhenTheFileMoved(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})
	item := fx.sourcedDraft(t, "sourced-1", "docs/x", "docs/plan.md")
	advanceSourcedDraftVersion(t, fx, item)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})

	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/sources/refresh",
		FactorySourcesRefreshRequest{RequestID: "refresh-stale-moved", ExpectedVersion: item.Version}, fx.headers())
	if rec.Code != http.StatusConflict {
		t.Fatalf("a stale refresh with a moved file answered %d, body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"code":"conflict"`) {
		t.Fatalf("the stale refusal is %s, want code conflict", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"stale":true`) {
		t.Fatalf("the stale refusal is %s, want it to say stale", rec.Body.String())
	}
}
