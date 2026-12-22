package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"marshal/internal/app/session"
	"marshal/internal/preferences"
)

// preferenceReply builds a validated reflection reply carrying one tentative
// preference candidate and no project lesson.
func preferenceReply(t *testing.T, ref, preference, rationale string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"lessons": []any{},
		"possible_preferences": []map[string]any{{
			"preference": preference,
			"rationale":  rationale,
			"turns":      []string{ref},
		}},
	})
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return string(raw)
}

func TestReflectProposesAPreferenceBesideTheEntry(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(preferenceReply(t, ref, "Prefer terse answers", "user corrected this twice"))
	var inputs []preferences.ProposeInput
	ledger := &stubPreferenceLedger{proposeFn: func(_ context.Context, in preferences.ProposeInput) (preferences.Record, bool, error) {
		inputs = append(inputs, in)
		return preferences.Record{ID: "p1", State: preferences.StatePending}, true, nil
	}}
	_, sess := New(Deps{
		State: state, ProjectID: projectID, Reflect: stub.Call, Preferences: ledger,
	})
	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	if !strings.Contains(res.Text, "Possible preference: Prefer terse answers") {
		t.Fatalf("result text = %q, want the preference candidate", res.Text)
	}
	if res.PreferenceNotice != "" {
		t.Fatalf("PreferenceNotice = %q, want none on success", res.PreferenceNotice)
	}
	saved := reflectionMessages(state)
	if len(saved) != 1 {
		t.Fatalf("reflection entries = %d, want 1", len(saved))
	}
	if len(inputs) != 1 {
		t.Fatalf("Propose calls = %d, want 1", len(inputs))
	}
	in := inputs[0]
	if in.Text != "Prefer terse answers" {
		t.Fatalf("proposed text = %q", in.Text)
	}
	if in.Source.Origin != preferences.OriginReflection {
		t.Fatalf("source origin = %q", in.Source.Origin)
	}
	if in.Source.ProjectID != projectID || in.Source.SessionID != "s1" {
		t.Fatalf("source scope = project %d session %q", in.Source.ProjectID, in.Source.SessionID)
	}
	if in.Source.ReflectionID != strconv.FormatInt(saved[0].ID, 10) {
		t.Fatalf("source reflection id = %q, want %d", in.Source.ReflectionID, saved[0].ID)
	}
	if in.Source.Rationale != "user corrected this twice" {
		t.Fatalf("source rationale = %q", in.Source.Rationale)
	}
	if len(in.Source.Citations) != 1 || in.Source.Citations[0].Turn != ref || !in.Source.Citations[0].Accessible {
		t.Fatalf("source citations = %+v, want the cited turn %s as accessible", in.Source.Citations, ref)
	}
	var candidate session.ReflectionCandidate
	if err := json.Unmarshal([]byte(saved[0].ReflectionJSON), &candidate); err != nil {
		t.Fatalf("decode saved candidate: %v", err)
	}
	if in.Source.Generation != candidate.Generation {
		t.Fatalf("source generation = %q, want %q", in.Source.Generation, candidate.Generation)
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestReflectReportsALedgerFailureWithoutClaimingSuccess(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(preferenceReply(t, ref, "Prefer terse answers", "user corrected this twice"))
	boom := errors.New("ledger locked")
	ledger := &stubPreferenceLedger{proposeFn: func(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
		return preferences.Record{}, false, boom
	}}
	_, sess := New(Deps{
		State: state, ProjectID: projectID, Reflect: stub.Call, Preferences: ledger,
	})
	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect returned error %v, want the entry and a notice", err)
	}
	saved := reflectionMessages(state)
	if len(saved) != 1 {
		t.Fatalf("reflection entries = %d, want 1", len(saved))
	}
	if res.Text != saved[0].Content {
		t.Fatalf("result text = %q, want the saved entry %q", res.Text, saved[0].Content)
	}
	if res.PreferenceNotice == "" {
		t.Fatal("PreferenceNotice is empty after a ledger failure")
	}
	if !strings.Contains(res.PreferenceNotice, "not yet available") || !strings.Contains(res.PreferenceNotice, "ledger") {
		t.Fatalf("PreferenceNotice = %q, want a clear ledger-failure sentence", res.PreferenceNotice)
	}
	if got := ledger.count("Propose"); got != 1 {
		t.Fatalf("Propose calls = %d, want 1", got)
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestReflectWithoutPreferencesLeavesTheLedgerUntouched(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(preferenceReply(t, ref, "Prefer terse answers", "user corrected this twice"))
	ledger := &stubPreferenceLedger{proposeFn: func(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
		t.Fatal("the ledger was called while preference inference is disabled")
		return preferences.Record{}, false, errors.New("must not be called")
	}}
	_, sess := New(Deps{
		State: state, ProjectID: projectID, Reflect: stub.Call, Preferences: ledger,
		PreferenceInference: func() bool { return false },
	})
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect accepted a preference item with preference inference disabled, want error")
	}
	if got := len(reflectionMessages(state)); got != 0 {
		t.Fatalf("reflection entries = %d, want 0", got)
	}
	if got := ledger.count("Propose"); got != 0 {
		t.Fatalf("Propose calls = %d, want 0", got)
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
	req := stub.lastRequest(t)
	if strings.Contains(req.Messages[0].Content, "possible_preferences") {
		t.Fatalf("disabled request mentions possible_preferences: %q", req.Messages[0].Content)
	}
}
