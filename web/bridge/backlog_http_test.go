package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// backlogHTTPEnv is one server with a real backlog store, a real working-draft
// store and a fleet holding two registered projects, ready to take requests.
type backlogHTTPEnv struct {
	t      *testing.T
	fleet  *Fleet
	srv    *Server
	store  *BacklogStore
	drafts *WorkingDraftStore
	root   string
	other  string
}

func newBacklogHTTPEnv(t *testing.T) *backlogHTTPEnv {
	t.Helper()
	fleet := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	root := t.TempDir()
	other := t.TempDir()
	for _, p := range []string{root, other} {
		if err := fleet.ws.AddProject(p); err != nil {
			t.Fatal(err)
		}
	}
	store, err := OpenBacklogStore(filepath.Join(t.TempDir(), "backlog"), backlogTestClock())
	if err != nil {
		t.Fatalf("open backlog store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	drafts, err := OpenWorkingDraftStore(filepath.Join(t.TempDir(), "working-drafts"), workingDraftTestClock())
	if err != nil {
		t.Fatalf("open working draft store: %v", err)
	}
	t.Cleanup(func() { _ = drafts.Close() })
	srv := NewServer(fleet)
	srv.backlogRoutes(store, drafts)
	return &backlogHTTPEnv{t: t, fleet: fleet, srv: srv, store: store, drafts: drafts, root: root, other: other}
}

// do issues one request, JSON-encoding body when there is one.
func (e *backlogHTTPEnv) do(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		raw = string(b)
	}
	r := testRequest(method, path, strings.NewReader(raw))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, r)
	return w
}

// add creates one entry through the API and returns it.
func (e *backlogHTTPEnv) add(root, requestID, title string) BacklogEntry {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/api/factory/backlog", BacklogEntryCreate{
		RequestID: requestID, ProjectRoot: root, Title: title, Notes: "notes for " + title,
	})
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("add %q = %d: %s", title, rec.Code, rec.Body.String())
	}
	var body struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(e.t, rec, &body)
	return body.Entry
}

// list returns one project's entries as the API answers them.
func (e *backlogHTTPEnv) list(root string) []BacklogEntry {
	e.t.Helper()
	rec := e.do(http.MethodGet, "/api/factory/backlog?project="+root, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("list = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Entries []BacklogEntry `json:"entries"`
	}
	decodeBody(e.t, rec, &body)
	return body.Entries
}

// titles is a list's titles in the order the API answered them.
func backlogHTTPTitles(entries []BacklogEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Title)
	}
	return out
}

func TestBacklogHTTPListsInRankOrder(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	first := env.add(env.root, "rank-1", "first")
	second := env.add(env.root, "rank-2", "second")
	third := env.add(env.root, "rank-3", "third")
	env.add(env.other, "rank-4", "elsewhere")

	backlogTestWantTitles(t, backlogHTTPTitles(env.list(env.root)), []string{"first", "second", "third"})
	backlogTestWantTitles(t, backlogHTTPTitles(env.list(env.other)), []string{"elsewhere"})

	// A move is a rank the list answers in, not an insertion order.
	if rec := env.do(http.MethodPut, "/api/factory/backlog/"+third.ID, BacklogEntryUpdate{
		RequestID: "rank-move", ExpectedVersion: third.Version, Before: first.ID,
	}); rec.Code != http.StatusOK {
		t.Fatalf("move = %d: %s", rec.Code, rec.Body.String())
	}
	backlogTestWantTitles(t, backlogHTTPTitles(env.list(env.root)), []string{"third", "first", "second"})

	// A deleted entry's tombstone is readable by ID but absent from the list.
	if rec := env.do(http.MethodDelete, "/api/factory/backlog/"+second.ID, backlogVersionBody{
		RequestID: "rank-delete", ExpectedVersion: second.Version,
	}); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	backlogTestWantTitles(t, backlogHTTPTitles(env.list(env.root)), []string{"third", "first"})
	var tombstone struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, env.do(http.MethodGet, "/api/factory/backlog/"+second.ID, nil), &tombstone)
	if tombstone.Entry.State != backlogDeleted || tombstone.Entry.Version != second.Version+1 {
		t.Fatalf("deleted entry reads back as %+v", tombstone.Entry)
	}
}

func TestBacklogHTTPRefusesAnUnknownProject(t *testing.T) {
	env := newBacklogHTTPEnv(t)

	// An unregistered root cannot name a scope, on either route that takes one.
	if rec := env.do(http.MethodPost, "/api/factory/backlog", BacklogEntryCreate{
		RequestID: "scope-1", ProjectRoot: "/not/registered", Title: "nowhere",
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("add for unregistered root = %d, want 404", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/api/factory/backlog?project=/not/registered", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("list for unregistered root = %d, want 404", rec.Code)
	}
	if rec := env.do(http.MethodGet, "/api/factory/backlog", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("list without project = %d, want 400", rec.Code)
	}
	if got := env.list(env.root); len(got) != 0 {
		t.Fatalf("a refused create stored %+v", got)
	}

	// A by-ID route takes its scope from the entry, so an entry whose project is
	// no longer registered is unreachable too.
	theirs := env.add(env.other, "scope-2", "theirs")
	if err := env.fleet.ws.RemoveProject(env.other); err != nil {
		t.Fatal(err)
	}
	if rec := env.do(http.MethodGet, "/api/factory/backlog/"+theirs.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("get in an unregistered project = %d, want 404", rec.Code)
	}
	if rec := env.do(http.MethodPost, "/api/factory/backlog/"+theirs.ID+"/start", backlogVersionBody{
		RequestID: "scope-3", ExpectedVersion: theirs.Version,
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("start in an unregistered project = %d, want 404", rec.Code)
	}
	// A start that was refused made no draft.
	if drafts, err := env.drafts.List(env.other); err != nil || len(drafts) != 0 {
		t.Fatalf("refused start left %+v (err %v)", drafts, err)
	}
}

func TestBacklogHTTPStartMakesAWorkingDraft(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	created := env.add(env.root, "start-create-1", "plan the thing")
	// Give the entry the notes and links a start's plan is composed from.
	rec := env.do(http.MethodPut, "/api/factory/backlog/"+created.ID, BacklogEntryUpdate{
		RequestID: "start-edit", ExpectedVersion: created.Version,
		Notes: strPtr("Fix the parser.\n\nIt drops empty input."),
		Links: &[]BacklogLink{
			{Kind: backlogLinkIssue, Ref: "issue-42", Title: "the issue"},
			{Kind: backlogLinkURL, Ref: "https://example.test/pr/7"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body.String())
	}
	var edited struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, rec, &edited)

	rec = env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "start-1", ExpectedVersion: edited.Entry.Version,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d: %s", rec.Code, rec.Body.String())
	}
	var answer struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, rec, &answer)

	if answer.Entry.State != backlogStarted || answer.Entry.Started == nil {
		t.Fatalf("started entry = %+v", answer.Entry)
	}
	if answer.Entry.Version != edited.Entry.Version+1 || answer.Entry.Started.DraftID != answer.Draft.ID {
		t.Fatalf("start recording = %+v, draft %s", answer.Entry, answer.Draft.ID)
	}
	if answer.Draft.ProjectRoot != env.root || answer.Draft.State != workingDraftEditing {
		t.Fatalf("draft = %+v", answer.Draft)
	}
	if answer.Draft.Content.Title != "plan the thing" {
		t.Fatalf("draft title = %q, want the entry's", answer.Draft.Content.Title)
	}
	plan := answer.Draft.Content.Plan
	for _, want := range []string{"It drops empty input.", "issue issue-42", "the issue", "url https://example.test/pr/7"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("plan %q does not name %q", plan, want)
		}
	}

	// The draft is the working drafts' own, and the entry reads back started.
	stored, err := env.drafts.Get(answer.Draft.ID)
	if err != nil || stored.Content.Plan != plan {
		t.Fatalf("stored draft = %+v (err %v)", stored, err)
	}
	var fetched struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, env.do(http.MethodGet, "/api/factory/backlog/"+created.ID, nil), &fetched)
	if fetched.Entry.State != backlogStarted {
		t.Fatalf("entry reads back as %+v", fetched.Entry)
	}
}

func TestBacklogHTTPStartReplays(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	created := env.add(env.root, "replay-1", "replayed start")
	first := env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "start-once", ExpectedVersion: created.Version,
	})
	if first.Code != http.StatusOK {
		t.Fatalf("start = %d: %s", first.Code, first.Body.String())
	}
	var once struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, first, &once)

	// The same request again — the response the client never saw — writes
	// neither a second draft nor a second start record.
	again := env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "start-once", ExpectedVersion: created.Version,
	})
	if again.Code != http.StatusOK {
		t.Fatalf("replayed start = %d: %s", again.Code, again.Body.String())
	}
	var twice struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, again, &twice)
	if twice.Draft.ID != once.Draft.ID || twice.Entry.Version != once.Entry.Version {
		t.Fatalf("replay = %+v, first = %+v", twice, once)
	}
	drafts, err := env.drafts.List(env.root)
	if err != nil || len(drafts) != 1 || drafts[0].ID != once.Draft.ID {
		t.Fatalf("drafts after replay = %+v (err %v)", drafts, err)
	}

	// A different request naming an already-started entry is refused, and makes
	// no draft of its own.
	if rec := env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "start-twice", ExpectedVersion: created.Version,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("second start = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if drafts, err := env.drafts.List(env.root); err != nil || len(drafts) != 1 {
		t.Fatalf("drafts after a refused second start = %+v (err %v)", drafts, err)
	}
}

func strPtr(s string) *string { return &s }

// TestBacklogHTTPPriority: the routes carry an entry's priority the way the
// queue's do — stored through create and update, normal omitted from the answer
// — and a value outside the vocabulary is refused naming the field.
func TestBacklogHTTPPriority(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	rec := env.do(http.MethodPost, "/api/factory/backlog", BacklogEntryCreate{
		RequestID: "priority-1", ProjectRoot: env.root, Title: "first", Priority: "high",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, rec, &created)
	if created.Entry.Priority != backlogPriorityHigh {
		t.Fatalf("created priority = %q, want high", created.Entry.Priority)
	}

	// The update route sets it, and normal answers with no priority field.
	low := backlogPriorityLow
	rec = env.do(http.MethodPut, "/api/factory/backlog/"+created.Entry.ID, BacklogEntryUpdate{
		RequestID: "priority-2", ExpectedVersion: created.Entry.Version, Priority: &low,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body.String())
	}
	var edited struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, rec, &edited)
	if edited.Entry.Priority != backlogPriorityLow {
		t.Fatalf("edited priority = %q, want low", edited.Entry.Priority)
	}
	normal := backlogPriorityNormal
	rec = env.do(http.MethodPut, "/api/factory/backlog/"+created.Entry.ID, BacklogEntryUpdate{
		RequestID: "priority-3", ExpectedVersion: edited.Entry.Version, Priority: &normal,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit to normal = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"priority"`) {
		t.Fatalf("a normal entry answered with a priority field: %s", rec.Body.String())
	}

	// An unknown value is a 400 that names the field.
	bad := "whenever"
	rec = env.do(http.MethodPut, "/api/factory/backlog/"+created.Entry.ID, BacklogEntryUpdate{
		RequestID: "priority-4", ExpectedVersion: created.Entry.Version + 1, Priority: &bad,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "priority") {
		t.Fatalf("an unknown priority = %d: %s, want 400 naming priority", rec.Code, rec.Body.String())
	}
}

// TestBacklogHTTPStartCarriesPriorityToTheItem: an entry created at high is
// started, the planning draft records high, the hand-off asks for it in
// FactoryCreate.priority, and the item it creates is high.
func TestBacklogHTTPStartCarriesPriorityToTheItem(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	rec := env.do(http.MethodPost, "/api/factory/backlog", BacklogEntryCreate{
		RequestID: "carry-1", ProjectRoot: env.root, Title: "Ship it",
		Notes: "Plan the work", Priority: backlogPriorityHigh,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Entry BacklogEntry `json:"entry"`
	}
	decodeBody(t, rec, &created)

	rec = env.do(http.MethodPost, "/api/factory/backlog/"+created.Entry.ID+"/start", backlogVersionBody{
		RequestID: "carry-start", ExpectedVersion: created.Entry.Version,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d: %s", rec.Code, rec.Body.String())
	}
	var started struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, rec, &started)
	if started.Draft.Content.Priority != backlogPriorityHigh {
		t.Fatalf("draft priority = %q, want high", started.Draft.Content.Priority)
	}
	stored, err := env.drafts.Get(started.Draft.ID)
	if err != nil || stored.Content.Priority != backlogPriorityHigh {
		t.Fatalf("stored draft priority = %q (err %v), want high", stored.Content.Priority, err)
	}

	// The hand-off's request carries it, and the item created from it is high.
	request, err := workingDraftFactoryRequest(started.Draft, "handoff-1")
	if err != nil {
		t.Fatalf("derive handoff: %v", err)
	}
	if request.Priority != backlogPriorityHigh {
		t.Fatalf("handoff priority = %q, want high", request.Priority)
	}
	if request.Config.RepoID == "" {
		// A start's draft states no repository: conversion fills the
		// project's intake one, which is what hand-off does before a create.
		request.Config.RepoID = "repo-1"
	}
	items, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	t.Cleanup(func() { _ = items.Close() })
	item, err := items.CreateResolved(request, request, backlogTestTime)
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if item.Priority != backlogPriorityHigh {
		t.Fatalf("item priority = %q, want high", item.Priority)
	}
	if item.BacklogEntryID != created.Entry.ID {
		t.Fatalf("item backlog entry = %q, want %q", item.BacklogEntryID, created.Entry.ID)
	}
}

// TestBacklogHTTPStartReattachesWithPriority: a start that replays answers the
// existing draft it re-attaches, and records the entry's priority on it when the
// entry moved on since the draft was made.
func TestBacklogHTTPStartReattachesWithPriority(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	created := env.add(env.root, "reattach-1", "first")
	rec := env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "reattach-start", ExpectedVersion: created.Version,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d: %s", rec.Code, rec.Body.String())
	}
	var once struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, rec, &once)
	if once.Draft.Content.Priority != "" {
		t.Fatalf("normal start draft priority = %q, want empty", once.Draft.Content.Priority)
	}

	// The entry is raised to high after the draft was made.
	high := backlogPriorityHigh
	rec = env.do(http.MethodPut, "/api/factory/backlog/"+created.ID, BacklogEntryUpdate{
		RequestID: "reattach-edit", ExpectedVersion: once.Entry.Version, Priority: &high,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body.String())
	}

	// A replay of the start answers the existing draft, now at the entry's tier.
	rec = env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "reattach-start", ExpectedVersion: created.Version,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("replayed start = %d: %s", rec.Code, rec.Body.String())
	}
	var twice struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, rec, &twice)
	if twice.Draft.ID != once.Draft.ID {
		t.Fatalf("replayed start made a second draft: %q, want %q", twice.Draft.ID, once.Draft.ID)
	}
	if twice.Draft.Content.Priority != backlogPriorityHigh {
		t.Fatalf("re-attached draft priority = %q, want high", twice.Draft.Content.Priority)
	}
	stored, err := env.drafts.Get(once.Draft.ID)
	if err != nil || stored.Content.Priority != backlogPriorityHigh {
		t.Fatalf("stored draft priority = %q (err %v), want high", stored.Content.Priority, err)
	}
}

// TestBacklogDraftRefusesAnUnknownPriority: a draft carrying a tier outside the
// queue's vocabulary is refused naming the field.
func TestBacklogDraftRefusesAnUnknownPriority(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	if _, err := env.drafts.Create(env.root, "draft-priority-1", WorkingDraftContent{
		Title: "t", Plan: "p", Priority: "whenever",
	}); err == nil || !strings.Contains(err.Error(), "priority") {
		t.Fatalf("an unknown draft priority = %v, want a refusal naming priority", err)
	}
}

// TestBacklogHTTPStartReattachSurfacesDraftSaveFailure: a start replay whose
// draft priority save fails (here a reused request id) is answered as a
// conflict carrying the started entry, not a success that silently leaves the
// draft at its old tier.
func TestBacklogHTTPStartReattachSurfacesDraftSaveFailure(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	created := env.add(env.root, "reattach-fail-1", "first")
	rec := env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "reattach-fail-start", ExpectedVersion: created.Version,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d: %s", rec.Code, rec.Body.String())
	}
	var once struct {
		Entry BacklogEntry `json:"entry"`
		Draft WorkingDraft `json:"draft"`
	}
	decodeBody(t, rec, &once)

	// The entry is raised to high after the draft was made.
	high := backlogPriorityHigh
	rec = env.do(http.MethodPut, "/api/factory/backlog/"+created.ID, BacklogEntryUpdate{
		RequestID: "reattach-fail-edit", ExpectedVersion: once.Entry.Version, Priority: &high,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body.String())
	}

	// Occupy the request id the replay's priority save derives with another
	// payload, so the save conflicts.
	saved := once.Draft
	saved.Content.Title = "edited elsewhere"
	if _, err := env.drafts.Save(saved.ID, "backlog-priority:"+saved.ID+":"+high, saved.Version, saved.Content); err != nil {
		t.Fatalf("planted save: %v", err)
	}

	rec = env.do(http.MethodPost, "/api/factory/backlog/"+created.ID+"/start", backlogVersionBody{
		RequestID: "reattach-fail-start", ExpectedVersion: created.Version,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("replayed start with a conflicting draft save = %d: %s, want 409", rec.Code, rec.Body.String())
	}
	var answer struct {
		Entry *BacklogEntry `json:"entry"`
		Code  string        `json:"code"`
	}
	decodeBody(t, rec, &answer)
	if answer.Code != "conflict" || answer.Entry == nil || answer.Entry.ID != created.ID {
		t.Fatalf("conflict answer = %+v, want the started entry", answer)
	}
	if stored, err := env.drafts.Get(saved.ID); err != nil || stored.Content.Priority != "" {
		t.Fatalf("a failed draft save moved the draft's priority to %q (err %v)", stored.Content.Priority, err)
	}
}

// addNote stores one review note through the store, with the factory source the
// filing pass writes.
func (e *backlogHTTPEnv) addNote(root, requestID, title, where, severity string) BacklogEntry {
	e.t.Helper()
	entry, err := e.store.Create(BacklogEntryCreate{
		RequestID: requestID, ProjectRoot: root, Title: title,
		Notes: backlogNoteBody("", where, severity),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		e.t.Fatalf("add note %q: %v", title, err)
	}
	return entry
}

func TestBacklogListByKind(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	written := env.add(env.root, "kind-written", "Written entry")
	note := env.addNote(env.root, "kind-note", "Review note", "web/bridge/x.go:1", "nit")

	list := func(query string) []BacklogEntry {
		t.Helper()
		rec := env.do(http.MethodGet, "/api/factory/backlog?project="+env.root+query, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list%s = %d: %s", query, rec.Code, rec.Body.String())
		}
		var body struct {
			Entries []BacklogEntry `json:"entries"`
		}
		decodeBody(t, rec, &body)
		return body.Entries
	}

	// Absent means all, so an older Studio sees what it did.
	if got := list(""); len(got) != 2 {
		t.Fatalf("all entries = %v, want both", backlogHTTPTitles(got))
	}
	if got := list("&kind=all"); len(got) != 2 {
		t.Fatalf("all entries = %v, want both", backlogHTTPTitles(got))
	}
	if got := list("&kind=written"); len(got) != 1 || got[0].ID != written.ID {
		t.Fatalf("written entries = %+v, want only the written one", got)
	}
	if got := list("&kind=notes"); len(got) != 1 || got[0].ID != note.ID {
		t.Fatalf("notes = %+v, want only the review note", got)
	}
	if rec := env.do(http.MethodGet, "/api/factory/backlog?project="+env.root+"&kind=other", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown kind = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestBacklogNotesRouteRefusesAnUnknownProject(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	if rec := env.do(http.MethodGet, "/api/factory/backlog/notes?project=/not/registered", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("notes for unregistered root = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if rec := env.do(http.MethodGet, "/api/factory/backlog/notes", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("notes without project = %d, want 400", rec.Code)
	}
	// An explicit limit of zero is not the absent default: it is out of range.
	if rec := env.do(http.MethodGet, "/api/factory/backlog/notes?project="+env.root+"&limit=0", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit=0 = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if rec := env.do(http.MethodPost, "/api/factory/backlog/notes/close", BacklogNotesClose{
		RequestID: "close-unknown", ProjectRoot: "/not/registered", IDs: []string{"x"}, Reason: "no",
	}); rec.Code != http.StatusNotFound {
		t.Fatalf("close for unregistered root = %d, want 404: %s", rec.Code, rec.Body.String())
	}

	// The literal route wins over {id}: a project with a note answers its notes,
	// not an entry named "notes".
	env.addNote(env.root, "note-1", "A note", "web/bridge/x.go:1", "nit")
	rec := env.do(http.MethodGet, "/api/factory/backlog/notes?project="+env.root, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("notes = %d: %s", rec.Code, rec.Body.String())
	}
	var page BacklogNotes
	decodeBody(t, rec, &page)
	if page.Total != 1 || len(page.Notes) != 1 || page.Notes[0].Entry.Title != "A note" {
		t.Fatalf("notes page = %+v", page)
	}
}

func TestBacklogNotesCloseSkipsWhatItMayNotClose(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	open := env.addNote(env.root, "note-open", "Open note", "web/bridge/x.go:1", "nit")
	other := env.addNote(env.other, "note-other", "Other project's note", "web/bridge/x.go:2", "nit")
	written := env.add(env.root, "written-1", "Written by a person")
	dropped := env.addNote(env.root, "note-dropped", "Already dropped", "web/bridge/x.go:3", "nit")
	if _, err := env.store.Update(dropped.ID, BacklogEntryUpdate{
		RequestID: "drop-1", ExpectedVersion: dropped.Version, State: backlogDropped,
	}); err != nil {
		t.Fatalf("drop the note: %v", err)
	}

	rec := env.do(http.MethodPost, "/api/factory/backlog/notes/close", BacklogNotesClose{
		RequestID: "close-1", ProjectRoot: env.root,
		IDs:    []string{open.ID, other.ID, written.ID, dropped.ID, "no-such-id"},
		Reason: "Not worth doing",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("close = %d: %s", rec.Code, rec.Body.String())
	}
	var answer BacklogNotesClosed
	decodeBody(t, rec, &answer)
	if len(answer.Closed) != 1 || answer.Closed[0] != open.ID {
		t.Fatalf("closed = %v, want only the open note", answer.Closed)
	}
	if len(answer.Skipped) != 4 {
		t.Fatalf("skipped = %v, want the other four", answer.Skipped)
	}

	closed, err := env.store.Get(open.ID)
	if err != nil || closed.State != backlogDropped || closed.Note != "Not worth doing" {
		t.Fatalf("closed note = %+v, %v", closed, err)
	}
	if still, err := env.store.Get(other.ID); err != nil || still.State != backlogOpen {
		t.Fatalf("another project's note was touched: %+v, %v", still, err)
	}
	if still, err := env.store.Get(written.ID); err != nil || still.State != backlogOpen {
		t.Fatalf("a written entry was touched: %+v, %v", still, err)
	}
}

func TestBacklogNotesCloseReplays(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	first := env.addNote(env.root, "note-1", "First note", "web/bridge/x.go:1", "nit")
	second := env.addNote(env.root, "note-2", "Second note", "web/bridge/x.go:2", "nit")
	third := env.addNote(env.root, "note-3", "Third note", "docs/y.md:1", "should-fix")

	body := BacklogNotesClose{
		RequestID: "close-replay", ProjectRoot: env.root,
		IDs: []string{first.ID, second.ID}, Reason: "Not worth doing",
	}
	var once BacklogNotesClosed
	rec := env.do(http.MethodPost, "/api/factory/backlog/notes/close", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("close = %d: %s", rec.Code, rec.Body.String())
	}
	decodeBody(t, rec, &once)
	if len(once.Closed) != 2 || len(once.Skipped) != 0 {
		t.Fatalf("first close = %+v", once)
	}
	afterOnce, err := env.store.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}

	// The same request replays: both notes count as closed, and nothing new is
	// written.
	var again BacklogNotesClosed
	rec = env.do(http.MethodPost, "/api/factory/backlog/notes/close", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("repeated close = %d: %s", rec.Code, rec.Body.String())
	}
	decodeBody(t, rec, &again)
	if len(again.Closed) != 2 || len(again.Skipped) != 0 {
		t.Fatalf("repeated close = %+v", again)
	}
	if replayed, err := env.store.Get(first.ID); err != nil || replayed.Version != afterOnce.Version {
		t.Fatalf("replay wrote again: %+v, %v", replayed, err)
	}

	// A repeat that names one more note finishes the rest: what it closed
	// before counts as closed, and the new one is dropped.
	body.IDs = []string{first.ID, second.ID, third.ID}
	var finished BacklogNotesClosed
	rec = env.do(http.MethodPost, "/api/factory/backlog/notes/close", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("finishing close = %d: %s", rec.Code, rec.Body.String())
	}
	decodeBody(t, rec, &finished)
	if len(finished.Closed) != 3 || len(finished.Skipped) != 0 {
		t.Fatalf("finishing close = %+v", finished)
	}
	if got, err := env.store.Get(third.ID); err != nil || got.State != backlogDropped {
		t.Fatalf("third note = %+v, %v", got, err)
	}
}
