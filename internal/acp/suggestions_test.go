package acp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

// suggestionStoreStub is a SuggestionStore that records every call and returns
// the scripted rows or errors.
type suggestionStoreStub struct {
	mu sync.Mutex

	rows         []db.Suggestion
	listErr      error
	getRow       db.Suggestion
	getErr       error
	edited       db.Suggestion
	editErr      error
	approved     db.Suggestion
	approveErr   error
	dismissed    db.Suggestion
	dismissErr   error
	undone       db.Suggestion
	undoErr      error
	reviewed     string
	archive      map[string]map[int]bool
	memoryStatus db.SuggestionMemoryStatus

	calls         []string
	lastProjectID int64
	lastID        int64
	lastRevision  int64
	lastLesson    string
	lastKind      string
}

func (s *suggestionStoreStub) record(name string, projectID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, name)
	s.lastProjectID = projectID
}

func (s *suggestionStoreStub) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *suggestionStoreStub) ListSuggestions(ctx context.Context, projectID int64) ([]db.Suggestion, error) {
	s.record("ListSuggestions", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows, s.listErr
}

func (s *suggestionStoreStub) GetSuggestion(ctx context.Context, projectID, id int64) (db.Suggestion, error) {
	s.record("GetSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = id
	return s.getRow, s.getErr
}

func (s *suggestionStoreStub) EditSuggestion(ctx context.Context, projectID, id, revision int64, lesson, kind string, now time.Time) (db.Suggestion, error) {
	s.record("EditSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision, s.lastLesson, s.lastKind = id, revision, lesson, kind
	return s.edited, s.editErr
}

func (s *suggestionStoreStub) ApproveSuggestion(ctx context.Context, projectID, id, revision int64, workspace string, now time.Time) (db.Suggestion, error) {
	s.record("ApproveSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision = id, revision
	return s.approved, s.approveErr
}

func (s *suggestionStoreStub) DismissSuggestion(ctx context.Context, projectID, id, revision int64, now time.Time) (db.Suggestion, error) {
	s.record("DismissSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID, s.lastRevision = id, revision
	return s.dismissed, s.dismissErr
}

func (s *suggestionStoreStub) UndoSuggestion(ctx context.Context, projectID, id int64, now time.Time) (db.Suggestion, error) {
	s.record("UndoSuggestion", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = id
	return s.undone, s.undoErr
}

func (s *suggestionStoreStub) ReviewedLesson(ctx context.Context, projectID, suggestionID int64) (string, error) {
	s.record("ReviewedLesson", projectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastID = suggestionID
	return s.reviewed, nil
}

func (s *suggestionStoreStub) GenerationTurnExists(generationID string, turnSeq int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.archive[generationID][turnSeq], nil
}

func (s *suggestionStoreStub) SuggestionMemoryStatus(ctx context.Context, row db.Suggestion) (db.SuggestionMemoryStatus, error) {
	s.record("SuggestionMemoryStatus", row.ProjectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memoryStatus == "" {
		return db.SuggestionMemoryUnknown, nil
	}
	return s.memoryStatus, nil
}

// newSuggestionAgent serves the suggestion handlers over one session whose
// service carries stub as its ledger, and returns the manager.
func newSuggestionAgent(t *testing.T, stub *suggestionStoreStub) *SuggestionManager {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{Logger: logger})
	_, sess := service.New(service.Deps{State: state, ProjectID: 42, Suggestions: stub})
	return NewSuggestionManager(SuggestionManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return sess, id == "s1"
		},
	})
}

func suggestionCall(t *testing.T, params any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func intPtr(v int) *int { return &v }

func TestSuggestionEvidenceDispatchScope(t *testing.T) {
	src := db.SuggestionSource{
		ReflectionID: 4, SessionID: "sess-1", Generation: "gen-1", Rationale: "because",
		Turns: []string{"5"},
	}
	row := db.Suggestion{
		ID: 8, State: db.SuggestionStateApproved, Lesson: "lesson", Kind: "fact", Revision: 2,
		Sources: []db.SuggestionSource{src}, MemoryID: 11,
	}
	stub := &suggestionStoreStub{getRow: row}
	mgr := newSuggestionAgent(t, stub)

	res, err := mgr.Evidence(context.Background(), suggestionCall(t, acpwire.SuggestionEvidenceParams{
		SessionID: "s1", ID: 8, SourceIndex: intPtr(0), CitationIndex: intPtr(0),
	}))
	if err != nil {
		t.Fatalf("Evidence: %v", err)
	}
	ev, ok := res.(acpwire.SuggestionEvidence)
	if !ok {
		t.Fatalf("Evidence result type = %T, want SuggestionEvidence", res)
	}
	if ev.Available || ev.Text != "" || ev.Role != "" {
		t.Fatalf("unavailable evidence = %+v, want no text or metadata", ev)
	}
	if stub.lastProjectID != 42 || stub.lastID != 8 {
		t.Fatalf("recorded project/id = %d/%d, want the session's 42 and id 8", stub.lastProjectID, stub.lastID)
	}
	before := len(stub.called())

	bad := []struct {
		name   string
		params acpwire.SuggestionEvidenceParams
	}{
		{"missing sourceIndex", acpwire.SuggestionEvidenceParams{SessionID: "s1", ID: 8, CitationIndex: intPtr(0)}},
		{"missing citationIndex", acpwire.SuggestionEvidenceParams{SessionID: "s1", ID: 8, SourceIndex: intPtr(0)}},
		{"negative sourceIndex", acpwire.SuggestionEvidenceParams{SessionID: "s1", ID: 8, SourceIndex: intPtr(-1), CitationIndex: intPtr(0)}},
		{"negative citationIndex", acpwire.SuggestionEvidenceParams{SessionID: "s1", ID: 8, SourceIndex: intPtr(0), CitationIndex: intPtr(-1)}},
		{"unknown session", acpwire.SuggestionEvidenceParams{SessionID: "unknown", ID: 8, SourceIndex: intPtr(0), CitationIndex: intPtr(0)}},
	}
	for _, tc := range bad {
		_, err := mgr.Evidence(context.Background(), suggestionCall(t, tc.params))
		if err == nil {
			t.Fatalf("%s: Evidence succeeded, want an error", tc.name)
		}
		if strings.Contains(err.Error(), "because") {
			t.Fatalf("%s: error leaked source rationale: %v", tc.name, err)
		}
	}
	if got := len(stub.called()); got != before {
		t.Fatalf("bad selectors reached the session: %v", stub.called())
	}
}

func TestSuggestionManagerListForwardsToTheSession(t *testing.T) {
	stub := &suggestionStoreStub{rows: []db.Suggestion{
		{ID: 1, State: db.SuggestionStatePending, Lesson: "pending lesson", Kind: "fact", Revision: 1},
		{ID: 2, State: db.SuggestionStateDismissed, Lesson: "resolved lesson", Kind: "fact", Revision: 2},
	}}
	mgr := newSuggestionAgent(t, stub)
	res, err := mgr.List(context.Background(), suggestionCall(t, acpwire.ControlParams{SessionID: "s1"}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	result, ok := res.(acpwire.SuggestionsResult)
	if !ok {
		t.Fatalf("List result type = %T, want SuggestionsResult", res)
	}
	if len(result.Pending) != 1 || len(result.Resolved) != 1 {
		t.Fatalf("pending/resolved = %d/%d, want 1/1", len(result.Pending), len(result.Resolved))
	}
	if result.Pending[0].ID != 1 || result.Resolved[0].ID != 2 {
		t.Fatalf("entries = %+v / %+v, want the stub's rows", result.Pending, result.Resolved)
	}
	if stub.lastProjectID != 42 {
		t.Fatalf("project id = %d, want the session's 42", stub.lastProjectID)
	}
}

func TestSuggestionManagerEditForwardsRevisionAndKind(t *testing.T) {
	stub := &suggestionStoreStub{edited: db.Suggestion{ID: 7, State: db.SuggestionStatePending, Lesson: "edited", Kind: "decision", Revision: 3}}
	mgr := newSuggestionAgent(t, stub)
	res, err := mgr.Edit(context.Background(), suggestionCall(t, acpwire.SuggestionEditParams{
		SessionID: "s1", ID: 7, Revision: 2, Lesson: "edited", Kind: "decision",
	}))
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	result, ok := res.(acpwire.SuggestionResult)
	if !ok || result.Entry.ID != 7 || result.Entry.Revision != 3 {
		t.Fatalf("Edit result = %#v, want the committed entry", res)
	}
	if stub.lastID != 7 || stub.lastRevision != 2 || stub.lastLesson != "edited" || stub.lastKind != "decision" {
		t.Fatalf("recorded = %d/%d/%q/%q, want 7/2/edited/decision",
			stub.lastID, stub.lastRevision, stub.lastLesson, stub.lastKind)
	}
}

func TestSuggestionManagerApproveForwardsRevision(t *testing.T) {
	src := db.SuggestionSource{ReflectionID: 4, SessionID: "sess-1", Generation: "gen-arch", Turns: []string{"5"}}
	stub := &suggestionStoreStub{
		getRow:   db.Suggestion{ID: 8, State: db.SuggestionStatePending, Lesson: "pending", Kind: "fact", Revision: 1, Sources: []db.SuggestionSource{src}},
		approved: db.Suggestion{ID: 8, State: db.SuggestionStateApproved, Lesson: "pending", Kind: "fact", Revision: 2, MemoryID: 11},
		archive:  map[string]map[int]bool{"gen-arch": {5: true}},
	}
	mgr := newSuggestionAgent(t, stub)
	res, err := mgr.Approve(context.Background(), suggestionCall(t, acpwire.SuggestionDecisionParams{SessionID: "s1", ID: 8, Revision: 1}))
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	result, ok := res.(acpwire.SuggestionResult)
	if !ok || result.Entry.State != db.SuggestionStateApproved || result.Entry.MemoryID != 11 {
		t.Fatalf("Approve result = %#v, want the approved entry", res)
	}
	if stub.lastID != 8 || stub.lastRevision != 1 {
		t.Fatalf("recorded id/revision = %d/%d, want 8/1", stub.lastID, stub.lastRevision)
	}
}

func TestSuggestionManagerDismissForwardsRevision(t *testing.T) {
	stub := &suggestionStoreStub{dismissed: db.Suggestion{ID: 9, State: db.SuggestionStateDismissed, Lesson: "dismissed", Kind: "fact", Revision: 2}}
	mgr := newSuggestionAgent(t, stub)
	res, err := mgr.Dismiss(context.Background(), suggestionCall(t, acpwire.SuggestionDecisionParams{SessionID: "s1", ID: 9, Revision: 1}))
	if err != nil {
		t.Fatalf("Dismiss: %v", err)
	}
	result, ok := res.(acpwire.SuggestionResult)
	if !ok || result.Entry.State != db.SuggestionStateDismissed {
		t.Fatalf("Dismiss result = %#v, want the dismissed entry", res)
	}
	if stub.lastID != 9 || stub.lastRevision != 1 {
		t.Fatalf("recorded id/revision = %d/%d, want 9/1", stub.lastID, stub.lastRevision)
	}
}

func TestSuggestionManagerUndoForwardsID(t *testing.T) {
	stub := &suggestionStoreStub{undone: db.Suggestion{ID: 10, State: db.SuggestionStateUndone, Lesson: "undone", Kind: "fact", Revision: 3}}
	mgr := newSuggestionAgent(t, stub)
	res, err := mgr.Undo(context.Background(), suggestionCall(t, acpwire.SuggestionUndoParams{SessionID: "s1", ID: 10}))
	if err != nil {
		t.Fatalf("Undo: %v", err)
	}
	result, ok := res.(acpwire.SuggestionResult)
	if !ok || result.Entry.State != db.SuggestionStateUndone {
		t.Fatalf("Undo result = %#v, want the undone entry", res)
	}
	if stub.lastID != 10 {
		t.Fatalf("recorded id = %d, want 10", stub.lastID)
	}
}

func TestSuggestionManagerUnknownSessionIsInvalidParams(t *testing.T) {
	stub := &suggestionStoreStub{}
	mgr := newSuggestionAgent(t, stub)
	_, err := mgr.Edit(context.Background(), suggestionCall(t, acpwire.SuggestionEditParams{
		SessionID: "unknown", ID: 1, Revision: 1, Lesson: "l", Kind: "fact",
	}))
	assertInvalidParams(t, "Edit", err)
	if !strings.Contains(err.Error(), acpwire.MethodSuggestionEdit) {
		t.Fatalf("error %q does not name the method", err.Error())
	}
	if calls := stub.called(); len(calls) != 0 {
		t.Fatalf("stub calls = %v, want none", calls)
	}
}

func TestSuggestionMethodsAreRegistered(t *testing.T) {
	liveSrc := db.SuggestionSource{SessionID: "sess-1", Generation: "gen-arch", Turns: []string{"5"}}
	stub := &suggestionStoreStub{
		rows:      []db.Suggestion{{ID: 1, State: db.SuggestionStatePending, Lesson: "pending", Kind: "fact", Revision: 1}},
		getRow:    db.Suggestion{ID: 1, State: db.SuggestionStatePending, Lesson: "pending", Kind: "fact", Revision: 1, Sources: []db.SuggestionSource{liveSrc}},
		edited:    db.Suggestion{ID: 1, State: db.SuggestionStatePending, Lesson: "edited", Kind: "fact", Revision: 2},
		approved:  db.Suggestion{ID: 1, State: db.SuggestionStateApproved, Lesson: "pending", Kind: "fact", Revision: 2},
		dismissed: db.Suggestion{ID: 1, State: db.SuggestionStateDismissed, Lesson: "pending", Kind: "fact", Revision: 2},
		undone:    db.Suggestion{ID: 1, State: db.SuggestionStateUndone, Lesson: "pending", Kind: "fact", Revision: 3},
		archive:   map[string]map[int]bool{"gen-arch": {5: true}},
	}
	mgr := newSuggestionAgent(t, stub)
	client, agent := io.Pipe()
	_ = client
	srv := NewServer(client, agent, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	registerSuggestions(srv, mgr)

	calls := []struct {
		method string
		params any
	}{
		{acpwire.MethodSuggestionList, acpwire.ControlParams{SessionID: "s1"}},
		{acpwire.MethodSuggestionEdit, acpwire.SuggestionEditParams{SessionID: "s1", ID: 1, Revision: 1, Lesson: "edited", Kind: "fact"}},
		{acpwire.MethodSuggestionApprove, acpwire.SuggestionDecisionParams{SessionID: "s1", ID: 1, Revision: 1}},
		{acpwire.MethodSuggestionDismiss, acpwire.SuggestionDecisionParams{SessionID: "s1", ID: 1, Revision: 1}},
		{acpwire.MethodSuggestionUndo, acpwire.SuggestionUndoParams{SessionID: "s1", ID: 1}},
		{acpwire.MethodSuggestionEvidence, acpwire.SuggestionEvidenceParams{
			SessionID: "s1", ID: 1, SourceIndex: intPtr(0), CitationIndex: intPtr(0),
		}},
	}
	for _, c := range calls {
		handler, ok := srv.handlers[c.method]
		if !ok {
			t.Fatalf("%s is not registered", c.method)
		}
		res, err := handler(context.Background(), suggestionCall(t, c.params))
		if err != nil {
			t.Fatalf("%s: %v", c.method, err)
		}
		if res == nil {
			t.Fatalf("%s returned nil, want a result", c.method)
		}
	}

	coded := &acpwire.Error{Code: acpwire.CodeInvalidParams, Message: "a coded failure"}
	stub.mu.Lock()
	stub.listErr = coded
	stub.mu.Unlock()
	_, err := srv.handlers[acpwire.MethodSuggestionList](context.Background(), suggestionCall(t, acpwire.ControlParams{SessionID: "s1"}))
	var wireErr *acpwire.Error
	if !errors.As(err, &wireErr) || wireErr.Message != "a coded failure" {
		t.Fatalf("a coded failure = %#v, want its message kept", err)
	}
}
