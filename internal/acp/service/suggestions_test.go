package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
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

	rows         []db.Suggestion
	listErr      error
	getRow       db.Suggestion
	getErr       error
	editRow      db.Suggestion
	editErr      error
	approveRow   db.Suggestion
	approveErr   error
	dismissRow   db.Suggestion
	dismissErr   error
	undoRow      db.Suggestion
	undoErr      error
	reviewed     string
	reviewedErr  error
	archived     map[string]map[int]bool
	memoryStatus db.SuggestionMemoryStatus
	memoryErr    error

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

func (s *suggestionStub) SuggestionMemoryStatus(ctx context.Context, row db.Suggestion) (db.SuggestionMemoryStatus, error) {
	s.record("SuggestionMemoryStatus", row.ProjectID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memoryStatus == "" {
		return db.SuggestionMemoryUnknown, s.memoryErr
	}
	return s.memoryStatus, s.memoryErr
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
	for _, entry := range res.Pending {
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
	// A resolved row without durable proof is unverified: its legacy rationale
	// is not exposed.
	for _, entry := range res.Resolved {
		if entry.SourceAvailable {
			t.Fatalf("resolved entry %d available without proof, want unavailable", entry.ID)
		}
		if len(entry.Sources) != 1 || len(entry.Sources[0].Citations) != 1 {
			t.Fatalf("resolved entry %d sources = %+v", entry.ID, entry.Sources)
		}
		if entry.Sources[0].EvidenceVerified || entry.Sources[0].Rationale != "" {
			t.Fatalf("resolved entry %d source = %+v, want unverified rationale stripped", entry.ID, entry.Sources[0])
		}
		if c := entry.Sources[0].Citations[0]; c.Accessible {
			t.Fatalf("resolved entry %d citation = %+v, want inaccessible", entry.ID, c)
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

// seededSuggestion is one pending suggestion whose source carries durable proof
// in a real project database.
type seededSuggestion struct {
	state        *session.State
	db           *db.DB
	projectID    int64
	sessionID    string
	row          db.Suggestion
	turns        []string
	userText     string
	reflectionID int64
}

// seedSuggestionProof persists one reflection whose lesson cites the given user
// messages, with the durable citation map bound as AddReflectionQueued does.
func seedSuggestionProof(t *testing.T, sessionID, lesson string, userTexts ...string) seededSuggestion {
	t.Helper()
	state, dbConn := newReflectState(t, sessionID)
	projectID := reflectProjectID(t, dbConn)
	now := time.Unix(200, 0).UTC()
	if err := dbConn.BeginGeneration(db.Generation{ID: "gen-1", SessionID: sessionID, Seq: 1, StartedAt: now}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	turns := make([]string, 0, len(userTexts))
	for _, text := range userTexts {
		state.AddMessage(session.RoleUser, text, session.ContentTypePlain)
		msgs := state.Messages()
		turns = append(turns, strconv.FormatInt(msgs[len(msgs)-1].ID, 10))
	}
	candidate := session.ReflectionCandidate{
		Generation: "gen-1",
		FirstTurn:  turns[0],
		LastTurn:   turns[len(turns)-1],
		Lessons: []session.ReflectionLesson{
			{Lesson: lesson, Rationale: "rationale for lesson", Turns: turns},
		},
	}
	msg, outcomes, err := state.AddReflectionQueued("Reflection body", candidate, projectID, "")
	if err != nil {
		t.Fatalf("AddReflectionQueued: %v", err)
	}
	if len(outcomes) != 1 || outcomes[0].Action != db.QueueQueued {
		t.Fatalf("outcomes = %+v, want one queued", outcomes)
	}
	row, err := dbConn.GetSuggestion(context.Background(), projectID, outcomes[0].SuggestionID)
	if err != nil {
		t.Fatalf("GetSuggestion: %v", err)
	}
	return seededSuggestion{
		state:        state,
		db:           dbConn,
		projectID:    projectID,
		sessionID:    sessionID,
		row:          row,
		turns:        turns,
		userText:     userTexts[0],
		reflectionID: msg.DBID,
	}
}

func TestResolvedSuggestionStatusAndEvidence(t *testing.T) {
	ctx := context.Background()
	resolvedAt := time.Unix(400, 0).UTC()

	t.Run("mixed citations and projection", func(t *testing.T) {
		seed := seedSuggestionProof(t, "suggestion-mixed", "check the package first", "first question", "second question")
		approved, err := seed.db.ApproveSuggestion(ctx, seed.projectID, seed.row.ID, 1, "", resolvedAt)
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}
		// Drop durable proof for the second citation only.
		mixed := approved
		mixed.Sources = append([]db.SuggestionSource(nil), approved.Sources...)
		src := mixed.Sources[0]
		src.MessageIDs = map[string]int64{seed.turns[0]: src.MessageIDs[seed.turns[0]]}
		mixed.Sources[0] = src

		stub := &suggestionStub{rows: []db.Suggestion{mixed}, getRow: mixed, memoryStatus: db.SuggestionMemoryMatch}
		_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID, Suggestions: stub})
		res, err := sess.Suggestions(ctx)
		if err != nil {
			t.Fatalf("Suggestions: %v", err)
		}
		if len(res.Resolved) != 1 {
			t.Fatalf("resolved = %+v, want one", res.Resolved)
		}
		entry := res.Resolved[0]
		if entry.MemoryStatus != string(db.SuggestionMemoryMatch) {
			t.Fatalf("memory status = %q, want %q", entry.MemoryStatus, db.SuggestionMemoryMatch)
		}
		if len(entry.Sources) != 1 || len(entry.Sources[0].Citations) != 2 {
			t.Fatalf("sources = %+v, want one source with two citations", entry.Sources)
		}
		if entry.Sources[0].EvidenceVerified {
			t.Fatal("mixed evidence reported verified")
		}
		if entry.Sources[0].Rationale != "" {
			t.Fatalf("mixed evidence rationale = %q, want stripped", entry.Sources[0].Rationale)
		}
		if !entry.Sources[0].Citations[0].Accessible || entry.Sources[0].Citations[1].Accessible {
			t.Fatalf("citations = %+v, want first accessible and second not", entry.Sources[0].Citations)
		}

		ev, err := sess.SuggestionEvidence(ctx, mixed.ID, 0, 0)
		if err != nil || !ev.Available || ev.Role != "user" || ev.Text != "first question" {
			t.Fatalf("first evidence = %+v, %v, want the cited user turn", ev, err)
		}
		ev, err = sess.SuggestionEvidence(ctx, mixed.ID, 0, 1)
		if err != nil || ev.Available || ev.Text != "" || ev.Role != "" {
			t.Fatalf("unverified evidence = %+v, %v, want unavailable with no text", ev, err)
		}
		if ev, err = sess.SuggestionEvidence(ctx, mixed.ID, 1, 0); err != nil || ev.Available {
			t.Fatalf("out-of-range source = %+v, %v, want unavailable", ev, err)
		}
		if ev, err = sess.SuggestionEvidence(ctx, mixed.ID, 0, 9); err != nil || ev.Available {
			t.Fatalf("out-of-range citation = %+v, %v, want unavailable", ev, err)
		}

		// A pending row refuses evidence even with a stored source.
		stub.getRow = seed.row
		if ev, err = sess.SuggestionEvidence(ctx, seed.row.ID, 0, 0); err != nil || ev.Available || ev.Text != "" {
			t.Fatalf("pending evidence = %+v, %v, want unavailable", ev, err)
		}
		// A missing row does not resolve.
		stub.getErr = db.ErrSuggestionNotFound
		if ev, err = sess.SuggestionEvidence(ctx, 9999, 0, 0); err != nil || ev.Available {
			t.Fatalf("missing row evidence = %+v, %v, want unavailable", ev, err)
		}

		// Full proof verifies both citations and keeps the rationale.
		stub.getErr = nil
		stub.rows = []db.Suggestion{approved}
		res, err = sess.Suggestions(ctx)
		if err != nil {
			t.Fatalf("Suggestions: %v", err)
		}
		full := res.Resolved[0]
		if !full.Sources[0].EvidenceVerified || full.Sources[0].Rationale == "" {
			t.Fatalf("full source = %+v, want verified with rationale", full.Sources[0])
		}
		// A status read failure is unverified, never a positive claim.
		stub.memoryErr = errors.New("memory read failed")
		res, err = sess.Suggestions(ctx)
		if err != nil {
			t.Fatalf("Suggestions with status failure: %v", err)
		}
		if got := res.Resolved[0].MemoryStatus; got != string(db.SuggestionMemoryUnknown) {
			t.Fatalf("status on failure = %q, want %q", got, db.SuggestionMemoryUnknown)
		}
	})

	t.Run("covered and dismissed", func(t *testing.T) {
		seed := seedSuggestionProof(t, "suggestion-covered", "already covered lesson", "cited question")
		covered := seed.row
		covered.State = db.SuggestionStateCovered
		covered.MemoryID = 0
		dismissed := seed.row
		dismissed.ID++
		dismissed.State = db.SuggestionStateDismissed
		stub := &suggestionStub{rows: []db.Suggestion{covered, dismissed}}
		_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID, Suggestions: stub})
		res, err := sess.Suggestions(ctx)
		if err != nil {
			t.Fatalf("Suggestions: %v", err)
		}
		if len(res.Resolved) != 2 {
			t.Fatalf("resolved = %+v, want two", res.Resolved)
		}
		for _, entry := range res.Resolved {
			if entry.MemoryStatus != "" {
				t.Fatalf("entry %d memory status = %q, want empty", entry.ID, entry.MemoryStatus)
			}
			if !entry.SourceAvailable || !entry.Sources[0].EvidenceVerified || entry.Sources[0].Rationale == "" {
				t.Fatalf("entry %d source = %+v, want verified with rationale", entry.ID, entry.Sources[0])
			}
		}
		for _, name := range stub.called() {
			if name == "SuggestionMemoryStatus" {
				t.Fatal("memory status was read for non-approved rows")
			}
		}
	})

	t.Run("archive rollover keeps the original inspectable", func(t *testing.T) {
		seed := seedSuggestionProof(t, "suggestion-rollover", "survives rollover", "cited after rollover")
		approved, err := seed.db.ApproveSuggestion(ctx, seed.projectID, seed.row.ID, 1, "", resolvedAt)
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}
		if err := seed.db.EndGeneration("gen-1", resolvedAt, "rollover"); err != nil {
			t.Fatalf("EndGeneration: %v", err)
		}
		if err := seed.db.ArchiveTurns("gen-1", []db.ArchivedTurn{
			{TurnSeq: 0, Role: "user", Content: "cited after rollover", CreatedAt: resolvedAt},
		}, 1024, resolvedAt); err != nil {
			t.Fatalf("ArchiveTurns: %v", err)
		}
		stub := &suggestionStub{rows: []db.Suggestion{approved}, getRow: approved, memoryStatus: db.SuggestionMemoryMatch}
		_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID, Suggestions: stub})
		ev, err := sess.SuggestionEvidence(ctx, approved.ID, 0, 0)
		if err != nil || !ev.Available || ev.Text != "cited after rollover" {
			t.Fatalf("archived evidence = %+v, %v, want the original turn", ev, err)
		}
	})

	t.Run("another session or project is not proof", func(t *testing.T) {
		seed := seedSuggestionProof(t, "suggestion-own", "own lesson", "unique cited text")
		approved, err := seed.db.ApproveSuggestion(ctx, seed.projectID, seed.row.ID, 1, "", resolvedAt)
		if err != nil {
			t.Fatalf("ApproveSuggestion: %v", err)
		}

		otherProject, err := seed.db.GetOrCreateProject("/other", "other")
		if err != nil {
			t.Fatal(err)
		}
		otherSession := "other-sess"
		if err := seed.db.CreateSession(otherSession, otherProject, "reflect", time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		otherState := session.New(config.Default(), t.TempDir(), time.Unix(100, 0),
			session.Persistence{DB: seed.db, SessionID: otherSession, Logger: logger})
		otherState.AddMessage(session.RoleUser, "unique cited text", session.ContentTypePlain)
		otherMsgs := otherState.Messages()
		otherDurable := otherMsgs[len(otherMsgs)-1].DBID
		if otherDurable <= 0 {
			t.Fatal("the other session's message was not persisted")
		}

		// A session in another project is not a member of this project.
		alien := approved
		alien.Sources = []db.SuggestionSource{approved.Sources[0]}
		alien.Sources[0].SessionID = otherSession
		stub := &suggestionStub{getRow: alien}
		_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID, Suggestions: stub})
		if ev, err := sess.SuggestionEvidence(ctx, alien.ID, 0, 0); err != nil || ev.Available || ev.Text != "" {
			t.Fatalf("other-project source = %+v, %v, want unavailable", ev, err)
		}

		// Own session, but the durable proof points at another session's message
		// with the same content.
		crossed := approved
		crossed.Sources = []db.SuggestionSource{approved.Sources[0]}
		crossed.Sources[0].MessageIDs = map[string]int64{seed.turns[0]: otherDurable}
		stub.getRow = crossed
		if ev, err := sess.SuggestionEvidence(ctx, crossed.ID, 0, 0); err != nil || ev.Available || ev.Text != "" {
			t.Fatalf("cross-session proof = %+v, %v, want unavailable", ev, err)
		}

		// Revocation between list and detail.
		stub.getRow = approved
		stub.rows = []db.Suggestion{approved}
		res, err := sess.Suggestions(ctx)
		if err != nil {
			t.Fatalf("Suggestions: %v", err)
		}
		if !res.Resolved[0].Sources[0].Citations[0].Accessible {
			t.Fatalf("list citation = %+v, want accessible before revocation", res.Resolved[0].Sources[0].Citations[0])
		}
		if _, err := seed.db.SQLDB().Exec(`UPDATE agent_sessions SET project_id = ? WHERE id = ?`, otherProject, seed.sessionID); err != nil {
			t.Fatal(err)
		}
		if ev, err := sess.SuggestionEvidence(ctx, approved.ID, 0, 0); err != nil || ev.Available || ev.Text != "" {
			t.Fatalf("revoked evidence = %+v, %v, want unavailable with no text", ev, err)
		}
	})
}

func TestSuggestionUndoWithoutEvidence(t *testing.T) {
	ctx := context.Background()
	seed := seedSuggestionProof(t, "suggestion-undo-noev", "undo without evidence", "cited question")
	approved, err := seed.db.ApproveSuggestion(ctx, seed.projectID, seed.row.ID, 1, "", time.Unix(400, 0).UTC())
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	legacy := fmt.Sprintf(
		`[{"reflectionId":%d,"sessionId":%q,"generation":"gen-1","rationale":"legacy rationale","turns":[%q]}]`,
		approved.Sources[0].ReflectionID, seed.sessionID, approved.Sources[0].Turns[0],
	)
	if _, err := seed.db.SQLDB().Exec(`UPDATE project_suggestions SET sources_json = ? WHERE id = ?`, legacy, approved.ID); err != nil {
		t.Fatal(err)
	}
	_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID})
	res, err := sess.UndoSuggestion(ctx, approved.ID)
	if err != nil {
		t.Fatalf("UndoSuggestion without evidence: %v", err)
	}
	if res.Entry.State != db.SuggestionStateUndone {
		t.Fatalf("state = %q, want undone", res.Entry.State)
	}
	if res.Entry.MemoryStatus != "" {
		t.Fatalf("memory status = %q, want empty for an undone row", res.Entry.MemoryStatus)
	}
	if len(res.Entry.Sources) != 1 || res.Entry.Sources[0].EvidenceVerified || res.Entry.Sources[0].Rationale != "" {
		t.Fatalf("sources = %+v, want unverified rationale stripped", res.Entry.Sources)
	}
}

func TestSuggestionUndoRefusesAStaleMutation(t *testing.T) {
	ctx := context.Background()
	seed := seedSuggestionProof(t, "suggestion-stale-undo", "undo after memory changed", "cited question")
	approved, err := seed.db.ApproveSuggestion(ctx, seed.projectID, seed.row.ID, 1, "", time.Unix(400, 0).UTC())
	if err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	if _, err := seed.db.SQLDB().Exec(`UPDATE memories SET content = 'changed elsewhere' WHERE id = ?`, approved.MemoryID); err != nil {
		t.Fatal(err)
	}
	_, sess := New(Deps{State: seed.state, ProjectID: seed.projectID})
	_, err = sess.UndoSuggestion(ctx, approved.ID)
	if !acpclient.IsCode(err, acpwire.CodeInvalidParams) || !strings.Contains(err.Error(), "undo is unsafe") {
		t.Fatalf("UndoSuggestion = %v, want the unsafe-undo refusal", err)
	}
	m, err := seed.db.GetMemory(approved.MemoryID)
	if err != nil || m.Content != "changed elsewhere" {
		t.Fatalf("memory = %+v, %v, want the newer content intact", m, err)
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
