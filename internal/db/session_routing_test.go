package db

import (
	"context"
	"reflect"
	"testing"
)

func TestSessionRoutingRoundTrips(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	sessionID := createTestSession(t, db)

	if _, ok, err := db.LoadSessionRouting(sessionID); err != nil || ok {
		t.Fatalf("a session with no routing reads ok=%v err=%v", ok, err)
	}
	want := SessionRouting{
		Model:     "p/a",
		Thinking:  "high",
		Profile:   "single",
		Overrides: map[string]string{"reviewer": "p/b"},
		Role:      "reviewer",
	}
	if err := db.SaveSessionRouting(sessionID, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := db.LoadSessionRouting(sessionID)
	if err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("routing = %+v ok=%v err=%v, want %+v", got, ok, err, want)
	}

	// Saving again replaces it.
	next := SessionRouting{Role: "implementer"}
	if err := db.SaveSessionRouting(sessionID, next); err != nil {
		t.Fatal(err)
	}
	got, _, _ = db.LoadSessionRouting(sessionID)
	if !reflect.DeepEqual(got, next) {
		t.Fatalf("routing = %+v, want %+v", got, next)
	}

	// It goes with the session.
	if _, err := db.DeleteSession(context.Background(), sessionID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.LoadSessionRouting(sessionID); ok {
		t.Fatal("routing outlived its session")
	}
}
