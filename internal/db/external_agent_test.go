package db

import (
	"context"
	"testing"
	"time"
)

func TestExternalAgentSessionRoundTrips(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	// A session starts with no agent's own session yet.
	first := ExternalAgentSession{Agent: "claude", Title: "Fix the parser"}
	if err := db.SaveExternalAgentSession(sessionID, first); err != nil {
		t.Fatalf("SaveExternalAgentSession: %v", err)
	}
	got, ok, err := db.LoadExternalAgentSession(sessionID)
	if err != nil {
		t.Fatalf("LoadExternalAgentSession: %v", err)
	}
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if got != first {
		t.Fatalf("got %+v, want %+v", got, first)
	}

	// The agent reported its own session and a message: saving again updates
	// the binding in place.
	updated := ExternalAgentSession{
		Agent:         "claude",
		Title:         "Fix the parser",
		SessionID:     "agent-session-42",
		LastMessageID: 17,
	}
	if err := db.SaveExternalAgentSession(sessionID, updated); err != nil {
		t.Fatalf("SaveExternalAgentSession (update): %v", err)
	}
	got, ok, err = db.LoadExternalAgentSession(sessionID)
	if err != nil {
		t.Fatalf("LoadExternalAgentSession (update): %v", err)
	}
	if !ok {
		t.Fatal("ok = false after update, want true")
	}
	if got != updated {
		t.Fatalf("got %+v, want %+v", got, updated)
	}

	// The binding belongs to its session: another session sees none.
	projectID, err := db.GetOrCreateProject("/other-repo", "other-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	otherID := "other-session"
	if err := db.CreateSession(otherID, projectID, "other", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, ok, err := db.LoadExternalAgentSession(otherID); err != nil {
		t.Fatalf("LoadExternalAgentSession (other): %v", err)
	} else if ok {
		t.Fatal("other session has a binding, want none")
	}
}

func TestASessionWithoutOneHasNone(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	got, ok, err := db.LoadExternalAgentSession(sessionID)
	if err != nil {
		t.Fatalf("LoadExternalAgentSession: %v", err)
	}
	if ok {
		t.Fatalf("ok = true, want false (got %+v)", got)
	}
	if got != (ExternalAgentSession{}) {
		t.Fatalf("got %+v, want the zero value", got)
	}
}

func TestAnUnreadableExternalAgentSessionIsAnError(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if _, err := db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'external_agent', ?)`,
		sessionID, `{"agent":`,
	); err != nil {
		t.Fatalf("seed unreadable value: %v", err)
	}

	got, ok, err := db.LoadExternalAgentSession(sessionID)
	if err == nil {
		t.Fatalf("LoadExternalAgentSession: err = nil, want an error (got %+v, ok=%v)", got, ok)
	}
	if ok {
		t.Fatal("ok = true on an unreadable value, want false")
	}
}

func TestDeletingASessionDeletesItsExternalAgent(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if err := db.SaveExternalAgentSession(sessionID, ExternalAgentSession{
		Agent: "claude", SessionID: "agent-session-42", LastMessageID: 3,
	}); err != nil {
		t.Fatalf("SaveExternalAgentSession: %v", err)
	}

	deleted, err := db.DeleteSession(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if !deleted {
		t.Fatal("DeleteSession deleted nothing")
	}

	var n int
	if err := db.sqlDB.QueryRow(
		`SELECT COUNT(*) FROM session_state WHERE session_id=? AND key='external_agent'`,
		sessionID,
	).Scan(&n); err != nil {
		t.Fatalf("count session_state: %v", err)
	}
	if n != 0 {
		t.Fatalf("session_state rows = %d, want 0", n)
	}

	if _, ok, err := db.LoadExternalAgentSession(sessionID); err != nil {
		t.Fatalf("LoadExternalAgentSession after delete: %v", err)
	} else if ok {
		t.Fatal("binding survived the session delete")
	}
}
