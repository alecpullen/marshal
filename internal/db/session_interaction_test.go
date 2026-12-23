package db

import (
	"reflect"
	"testing"
)

func TestSessionInteractionRoundTrip(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	askVerify := SessionInteraction{Mode: "ask", Verify: true}
	if err := db.SaveSessionInteraction(sessionID, askVerify); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.LoadSessionInteraction(sessionID)
	if err != nil || !ok || !reflect.DeepEqual(got, askVerify) {
		t.Fatalf("interaction = %+v ok=%v err=%v, want %+v", got, ok, err, askVerify)
	}

	// Saving again replaces it.
	next := SessionInteraction{Mode: "act", Auto: true}
	if err := db.SaveSessionInteraction(sessionID, next); err != nil {
		t.Fatal(err)
	}
	got, _, _ = db.LoadSessionInteraction(sessionID)
	if !reflect.DeepEqual(got, next) {
		t.Fatalf("interaction = %+v, want %+v", got, next)
	}
}

func TestSessionInteractionAbsent(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if _, ok, err := db.LoadSessionInteraction(sessionID); err != nil || ok {
		t.Fatalf("a session with no interaction reads ok=%v err=%v, want false/nil", ok, err)
	}
}

func TestSessionInteractionDelete(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if err := db.SaveSessionInteraction(sessionID, SessionInteraction{Mode: "ask"}); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteSessionInteraction(sessionID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.LoadSessionInteraction(sessionID); err != nil || ok {
		t.Fatalf("after delete reads ok=%v err=%v, want false/nil", ok, err)
	}
	// Deleting one that is not there is not an error.
	if err := db.DeleteSessionInteraction(sessionID); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}

func TestSessionInteractionDamaged(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if _, err := db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'session_interaction', ?)`,
		sessionID, "not json",
	); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.LoadSessionInteraction(sessionID); err == nil || ok {
		t.Fatalf("damaged value reads ok=%v err=%v, want false and an error", ok, err)
	}
}
