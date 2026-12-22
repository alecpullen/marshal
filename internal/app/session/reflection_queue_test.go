package session

import (
	"context"
	"testing"

	"marshal/internal/db"
)

func TestAddReflectionQueuedPersistsRowAndSuggestions(t *testing.T) {
	state, dbConn := newPersistedReflectionState(t, "reflection-queued")
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatal(err)
	}
	state.AddMessage(RoleUser, "question", ContentTypePlain)
	candidate := ReflectionCandidate{
		Generation: "gen-1",
		FirstTurn:  "Turns 1",
		LastTurn:   "Turns 1",
		Lessons: []ReflectionLesson{
			{Lesson: "check the package first", Rationale: "user asked and test passed", Turns: []string{"Turns 1"}},
		},
	}
	msg, outcomes, err := state.AddReflectionQueued("Reflection body", candidate, projectID, "ws-1")
	if err != nil {
		t.Fatalf("AddReflectionQueued: %v", err)
	}
	if msg.Role != RoleSystem || msg.ContentType != ContentTypeReflection {
		t.Fatalf("message = %+v, want system/reflection", msg)
	}
	if state.LeafID() != msg.ID {
		t.Fatalf("LeafID = %d, want %d", state.LeafID(), msg.ID)
	}
	if len(outcomes) != 1 || outcomes[0].Action != db.QueueQueued {
		t.Fatalf("outcomes = %+v, want one queued", outcomes)
	}
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListSuggestions: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("suggestions = %d, want 1", len(rows))
	}
	s := rows[0]
	if s.State != db.SuggestionStatePending || s.MemoryID != 0 {
		t.Fatalf("suggestion = %+v, want pending with no linked memory", s)
	}
	if len(s.Sources) != 1 || s.Sources[0].ReflectionID != msg.DBID {
		t.Fatalf("sources = %+v, want the reflection row id %d", s.Sources, msg.DBID)
	}
	if len(s.Sources[0].Turns) != 1 || s.Sources[0].Turns[0] != "Turns 1" {
		t.Fatalf("turns = %+v, want the cited turn", s.Sources[0].Turns)
	}
}

func TestAddReflectionQueuedWithNoLessonCallsThePlainCommit(t *testing.T) {
	state, dbConn := newPersistedReflectionState(t, "reflection-queued-none")
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatal(err)
	}
	state.AddMessage(RoleUser, "question", ContentTypePlain)
	candidate := ReflectionCandidate{Generation: "gen-1", FirstTurn: "Turns 1", LastTurn: "Turns 1"}
	msg, outcomes, err := state.AddReflectionQueued("Reflection body", candidate, projectID, "ws-1")
	if err != nil {
		t.Fatalf("AddReflectionQueued: %v", err)
	}
	if msg.ContentType != ContentTypeReflection {
		t.Fatalf("message = %+v, want reflection", msg)
	}
	if len(outcomes) != 0 {
		t.Fatalf("outcomes = %+v, want none", outcomes)
	}
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("suggestions = %+v, want none", rows)
	}
	if msgs := state.Messages(); len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(msgs))
	}
}

func TestAddReflectionQueuedStoresNothingWhenSuggestionsFail(t *testing.T) {
	state, dbConn := newPersistedReflectionState(t, "reflection-queued-fail")
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatal(err)
	}
	state.AddMessage(RoleUser, "question", ContentTypePlain)
	beforeMsgs := len(state.Messages())
	beforeLeaf := state.LeafID()

	// An empty lesson is rejected by the ledger, so the whole commit rolls back.
	candidate := ReflectionCandidate{
		Generation: "gen-1",
		Lessons:    []ReflectionLesson{{Lesson: "   ", Turns: []string{"Turns 1"}}},
	}
	if _, _, err := state.AddReflectionQueued("Reflection body", candidate, projectID, "ws-1"); err == nil {
		t.Fatal("AddReflectionQueued accepted an empty lesson, want an error")
	}
	if len(state.Messages()) != beforeMsgs || state.LeafID() != beforeLeaf {
		t.Fatalf("state changed on failure: messages %d -> %d, leaf %d -> %d",
			beforeMsgs, len(state.Messages()), beforeLeaf, state.LeafID())
	}
	if rows, err := dbConn.ListSuggestions(context.Background(), projectID); err != nil || len(rows) != 0 {
		t.Fatalf("suggestions = %+v, %v, want none", rows, err)
	}

	// A closed database fails the plain commit path too.
	if err := dbConn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := state.AddReflectionQueued("Reflection body", ReflectionCandidate{}, projectID, "ws-1"); err == nil {
		t.Fatal("AddReflectionQueued succeeded on a closed DB, want an error")
	}
	if len(state.Messages()) != beforeMsgs || state.LeafID() != beforeLeaf {
		t.Fatalf("state changed on a closed DB: messages %d -> %d, leaf %d -> %d",
			beforeMsgs, len(state.Messages()), beforeLeaf, state.LeafID())
	}
}
