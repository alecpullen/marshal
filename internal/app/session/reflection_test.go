package session

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/db"
	"marshal/internal/pubsub"
)

func newPersistedReflectionState(t *testing.T, sessionID string) (*State, *db.DB) {
	t.Helper()
	dbConn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = dbConn.Close() })
	if err := dbConn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if err := dbConn.CreateSession(sessionID, projectID, "reflect", time.Unix(100, 0)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{DB: dbConn, SessionID: sessionID, Logger: logger})
	return state, dbConn
}

func TestAddReflectionPersistsAndPublishes(t *testing.T) {
	state, dbConn := newPersistedReflectionState(t, "reflection-persist")

	broker := pubsub.NewBroker[Event]()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	state.SetEventBroker(broker)

	state.AddMessage(RoleUser, "question", ContentTypePlain)
	ch := broker.Subscribe(ctx)
	candidate := ReflectionCandidate{
		Generation: "gen-1",
		FirstTurn:  "Turns 1",
		LastTurn:   "Turns 1",
		Lessons: []ReflectionLesson{
			{Lesson: "check the package first", Rationale: "user asked and test passed", Turns: []string{"Turns 1"}},
		},
	}
	msg, err := state.AddReflection("Reflection body", candidate)
	if err != nil {
		t.Fatalf("AddReflection: %v", err)
	}
	if msg.Role != RoleSystem || msg.ContentType != ContentTypeReflection {
		t.Fatalf("message = %+v, want system/reflection", msg)
	}
	if state.LeafID() != msg.ID {
		t.Fatalf("LeafID = %d, want %d", state.LeafID(), msg.ID)
	}
	var decoded ReflectionCandidate
	if err := json.Unmarshal([]byte(msg.ReflectionJSON), &decoded); err != nil {
		t.Fatalf("ReflectionJSON: %v", err)
	}
	if len(decoded.Lessons) != 1 || decoded.Lessons[0].Lesson != "check the package first" {
		t.Fatalf("decoded candidate = %+v", decoded)
	}

	select {
	case ev := <-ch:
		if ev.Type != EventMessageAdded || ev.Payload.Message == nil {
			t.Fatalf("event = %+v", ev)
		}
		if ev.Payload.Message.ID != msg.ID || ev.Payload.Message.ContentType != ContentTypeReflection {
			t.Fatalf("event message = %+v, want reflection id %d", ev.Payload.Message, msg.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reflection event")
	}

	// The persisted entry round-trips through a fresh state after reconnect.
	reloaded := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{DB: dbConn, SessionID: "reflection-persist", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	msgs := reloaded.Messages()
	if len(msgs) != 2 {
		t.Fatalf("reloaded messages = %d, want 2", len(msgs))
	}
	last := msgs[len(msgs)-1]
	if last.ContentType != ContentTypeReflection || last.Role != RoleSystem {
		t.Fatalf("reloaded last = %+v, want system/reflection", last)
	}
	if last.ReflectionJSON != msg.ReflectionJSON {
		t.Fatalf("reloaded ReflectionJSON = %q, want %q", last.ReflectionJSON, msg.ReflectionJSON)
	}
	if reloaded.LeafID() != last.ID {
		t.Fatalf("reloaded LeafID = %d, want %d", reloaded.LeafID(), last.ID)
	}
}

func TestAddReflectionStoresNothingWhenPersistenceFails(t *testing.T) {
	state, dbConn := newPersistedReflectionState(t, "reflection-fail")
	state.AddMessage(RoleUser, "question", ContentTypePlain)
	beforeMsgs := state.Messages()
	beforeLeaf := state.LeafID()

	if err := dbConn.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	if _, err := state.AddReflection("body", ReflectionCandidate{Lessons: []ReflectionLesson{}}); err == nil {
		t.Fatal("AddReflection succeeded on a closed DB, want error")
	}
	afterMsgs := state.Messages()
	if len(afterMsgs) != len(beforeMsgs) {
		t.Fatalf("messages changed on failure: %d -> %d", len(beforeMsgs), len(afterMsgs))
	}
	if state.LeafID() != beforeLeaf {
		t.Fatalf("LeafID changed on failure: %d -> %d", beforeLeaf, state.LeafID())
	}

	// A state with no persistent transcript refuses the command too.
	plain := newTestState()
	if _, err := plain.AddReflection("body", ReflectionCandidate{}); err == nil {
		t.Fatal("AddReflection succeeded without persistence, want error")
	}
	if len(plain.Messages()) != 0 || plain.LeafID() != 0 {
		t.Fatalf("non-persistent state changed: messages=%v leaf=%d", plain.Messages(), plain.LeafID())
	}
}

func TestReflectionIsNotAUserTurn(t *testing.T) {
	state, _ := newPersistedReflectionState(t, "reflection-user-filter")
	state.AddMessage(RoleUser, "question", ContentTypePlain)
	if _, err := state.AddReflection("Reflection body", ReflectionCandidate{}); err != nil {
		t.Fatalf("AddReflection: %v", err)
	}
	for _, m := range state.Messages() {
		if m.ContentType == ContentTypeReflection && m.Role == RoleUser {
			t.Fatalf("reflection returned as a user turn: %+v", m)
		}
	}
	for _, m := range state.Messages() {
		if m.Role == RoleUser && m.ContentType == ContentTypeReflection {
			t.Fatalf("reflection appears in a RoleUser-filtered read: %+v", m)
		}
	}
}
