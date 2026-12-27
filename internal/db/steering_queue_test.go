package db

import (
	"reflect"
	"testing"
)

func TestSteeringQueueRoundTrip(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if got, err := db.LoadSteeringQueue(sessionID); err != nil || len(got) != 0 {
		t.Fatalf("empty session reads %v err=%v, want none", got, err)
	}

	want := []string{"check the tests", "then the docs"}
	if err := db.SaveSteeringQueue(sessionID, want); err != nil {
		t.Fatal(err)
	}
	got, err := db.LoadSteeringQueue(sessionID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("queue = %v err=%v, want %v", got, err, want)
	}

	// Saving again replaces what was there.
	next := []string{"only this"}
	if err := db.SaveSteeringQueue(sessionID, next); err != nil {
		t.Fatal(err)
	}
	got, err = db.LoadSteeringQueue(sessionID)
	if err != nil || !reflect.DeepEqual(got, next) {
		t.Fatalf("queue = %v err=%v, want %v", got, err, next)
	}
}

func TestSavingNoMessagesRemovesTheRow(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if err := db.SaveSteeringQueue(sessionID, []string{"one"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveSteeringQueue(sessionID, nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.sqlDB.QueryRow(
		`SELECT COUNT(*) FROM session_state WHERE session_id=? AND key='steering_queue'`,
		sessionID,
	).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("row count = %d, want 0", n)
	}
	got, err := db.LoadSteeringQueue(sessionID)
	if err != nil || len(got) != 0 {
		t.Fatalf("after clearing reads %v err=%v, want none", got, err)
	}
}

func TestSteeringQueueDamaged(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if _, err := db.sqlDB.Exec(
		`INSERT INTO session_state (session_id, key, value) VALUES (?, 'steering_queue', ?)`,
		sessionID, "not json",
	); err != nil {
		t.Fatal(err)
	}
	if _, err := db.LoadSteeringQueue(sessionID); err == nil {
		t.Fatalf("damaged value reads no error, want one")
	}
}
