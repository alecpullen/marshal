package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

// suggestionStub is a SuggestionStore that records every call and returns the
// scripted rows or errors.
type suggestionStub struct {
	mu sync.Mutex

	rows        []db.Suggestion
	listErr     error
	getRow      db.Suggestion
	getErr      error
	editRow     db.Suggestion
	editErr     error
	approveRow  db.Suggestion
	approveErr  error
	dismissRow  db.Suggestion
	dismissErr  error
	undoRow     db.Suggestion
	undoErr     error
	reviewed    string
	reviewedErr error
	archived    map[string]map[int]bool

	calls         []string
	lastProjectID int64
	lastID        int64
	lastRevision  int64
	lastLesson    string
	lastKind      string
	lastWorkspace string
}

func (s *suggestionStub) record(name string, projectID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, name)
	s.lastProjectID = projectID
}

func (s *suggestionStub) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *suggestionStub) ListSuggestions(ctx context.Context, projectID int64) ([]db.Suggestion, error) {
	s.record("ListSuggestions", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows, s.listErr
}

func (s *suggestionStub) GetSuggestion(ctx context.Context, projectID, id int64) (db.Suggestion, error) {
	s.record("GetSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = id
	return s.getRow, s.getErr
}

func (s *suggestionStub) EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (db.Suggestion, error) {
	s.record("EditSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision, s.lastLesson, s.lastKind = id, revision, lesson, kind
	return s.editRow, s.editErr
}

func (s *suggestionStub) ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (db.Suggestion, error) {
	s.record("ApproveSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision, s.lastWorkspace = id, revision, workspace
	return s.approveRow, s.approveErr
}

func (s *suggestionStub) DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (db.Suggestion, error) {
	s.record("DismissSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision = id, revision
	return s.dismissRow, s.dismissErr
}

func (s *suggestionStub) UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (db.Suggestion, error) {
	s.record("UndoSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = id
	return s.undoRow, s.undoErr
}

func (s *suggestionStub) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error) {
	s.record("ReviewedLesson", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = suggestionID
	return s.reviewed, s.reviewedErr
}

func (s *suggestionStub) GenerationTurnExists(generationID string, turnSeq int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.archived[generationID][turnSeq], nil
}

func liveTurnRef(t *testing.T, state *session.State, text string) string {
	t.Helper()
	state.AddMessage(session.RoleUser, text, session.ContentTypePlain)
	msgs := state.Messages()
	return strconv.FormatInt(msgs[len(msgs)-1].ID, 10)
}

func TestSuggestionsListsPendingAndResolvedWithSources(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-list")
	ref := liveTurnRef(t, state, "verify in isolation")
	src := db.SuggestionSource{ReflectionID: 4, SessionID: "sess-1", Generation: "gen-1", Rationale: "because", Turns: []string{ref}}
	stub := &suggestionStub{rows: []db.Suggestion{
		{ID: 1, State: db.SuggestionStatePending, Lesson: "first pending", Kind: "fact", Revision: 1, Sources: []db.SuggestionSource{src}},
		{ID: 2, State: db.SuggestionStatePending, Lesson: "second pending", Kind: "decision", Revision: 1, Sources: []db.SuggestionSource{src}},
		{ID: 3, State: db.SuggestionStateDismissed, Lesson: "resolved", Kind: "fact", Revision: 2, Sources: []db.SuggestionSource{src}},
	}}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})

	res, err := sess.Suggestions(context.Background())
	if err != nil {
		t.Fatalf("Suggestions: %v", err)
	}
	if len(res.Pending) != 2 || len(res.Resolved) != 1 {
		t.Fatalf("pending/resolved = %d/%d, want 2/1", len(res.Pending), len(res.Resolved))
	}
	if res.Pending[0].ID != 1 || res.Pending[1].ID != 2 || res.Resolved[0].ID != 3 {
		t.Fatalf("order = %+v / %+v, want store order", res.Pending, res.Resolved)
	}
	for _, entry := range append(append([]acpwire.SuggestionEntry(nil), res.Pending...), res.Resolved...) {
		if !entry.SourceAvailable {
			t.Fatalf("entry %d unavailable, want available", entry.ID)
		}
		if len(entry.Sources) != 1 || len(entry.Sources[0].Citations) != 1 {
			t.Fatalf("entry %d sources = %+v", entry.ID, entry.Sources)
		}
		if c := entry.Sources[0].Citations[0]; c.Turn != ref || !c.Accessible || c.Generation != "gen-1" {
			t.Fatalf("entry %d citation = %+v, want accessible %s", entry.ID, c, ref)
		}
	}
	if stub.lastProjectID != 42 {
		t.Fatalf("project id = %d, want the session's 42", stub.lastProjectID)
	}
}

func TestSuggestionsWithoutALedgerIsUnavailable(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{Logger: logger})
	_, sess := New(Deps{State: state})
	if _, err := sess.Suggestions(context.Background()); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("Suggestions = %v, want CodeNoDatabase", err)
	}
	if _, err := sess.EditSuggestion(context.Background(), 1, 1, "text", "fact"); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("EditSuggestion = %v, want CodeNoDatabase", err)
	}
	if _, err := sess.UndoSuggestion(context.Background(), 1); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("UndoSuggestion = %v, want CodeNoDatabase", err)
	}
}

func TestApproveSuggestionRefusesWhenEveryCitationIsGone(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-gone")
	liveTurnRef(t, state, "a completed turn")
	src := db.SuggestionSource{ReflectionID: 4, SessionID: "sess-1", Generation: "gen-gone", Rationale: "because", Turns: []string{"99"}}
	stub := &suggestionStub{
		getRow: db.Suggestion{ID: 5, State: db.SuggestionStatePending, Lesson: "gone source", Kind: "fact", Revision: 1, Sources: []db.SuggestionSource{src}},
	}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	if _, err := sess.ApproveSuggestion(context.Background(), 5, 1); !acpclient.IsCode(err, acpwire.CodeInvalidParams) {
		t.Fatalf("ApproveSuggestion = %v, want CodeInvalidParams", err)
	}
	for _, name := range stub.called() {
		if name == "ApproveSuggestion" {
			t.Fatal("the stub's approve was called for an unavailable source")
		}
	}
}

func TestApproveSuggestionAcceptsAnArchivedCitation(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-archived")
	liveTurnRef(t, state, "a completed turn")
	src := db.SuggestionSource{ReflectionID: 4, SessionID: "sess-1", Generation: "gen-arch", Rationale: "because", Turns: []string{"5"}}
	row := db.Suggestion{ID: 6, State: db.SuggestionStateApproved, Lesson: "archived source", Kind: "fact", Revision: 2, Sources: []db.SuggestionSource{src}}
	stub := &suggestionStub{
		getRow:     db.Suggestion{ID: 6, State: db.SuggestionStatePending, Lesson: "archived source", Kind: "fact", Revision: 1, Sources: []db.SuggestionSource{src}},
		approveRow: row,
		archived:   map[string]map[int]bool{"gen-arch": {5: true}},
	}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	res, err := sess.ApproveSuggestion(context.Background(), 6, 1)
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if res.Entry.ID != 6 || res.Entry.State != db.SuggestionStateApproved {
		t.Fatalf("result = %+v, want the committed entry", res.Entry)
	}
	approveCalls := 0
	for _, name := range stub.called() {
		if name == "ApproveSuggestion" {
			approveCalls++
		}
	}
	if approveCalls != 1 || stub.lastRevision != 1 {
		t.Fatalf("approve calls = %d, revision = %d, want 1 at revision 1", approveCalls, stub.lastRevision)
	}
}

func TestEditSuggestionPassesTheRevision(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-edit")
	stub := &suggestionStub{
		editRow: db.Suggestion{ID: 7, State: db.SuggestionStatePending, Lesson: "edited", Kind: "decision", Revision: 3},
	}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	if _, err := sess.EditSuggestion(context.Background(), 7, 2, "edited", "decision"); err != nil {
		t.Fatalf("EditSuggestion: %v", err)
	}
	if stub.lastID != 7 || stub.lastRevision != 2 || stub.lastLesson != "edited" || stub.lastKind != "decision" {
		t.Fatalf("recorded id/revision/lesson/kind = %d/%d/%q/%q", stub.lastID, stub.lastRevision, stub.lastLesson, stub.lastKind)
	}
	if stub.lastProjectID != 42 {
		t.Fatalf("project id = %d, want the session's 42", stub.lastProjectID)
	}
}

func TestDismissSuggestionPassesTheRevision(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-dismiss")
	stub := &suggestionStub{
		dismissRow: db.Suggestion{ID: 8, State: db.SuggestionStateDismissed, Lesson: "dismissed", Kind: "fact", Revision: 2},
	}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	if _, err := sess.DismissSuggestion(context.Background(), 8, 1); err != nil {
		t.Fatalf("DismissSuggestion: %v", err)
	}
	if stub.lastID != 8 || stub.lastRevision != 1 || stub.lastProjectID != 42 {
		t.Fatalf("recorded id/revision/project = %d/%d/%d, want 8/1/42", stub.lastID, stub.lastRevision, stub.lastProjectID)
	}
}

func TestUndoSuggestionPassesTheIDAndMapsUnsafeUndo(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-undo")
	stub := &suggestionStub{undoErr: db.ErrUndoUnsafe}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	_, err := sess.UndoSuggestion(context.Background(), 9)
	if !acpclient.IsCode(err, acpwire.CodeInvalidParams) {
		t.Fatalf("UndoSuggestion = %v, want CodeInvalidParams", err)
	}
	if stub.lastID != 9 || stub.lastProjectID != 42 {
		t.Fatalf("recorded id/project = %d/%d, want 9/42", stub.lastID, stub.lastProjectID)
	}
	if msg := err.Error(); msg != "undo is unsafe: the memory changed since approval" {
		t.Fatalf("message = %q, want the unsafe-undo sentence", msg)
	}
}

func TestSuggestionErrorsMapToInvalidParams(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{db.ErrSuggestionStale, "suggestion revision is stale"},
		{db.ErrSuggestionState, "suggestion state does not allow this action"},
		{db.ErrUndoUnsafe, "undo is unsafe: the memory changed since approval"},
		{db.ErrSuggestionKind, "kind must be fact, architecture or decision"},
		{db.ErrSuggestionLesson, "lesson text is empty"},
		{db.ErrSuggestionNotFound, "unknown suggestion"},
	}
	for _, tc := range cases {
		mapped := suggestionError(tc.err)
		if !acpclient.IsCode(mapped, acpwire.CodeInvalidParams) {
			t.Fatalf("%v mapped to %v, want CodeInvalidParams", tc.err, mapped)
		}
		if mapped.Error() != tc.want {
			t.Fatalf("%v mapped to %q, want %q", tc.err, mapped.Error(), tc.want)
		}
	}
	plain := errors.New("something else")
	if mapped := suggestionError(plain); mapped != plain {
		t.Fatalf("plain error mapped to %v, want unchanged", mapped)
	}
}

func TestReviewedLessonPassesTheProjectAndMutatesNothing(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-reviewed")
	stub := &suggestionStub{reviewed: "reviewed lesson text"}
	_, sess := New(Deps{State: state, ProjectID: 42, Suggestions: stub})
	lesson, err := sess.ReviewedLesson(context.Background(), 12, 34)
	if err != nil {
		t.Fatalf("ReviewedLesson: %v", err)
	}
	if lesson != "reviewed lesson text" {
		t.Fatalf("lesson = %q, want the stub's text", lesson)
	}
	called := stub.called()
	if len(called) != 1 || called[0] != "ReviewedLesson" {
		t.Fatalf("calls = %v, want only ReviewedLesson", called)
	}
	if stub.lastProjectID != 12 || stub.lastID != 34 {
		t.Fatalf("recorded project/id = %d/%d, want the passed 12/34", stub.lastProjectID, stub.lastID)
	}
}

var _ SuggestionLessonSource = (*Session)(nil)

func TestServiceSatisfiesML03SuggestionLessonSource(t *testing.T) {
	state, _ := newReflectState(t, "suggestion-seam")
	stub := &suggestionStub{reviewed: "seam lesson"}
	_, sess := New(Deps{State: state, Suggestions: stub})
	if sess.suggestionLessons != SuggestionLessonSource(sess) {
		t.Fatalf("suggestionLessons = %v, want the session itself when Deps carries none", sess.suggestionLessons)
	}
	lesson, err := sess.suggestionLessons.ReviewedLesson(context.Background(), 42, 7)
	if err != nil {
		t.Fatalf("ReviewedLesson through the seam: %v", err)
	}
	if lesson != "seam lesson" {
		t.Fatalf("seam lesson = %q, want the stub's text", lesson)
	}
}
