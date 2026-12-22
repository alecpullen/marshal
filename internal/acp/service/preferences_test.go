package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/preferences"
)

// lessonSourceStub is a SuggestionLessonSource that records one call and
// answers its scripted lesson or error.
type lessonSourceStub struct {
	mu           sync.Mutex
	calls        int
	projectID    int64
	suggestionID int64
	lesson       string
	err          error
}

func (l *lessonSourceStub) ReviewedLesson(_ context.Context, projectID, suggestionID int64) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	l.projectID = projectID
	l.suggestionID = suggestionID
	if l.err != nil {
		return "", l.err
	}
	return l.lesson, nil
}

func TestPreferencesListsPendingActiveAndResolved(t *testing.T) {
	state := newState(t, "s1")
	created := time.Unix(100, 0).UTC()
	resolved := time.Unix(200, 0).UTC()
	records := []preferences.Record{
		{
			ID: "p1", State: preferences.StatePending, Origin: preferences.OriginReflection,
			Text: "Prefer terse answers", OriginalText: "Prefer terse answers", Rationale: "why",
			Fingerprint: "fp1", Revision: 1, CreatedAt: created, UpdatedAt: created,
			Sources: []preferences.Source{{
				SourceRef: preferences.SourceRef{Origin: preferences.OriginReflection, SessionID: "s1", ReflectionID: "10", Generation: "g1"},
				Rationale: "why",
				Citations: []preferences.Citation{{Generation: "g1", Turn: "1", Accessible: true}},
			}},
		},
		{
			ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual,
			Text: "Prefer package tests first", OriginalText: "Prefer package tests first",
			Fingerprint: "fp2", Revision: 2, CreatedAt: created, UpdatedAt: created,
			Sources: []preferences.Source{{SourceRef: preferences.SourceRef{Origin: preferences.OriginManual}}},
		},
		{
			ID: "f1", State: preferences.StateForgotten, Origin: preferences.OriginManual,
			Fingerprint: "fp3", Revision: 3, CreatedAt: created, UpdatedAt: resolved, ResolvedAt: &resolved,
			Sources: []preferences.Source{{SourceRef: preferences.SourceRef{Origin: preferences.OriginReflection, SessionID: "s1", ReflectionID: "9", Generation: "g1"}}},
		},
	}
	ledger := &stubPreferenceLedger{listFn: func(context.Context) ([]preferences.Record, error) {
		return records, nil
	}}
	_, sess := New(Deps{State: state, Preferences: ledger})
	res, err := sess.Preferences(context.Background())
	if err != nil {
		t.Fatalf("Preferences: %v", err)
	}
	if res.Unavailable != "" {
		t.Fatalf("Unavailable = %q, want empty", res.Unavailable)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(res.Entries))
	}
	if res.Entries[0].ID != "p1" || res.Entries[0].State != "pending" || res.Entries[0].Revision != 1 {
		t.Fatalf("pending entry = %+v", res.Entries[0])
	}
	if len(res.Entries[0].Sources) != 1 || len(res.Entries[0].Sources[0].Citations) != 1 ||
		!res.Entries[0].Sources[0].Citations[0].Accessible || res.Entries[0].Sources[0].Rationale != "why" {
		t.Fatalf("pending provenance = %+v", res.Entries[0].Sources)
	}
	if res.Entries[1].ID != "a1" || res.Entries[1].State != "active" || res.Entries[1].Origin != "manual" {
		t.Fatalf("active entry = %+v", res.Entries[1])
	}
	tomb := res.Entries[2]
	if tomb.ID != "f1" || tomb.State != "forgotten" || tomb.Text != "" || tomb.OriginalText != "" || tomb.Rationale != "" {
		t.Fatalf("tombstone = %+v", tomb)
	}
	if len(tomb.Sources) != 1 || tomb.Sources[0].Origin != "reflection" || tomb.Sources[0].ReflectionID != "9" {
		t.Fatalf("tombstone origin facts = %+v", tomb.Sources)
	}
	if tomb.Sources[0].Rationale != "" || len(tomb.Sources[0].Citations) != 0 {
		t.Fatalf("tombstone keeps rationale or citations: %+v", tomb.Sources[0])
	}
	if tomb.ResolvedAt != resolved.Format(time.RFC3339) {
		t.Fatalf("tombstone resolvedAt = %q, want %q", tomb.ResolvedAt, resolved.Format(time.RFC3339))
	}
	if res.Entries[0].CreatedAt != created.Format(time.RFC3339) {
		t.Fatalf("createdAt = %q, want %q", res.Entries[0].CreatedAt, created.Format(time.RFC3339))
	}
	if res.Entries[0].ResolvedAt != "" {
		t.Fatalf("pending resolvedAt = %q, want empty", res.Entries[0].ResolvedAt)
	}
	if got := ledger.count("List"); got != 1 {
		t.Fatalf("List calls = %d, want 1", got)
	}
}

func TestPreferencesReconcilesAnUncommittedReflectionCandidate(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	projectID := reflectProjectID(t, dbConn)
	userID := addReflectTurn(t, state, "q", "a")
	ref := strconv.FormatInt(userID, 10)
	msg, err := state.AddReflection("Reflection body", session.ReflectionCandidate{
		Generation: state.Generation().ID,
		Preferences: []session.ReflectionPreference{{
			Preference: "Prefer terse answers",
			Rationale:  "user corrected this twice",
			Turns:      []string{ref},
		}},
	})
	if err != nil {
		t.Fatalf("AddReflection: %v", err)
	}
	entries := []preferences.Record{}
	var inputs []preferences.ProposeInput
	var proposalForReflectionID string
	ledger := &stubPreferenceLedger{
		listFn: func(context.Context) ([]preferences.Record, error) {
			return append([]preferences.Record(nil), entries...), nil
		},
		proposalForFn: func(_ context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (preferences.Record, bool, error) {
			proposalForReflectionID = reflectionID
			return preferences.Record{}, false, nil
		},
		proposeFn: func(_ context.Context, in preferences.ProposeInput) (preferences.Record, bool, error) {
			inputs = append(inputs, in)
			rec := preferences.Record{
				ID: "p1", State: preferences.StatePending, Origin: preferences.OriginReflection,
				Text: in.Text, Revision: 1, CreatedAt: time.Unix(100, 0).UTC(), UpdatedAt: time.Unix(100, 0).UTC(),
			}
			entries = append(entries, rec)
			return rec, true, nil
		},
	}
	_, sess := New(Deps{State: state, ProjectID: projectID, Preferences: ledger})
	res, err := sess.Preferences(context.Background())
	if err != nil {
		t.Fatalf("Preferences: %v", err)
	}
	if res.Unavailable != "" {
		t.Fatalf("Unavailable = %q, want empty", res.Unavailable)
	}
	if len(inputs) != 1 {
		t.Fatalf("Propose calls = %d, want 1", len(inputs))
	}
	in := inputs[0]
	if in.Text != "Prefer terse answers" || in.Source.Rationale != "user corrected this twice" {
		t.Fatalf("Propose input = %+v", in)
	}
	if in.Source.ReflectionID != strconv.FormatInt(msg.DBID, 10) || in.Source.ReflectionID != proposalForReflectionID {
		t.Fatalf("Propose reflection id = %q (ProposalFor %q), want %d", in.Source.ReflectionID, proposalForReflectionID, msg.DBID)
	}
	if in.Source.ProjectID != projectID || in.Source.SessionID != "s1" || in.Source.Origin != preferences.OriginReflection {
		t.Fatalf("Propose source = %+v", in.Source.SourceRef)
	}
	if len(in.Source.Citations) != 1 || in.Source.Citations[0].Turn != ref || !in.Source.Citations[0].Accessible {
		t.Fatalf("Propose citations = %+v, want cited turn %s accessible", in.Source.Citations, ref)
	}
	if len(res.Entries) != 1 || res.Entries[0].ID != "p1" || res.Entries[0].State != "pending" {
		t.Fatalf("reconciled entries = %+v, want the committed proposal", res.Entries)
	}
	if got := ledger.count("List"); got != 2 {
		t.Fatalf("List calls = %d, want 2 (initial list and re-read)", got)
	}
	if got := ledger.count("ProposalFor"); got != 1 {
		t.Fatalf("ProposalFor calls = %d, want 1", got)
	}
	if got := ledger.count("Propose"); got != 1 {
		t.Fatalf("Propose calls = %d, want 1", got)
	}
}

func TestPreferencesReportsAnUnavailableReconciliation(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	projectID := reflectProjectID(t, dbConn)
	userID := addReflectTurn(t, state, "q", "a")
	if _, err := state.AddReflection("Reflection body", session.ReflectionCandidate{
		Generation: state.Generation().ID,
		Preferences: []session.ReflectionPreference{{
			Preference: "Prefer terse answers",
			Rationale:  "user corrected this twice",
			Turns:      []string{strconv.FormatInt(userID, 10)},
		}},
	}); err != nil {
		t.Fatalf("AddReflection: %v", err)
	}
	active := preferences.Record{
		ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual,
		Text: "Prefer package tests first", Revision: 1,
		CreatedAt: time.Unix(100, 0).UTC(), UpdatedAt: time.Unix(100, 0).UTC(),
	}
	ledger := &stubPreferenceLedger{
		listFn: func(context.Context) ([]preferences.Record, error) {
			return []preferences.Record{active}, nil
		},
		proposeFn: func(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
			return preferences.Record{}, false, errors.New("ledger locked")
		},
	}
	_, sess := New(Deps{State: state, ProjectID: projectID, Preferences: ledger})
	res, err := sess.Preferences(context.Background())
	if err != nil {
		t.Fatalf("Preferences: %v", err)
	}
	if res.Unavailable == "" || !strings.Contains(res.Unavailable, "reconciliation") {
		t.Fatalf("Unavailable = %q, want a reconciliation failure", res.Unavailable)
	}
	if len(res.Entries) != 1 || res.Entries[0].ID != "a1" {
		t.Fatalf("entries = %+v, want the readable active record", res.Entries)
	}
}

func TestPreferencesWithoutALedgerIsUnavailable(t *testing.T) {
	state := newState(t, "s1")
	_, sess := New(Deps{State: state})
	if _, err := sess.Preferences(context.Background()); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("Preferences error = %v, want CodeNoDatabase", err)
	}
	if _, err := sess.CreatePreference(context.Background(), "Prefer terse answers"); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("CreatePreference error = %v, want CodeNoDatabase", err)
	}
	if _, err := sess.ConvertSuggestionToPreference(context.Background(), 42); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("ConvertSuggestionToPreference error = %v, want CodeNoDatabase", err)
	}
}

func TestCreatePreferenceSavesActiveWithNoModelCall(t *testing.T) {
	state := newState(t, "s1")
	created := time.Unix(100, 0).UTC()
	ledger := &stubPreferenceLedger{createManualFn: func(_ context.Context, text string) (preferences.Record, bool, error) {
		return preferences.Record{
			ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual,
			Text: text, OriginalText: text, Fingerprint: preferences.Fingerprint(text),
			Revision: 1, CreatedAt: created, UpdatedAt: created,
			Sources: []preferences.Source{{SourceRef: preferences.SourceRef{Origin: preferences.OriginManual}}},
		}, true, nil
	}}
	_, sess := New(Deps{State: state, Preferences: ledger})
	res, err := sess.CreatePreference(context.Background(), "Prefer terse answers")
	if err != nil {
		t.Fatalf("CreatePreference: %v", err)
	}
	if res.Entry.ID != "a1" || res.Entry.State != "active" || res.Entry.Origin != "manual" {
		t.Fatalf("entry = %+v", res.Entry)
	}
	if !res.Created || res.Covered {
		t.Fatalf("created=%v covered=%v, want created and not covered", res.Created, res.Covered)
	}
	calls := ledger.callNames()
	if len(calls) != 1 || calls[0] != "CreateManual" {
		t.Fatalf("ledger calls = %v, want only CreateManual", calls)
	}
}

func TestEditPreferencePassesTheRevision(t *testing.T) {
	state := newState(t, "s1")
	var gotID, gotText string
	var gotRevision int64
	ledger := &stubPreferenceLedger{editFn: func(_ context.Context, id string, revision int64, text string) (preferences.Record, error) {
		gotID, gotRevision, gotText = id, revision, text
		return preferences.Record{
			ID: id, State: preferences.StateActive, Origin: preferences.OriginManual,
			Text: text, Revision: revision + 1,
		}, nil
	}}
	_, sess := New(Deps{State: state, Preferences: ledger})
	res, err := sess.EditPreference(context.Background(), "a1", 4, "Prefer short answers")
	if err != nil {
		t.Fatalf("EditPreference: %v", err)
	}
	if gotID != "a1" || gotRevision != 4 || gotText != "Prefer short answers" {
		t.Fatalf("ledger got id=%q revision=%d text=%q", gotID, gotRevision, gotText)
	}
	if res.Entry.ID != "a1" || res.Entry.Text != "Prefer short answers" || res.Entry.Revision != 5 {
		t.Fatalf("entry = %+v", res.Entry)
	}
	if res.Created || res.Covered {
		t.Fatalf("edit created=%v covered=%v, want neither", res.Created, res.Covered)
	}
}

func TestApprovePreferenceRefusesASourceGoneCandidate(t *testing.T) {
	state := newState(t, "s1")
	record := preferences.Record{
		ID: "p1", State: preferences.StatePending, Origin: preferences.OriginReflection,
		Text: "Prefer terse answers", Revision: 1,
		Sources: []preferences.Source{{
			SourceRef: preferences.SourceRef{Origin: preferences.OriginReflection, SessionID: "s1", ReflectionID: "10", Generation: "g1"},
			Citations: []preferences.Citation{{Generation: "g1", Turn: "999", Accessible: true}},
		}},
	}
	ledger := &stubPreferenceLedger{
		listFn: func(context.Context) ([]preferences.Record, error) {
			return []preferences.Record{record}, nil
		},
	}
	_, sess := New(Deps{State: state, Preferences: ledger})
	_, err := sess.ApprovePreference(context.Background(), "p1", 1, "")
	if !acpclient.IsCode(err, acpwire.CodeInvalidParams) {
		t.Fatalf("ApprovePreference error = %v, want CodeInvalidParams", err)
	}
	if !strings.Contains(err.Error(), "source") {
		t.Fatalf("error = %q, want to name the source gone refusal", err)
	}
	if got := ledger.count("Approve"); got != 0 {
		t.Fatalf("Approve calls = %d, want 0", got)
	}
}

func TestApprovePreferenceReportsCovered(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	userID := addReflectTurn(t, state, "q", "a")
	record := preferences.Record{
		ID: "p1", State: preferences.StatePending, Origin: preferences.OriginReflection,
		Text: "Prefer terse answers", Revision: 1,
		Sources: []preferences.Source{{
			SourceRef: preferences.SourceRef{Origin: preferences.OriginReflection, SessionID: "s1", ReflectionID: "10"},
			Citations: []preferences.Citation{{Turn: strconv.FormatInt(userID, 10), Accessible: true}},
		}},
	}
	var input preferences.ApproveInput
	ledger := &stubPreferenceLedger{
		listFn: func(context.Context) ([]preferences.Record, error) {
			return []preferences.Record{record}, nil
		},
		approveFn: func(_ context.Context, in preferences.ApproveInput) (preferences.Record, bool, error) {
			input = in
			return preferences.Record{
				ID: in.ID, State: preferences.StateCovered, Origin: preferences.OriginReflection,
				Text: "Prefer terse wording", Revision: in.Revision + 1,
			}, true, nil
		},
	}
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Preferences: ledger})
	res, err := sess.ApprovePreference(context.Background(), "p1", 1, "Prefer terse wording")
	if err != nil {
		t.Fatalf("ApprovePreference: %v", err)
	}
	if !res.Covered || res.Entry.State != "covered" {
		t.Fatalf("covered=%v state=%q, want covered", res.Covered, res.Entry.State)
	}
	if input.ID != "p1" || input.Revision != 1 || input.Text != "Prefer terse wording" || !input.SourceAvailable {
		t.Fatalf("Approve input = %+v", input)
	}
	if got := ledger.count("Approve"); got != 1 {
		t.Fatalf("Approve calls = %d, want 1", got)
	}
}

func TestDismissPreferenceAndForgetPreferencePassTheRevision(t *testing.T) {
	state := newState(t, "s1")
	var dismissedID, forgottenID string
	var dismissedRevision, forgottenRevision int64
	ledger := &stubPreferenceLedger{
		dismissFn: func(_ context.Context, id string, revision int64) (preferences.Record, error) {
			dismissedID, dismissedRevision = id, revision
			return preferences.Record{ID: id, State: preferences.StateDismissed, Revision: revision + 1}, nil
		},
		forgetFn: func(_ context.Context, id string, revision int64) (preferences.Record, error) {
			forgottenID, forgottenRevision = id, revision
			return preferences.Record{
				ID: id, State: preferences.StateForgotten, Origin: preferences.OriginReflection,
				Text: "leaked wording", OriginalText: "leaked original", Rationale: "leaked rationale",
				Fingerprint: "fp1", Revision: revision + 1,
				Sources: []preferences.Source{{
					SourceRef: preferences.SourceRef{Origin: preferences.OriginReflection, SessionID: "s1", ReflectionID: "9"},
					Rationale: "leaked source rationale",
					Citations: []preferences.Citation{{Turn: "1", Accessible: true}},
				}},
			}, nil
		},
	}
	_, sess := New(Deps{State: state, Preferences: ledger})
	dismissed, err := sess.DismissPreference(context.Background(), "p1", 4)
	if err != nil {
		t.Fatalf("DismissPreference: %v", err)
	}
	if dismissedID != "p1" || dismissedRevision != 4 || dismissed.Entry.State != "dismissed" || dismissed.Entry.Revision != 5 {
		t.Fatalf("dismissed = %+v (id=%q revision=%d)", dismissed, dismissedID, dismissedRevision)
	}
	forgotten, err := sess.ForgetPreference(context.Background(), "a1", 6)
	if err != nil {
		t.Fatalf("ForgetPreference: %v", err)
	}
	if forgottenID != "a1" || forgottenRevision != 6 || forgotten.Entry.State != "forgotten" || forgotten.Entry.Revision != 7 {
		t.Fatalf("forgotten = %+v (id=%q revision=%d)", forgotten, forgottenID, forgottenRevision)
	}
	entry := forgotten.Entry
	if entry.Text != "" || entry.OriginalText != "" || entry.Rationale != "" {
		t.Fatalf("tombstone entry keeps wording: %+v", entry)
	}
	if len(entry.Sources) != 1 || entry.Sources[0].Rationale != "" || len(entry.Sources[0].Citations) != 0 {
		t.Fatalf("tombstone source keeps rationale or citations: %+v", entry.Sources)
	}
	if entry.Sources[0].Origin != "reflection" || entry.Sources[0].ReflectionID != "9" {
		t.Fatalf("tombstone source lost its origin facts: %+v", entry.Sources[0])
	}
}

func TestForgetPreferenceKeepsTheSession(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	beforeMsgs := state.Messages()
	beforeDB, err := dbConn.GetMessages("s1")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	ledger := &stubPreferenceLedger{forgetFn: func(_ context.Context, id string, revision int64) (preferences.Record, error) {
		return preferences.Record{ID: id, State: preferences.StateForgotten, Revision: revision + 1}, nil
	}}
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Preferences: ledger})
	if _, err := sess.ForgetPreference(context.Background(), "a1", 1); err != nil {
		t.Fatalf("ForgetPreference: %v", err)
	}
	afterMsgs := state.Messages()
	if len(afterMsgs) != len(beforeMsgs) {
		t.Fatalf("messages = %d, want unchanged %d", len(afterMsgs), len(beforeMsgs))
	}
	for i := range beforeMsgs {
		if afterMsgs[i].ID != beforeMsgs[i].ID || afterMsgs[i].Content != beforeMsgs[i].Content {
			t.Fatalf("message %d changed: %+v -> %+v", i, beforeMsgs[i], afterMsgs[i])
		}
	}
	afterDB, err := dbConn.GetMessages("s1")
	if err != nil {
		t.Fatalf("GetMessages after: %v", err)
	}
	if len(afterDB) != len(beforeDB) {
		t.Fatalf("stored messages = %d, want unchanged %d", len(afterDB), len(beforeDB))
	}
}

func TestConvertSuggestionCreatesASeparateProposal(t *testing.T) {
	state := newState(t, "s1")
	lessons := &lessonSourceStub{lesson: "Prefer terse answers"}
	var gotProjectID, gotSuggestionID int64
	var gotLesson string
	ledger := &stubPreferenceLedger{convertFn: func(_ context.Context, projectID, suggestionID int64, lesson string) (preferences.Record, bool, error) {
		gotProjectID, gotSuggestionID, gotLesson = projectID, suggestionID, lesson
		return preferences.Record{
			ID: "p1", State: preferences.StatePending, Origin: preferences.OriginProjectSuggestion,
			Text: lesson, Revision: 1,
			Sources: []preferences.Source{{
				SourceRef: preferences.SourceRef{Origin: preferences.OriginProjectSuggestion, ProjectID: projectID, SuggestionID: suggestionID},
			}},
		}, true, nil
	}}
	_, sess := New(Deps{State: state, ProjectID: 7, Preferences: ledger, SuggestionLessons: lessons})
	res, err := sess.ConvertSuggestionToPreference(context.Background(), 42)
	if err != nil {
		t.Fatalf("ConvertSuggestionToPreference: %v", err)
	}
	if lessons.calls != 1 || lessons.projectID != 7 || lessons.suggestionID != 42 {
		t.Fatalf("lesson source called %d times for project %d suggestion %d", lessons.calls, lessons.projectID, lessons.suggestionID)
	}
	if gotProjectID != 7 || gotSuggestionID != 42 || gotLesson != "Prefer terse answers" {
		t.Fatalf("Convert got project %d suggestion %d lesson %q", gotProjectID, gotSuggestionID, gotLesson)
	}
	if !res.Created || res.Entry.State != "pending" || res.Entry.Origin != "project-suggestion" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Entry.Sources) != 1 || res.Entry.Sources[0].SuggestionID != 42 {
		t.Fatalf("entry sources = %+v, want the suggestion link", res.Entry.Sources)
	}
}

func TestConvertSuggestionWithoutTheSourceIsUnavailable(t *testing.T) {
	state := newState(t, "s1")
	ledger := &stubPreferenceLedger{}
	_, sess := New(Deps{State: state, ProjectID: 7, Preferences: ledger})
	sess.suggestionLessons = nil
	_, err := sess.ConvertSuggestionToPreference(context.Background(), 42)
	if !acpclient.IsCode(err, acpwire.CodeInvalidParams) {
		t.Fatalf("ConvertSuggestionToPreference error = %v, want CodeInvalidParams", err)
	}
	if !strings.Contains(err.Error(), "conversion is unavailable") {
		t.Fatalf("error = %q, want conversion unavailable", err)
	}
	if got := ledger.count("Convert"); got != 0 {
		t.Fatalf("Convert calls = %d, want 0", got)
	}
}

func TestPreferencesReportsAnUndecodableReflectionCandidate(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	if _, err := dbConn.SaveReflectionMessage("s1", "Reflection body", time.Unix(100, 0), 0, "{not json"); err != nil {
		t.Fatalf("SaveReflectionMessage: %v", err)
	}
	ledger := &stubPreferenceLedger{listFn: func(context.Context) ([]preferences.Record, error) {
		return nil, nil
	}}
	_, sess := New(Deps{State: state, ProjectID: 7, Preferences: ledger})
	res, err := sess.Preferences(context.Background())
	if err != nil {
		t.Fatalf("Preferences: %v", err)
	}
	if res.Unavailable == "" || !strings.Contains(res.Unavailable, "reconciliation failed") {
		t.Fatalf("Unavailable = %q, want the decode failure named", res.Unavailable)
	}
}
