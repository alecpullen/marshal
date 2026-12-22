package acp

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/preferences"
)

// prefLedgerStub is a preferences.Ledger that records each call and returns
// its scripted records.
type prefLedgerStub struct {
	mu        sync.Mutex
	calls     []string
	list      []preferences.Record
	created   preferences.Record
	edited    preferences.Record
	approved  preferences.Record
	covered   bool
	dismissed preferences.Record
	forgotten preferences.Record
	converted preferences.Record
	convertID int64
	lesson    string
}

func (s *prefLedgerStub) record(name string) {
	s.mu.Lock()
	s.calls = append(s.calls, name)
	s.mu.Unlock()
}

func (s *prefLedgerStub) count(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (s *prefLedgerStub) HostID() string { return "host-1" }

func (s *prefLedgerStub) List(context.Context) ([]preferences.Record, error) {
	s.record("List")
	return s.list, nil
}

func (s *prefLedgerStub) Active(context.Context) ([]preferences.Record, error) {
	s.record("Active")
	return nil, nil
}

func (s *prefLedgerStub) Propose(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
	s.record("Propose")
	return preferences.Record{}, false, nil
}

func (s *prefLedgerStub) ProposalFor(context.Context, int64, string, string, int) (preferences.Record, bool, error) {
	s.record("ProposalFor")
	return preferences.Record{}, false, nil
}

func (s *prefLedgerStub) CreateManual(context.Context, string) (preferences.Record, bool, error) {
	s.record("CreateManual")
	return s.created, true, nil
}

func (s *prefLedgerStub) Edit(context.Context, string, int64, string) (preferences.Record, error) {
	s.record("Edit")
	return s.edited, nil
}

func (s *prefLedgerStub) Approve(context.Context, preferences.ApproveInput) (preferences.Record, bool, error) {
	s.record("Approve")
	return s.approved, s.covered, nil
}

func (s *prefLedgerStub) Dismiss(context.Context, string, int64) (preferences.Record, error) {
	s.record("Dismiss")
	return s.dismissed, nil
}

func (s *prefLedgerStub) Forget(context.Context, string, int64) (preferences.Record, error) {
	s.record("Forget")
	return s.forgotten, nil
}

func (s *prefLedgerStub) Convert(_ context.Context, _ int64, suggestionID int64, lesson string) (preferences.Record, bool, error) {
	s.record("Convert")
	s.convertID = suggestionID
	s.lesson = lesson
	return s.converted, true, nil
}

// prefLessonsStub is a service.SuggestionLessonSource that records one call.
type prefLessonsStub struct {
	calls        int
	projectID    int64
	suggestionID int64
	lesson       string
}

func (l *prefLessonsStub) ReviewedLesson(_ context.Context, projectID, suggestionID int64) (string, error) {
	l.calls++
	l.projectID = projectID
	l.suggestionID = suggestionID
	return l.lesson, nil
}

// newPreferenceAgent serves the preference handlers over one session whose
// service carries ledger as its preference ledger.
func newPreferenceAgent(t *testing.T, ledger *prefLedgerStub, lessons *prefLessonsStub) (*Server, *PreferenceManager) {
	t.Helper()
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
	deps := service.Deps{State: state, ProjectID: 7, Preferences: ledger}
	if lessons != nil {
		deps.SuggestionLessons = lessons
	}
	_, sess := service.New(deps)
	mgr := NewPreferenceManager(PreferenceManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return sess, id == "s1"
		},
	})
	srv := NewServer(strings.NewReader(""), io.Discard)
	registerPreferences(srv, mgr)
	return srv, mgr
}

func preferenceCall(t *testing.T, params any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatalf("marshal params: %v", err)
	}
	return raw
}

func TestPreferenceHandlersForwardToTheSession(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	record := preferences.Record{
		ID: "p1", State: preferences.StatePending, Origin: preferences.OriginManual,
		Text: "Prefer terse answers", OriginalText: "Prefer terse answers", Revision: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	ledger := &prefLedgerStub{
		list:      []preferences.Record{record},
		created:   preferences.Record{ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual, Text: "Prefer short answers", Revision: 1, CreatedAt: now, UpdatedAt: now},
		edited:    preferences.Record{ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual, Text: "Prefer concise answers", Revision: 2, CreatedAt: now, UpdatedAt: now},
		approved:  preferences.Record{ID: "p1", State: preferences.StateCovered, Origin: preferences.OriginReflection, Text: "Prefer terse wording", Revision: 2, CreatedAt: now, UpdatedAt: now},
		covered:   true,
		dismissed: preferences.Record{ID: "p1", State: preferences.StateDismissed, Revision: 2, CreatedAt: now, UpdatedAt: now},
		forgotten: preferences.Record{ID: "a1", State: preferences.StateForgotten, Revision: 3, CreatedAt: now, UpdatedAt: now},
		converted: preferences.Record{ID: "p1", State: preferences.StatePending, Origin: preferences.OriginProjectSuggestion, Text: "Prefer package tests first", Revision: 1, CreatedAt: now, UpdatedAt: now},
	}
	lessons := &prefLessonsStub{lesson: "Prefer package tests first"}
	srv, _ := newPreferenceAgent(t, ledger, lessons)

	calls := []struct {
		method string
		params any
	}{
		{acpwire.MethodPreferencesList, acpwire.ControlParams{SessionID: "s1"}},
		{acpwire.MethodPreferencesCreate, acpwire.PreferencesCreateParams{SessionID: "s1", Text: "Prefer short answers"}},
		{acpwire.MethodPreferencesEdit, acpwire.PreferencesEditParams{SessionID: "s1", ID: "a1", Revision: 1, Text: "Prefer concise answers"}},
		{acpwire.MethodPreferencesApprove, acpwire.PreferencesApproveParams{SessionID: "s1", ID: "p1", Revision: 1, Text: "Prefer terse wording"}},
		{acpwire.MethodPreferencesDismiss, acpwire.PreferencesDecisionParams{SessionID: "s1", ID: "p1", Revision: 1}},
		{acpwire.MethodPreferencesForget, acpwire.PreferencesDecisionParams{SessionID: "s1", ID: "a1", Revision: 2}},
		{acpwire.MethodPreferencesConvert, acpwire.PreferencesConvertParams{SessionID: "s1", SuggestionID: 42}},
	}
	results := make(map[string]any, len(calls))
	for _, c := range calls {
		handler, ok := srv.handlers[c.method]
		if !ok {
			t.Fatalf("%s is not registered", c.method)
		}
		res, err := handler(context.Background(), preferenceCall(t, c.params))
		if err != nil {
			t.Fatalf("%s: %v", c.method, err)
		}
		if res == nil {
			t.Fatalf("%s returned nil, want a result", c.method)
		}
		results[c.method] = res
	}

	listRes, ok := results[acpwire.MethodPreferencesList].(acpwire.PreferencesResult)
	if !ok || len(listRes.Entries) != 1 || listRes.Entries[0].ID != "p1" {
		t.Fatalf("list result = %+v", results[acpwire.MethodPreferencesList])
	}
	approveRes, ok := results[acpwire.MethodPreferencesApprove].(acpwire.PreferenceMutationResult)
	if !ok || !approveRes.Covered || approveRes.Entry.State != "covered" {
		t.Fatalf("approve result = %+v", results[acpwire.MethodPreferencesApprove])
	}
	convertRes, ok := results[acpwire.MethodPreferencesConvert].(acpwire.PreferenceMutationResult)
	if !ok || !convertRes.Created || convertRes.Entry.ID != "p1" {
		t.Fatalf("convert result = %+v", results[acpwire.MethodPreferencesConvert])
	}
	if lessons.calls != 1 || lessons.projectID != 7 || lessons.suggestionID != 42 {
		t.Fatalf("lesson source = %d calls, project %d suggestion %d", lessons.calls, lessons.projectID, lessons.suggestionID)
	}
	if ledger.convertID != 42 || ledger.lesson != "Prefer package tests first" {
		t.Fatalf("Convert got suggestion %d lesson %q", ledger.convertID, ledger.lesson)
	}
	for _, name := range []string{"List", "CreateManual", "Edit", "Approve", "Dismiss", "Forget", "Convert"} {
		want := 1
		if name == "List" {
			// The list handler reads once, and approval rechecks the cited
			// turns by reading the ledger's records once more.
			want = 2
		}
		if got := ledger.count(name); got != want {
			t.Fatalf("%s calls = %d, want %d", name, got, want)
		}
	}
}

func TestPreferenceHandlersAreNewOnlyAndNameUnknownSessions(t *testing.T) {
	ledger := &prefLedgerStub{}
	srv, _ := newPreferenceAgent(t, ledger, nil)
	methods := []string{
		acpwire.MethodPreferencesList,
		acpwire.MethodPreferencesCreate,
		acpwire.MethodPreferencesEdit,
		acpwire.MethodPreferencesApprove,
		acpwire.MethodPreferencesDismiss,
		acpwire.MethodPreferencesForget,
		acpwire.MethodPreferencesConvert,
	}
	for _, method := range methods {
		if _, ok := srv.handlers[method]; !ok {
			t.Fatalf("%s is not registered", method)
		}
	}
	_, err := srv.handlers[acpwire.MethodPreferencesList](context.Background(),
		preferenceCall(t, acpwire.ControlParams{SessionID: "missing"}))
	if err == nil || !strings.Contains(err.Error(), acpwire.MethodPreferencesList) || !strings.Contains(err.Error(), "unknown session") {
		t.Fatalf("unknown session error = %v, want invalid params naming the method", err)
	}
}
