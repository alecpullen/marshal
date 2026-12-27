package session

import (
	"context"
	"reflect"
	"testing"
	"time"

	"marshal/internal/app/config"
)

// TestWaitingMessageSurvivesARestart: a message pushed while an agent works is
// still waiting in a new State over the same database after a clean shutdown.
func TestWaitingMessageSurvivesARestart(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(config.Default())
	s.PushSteering("first message")
	s.PushSteering("second message")

	s.ResolvePendingForShutdown()
	if got := s.SteeringQueue(); len(got) != 0 {
		t.Fatalf("after shutdown memory queue = %v, want empty", got)
	}

	again := store.open(config.Default())
	want := []string{"first message", "second message"}
	if got := again.SteeringQueue(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored queue = %v, want %v", got, want)
	}
}

// TestStagedMessageSurvivesARestart: a message already staged for the running
// turn, which no model request has carried, is still there after a restart.
func TestStagedMessageSurvivesARestart(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(config.Default())
	turn, err := s.BeginSteeringTurn(context.Background())
	if err != nil {
		t.Fatalf("BeginSteeringTurn = %v", err)
	}
	s.PushSteering("staged message")
	if _, err := s.StageSteering(turn); err != nil {
		t.Fatalf("StageSteering = %v", err)
	}
	if got := s.SteeringQueue(); len(got) != 0 {
		t.Fatalf("queue after staging = %v, want empty", got)
	}

	again := store.open(config.Default())
	want := []string{"staged message"}
	if got := again.SteeringQueue(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored queue = %v, want %v", got, want)
	}
	if got := again.WaitingSteering(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored waiting = %v, want %v", got, want)
	}
}

// TestSubmittedMessageIsNotRestored: once a model request has carried the
// message it is no longer waiting.
func TestSubmittedMessageIsNotRestored(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(config.Default())
	turn, err := s.BeginSteeringTurn(context.Background())
	if err != nil {
		t.Fatalf("BeginSteeringTurn = %v", err)
	}
	s.PushSteering("carried message")
	batch, err := s.StageSteering(turn)
	if err != nil {
		t.Fatalf("StageSteering = %v", err)
	}
	ids := make([]string, 0, len(batch.Messages))
	for _, m := range batch.Messages {
		ids = append(ids, m.ID)
	}
	s.MarkSteeringSubmitted(turn, ids)

	again := store.open(config.Default())
	if got := again.SteeringQueue(); len(got) != 0 {
		t.Fatalf("restored queue = %v, want empty", got)
	}
}

// TestClearedAndPoppedMessagesAreNotRestored: a message the person took back
// does not come back with the next process.
func TestClearedAndPoppedMessagesAreNotRestored(t *testing.T) {
	store := newInteractionStore(t)

	s := store.open(config.Default())
	s.PushSteering("cleared one")
	s.PushSteering("cleared two")
	s.ClearSteering()
	if got := store.open(config.Default()).SteeringQueue(); len(got) != 0 {
		t.Fatalf("after clear, restored queue = %v, want empty", got)
	}

	second := store.open(config.Default())
	second.PushSteering("popped")
	second.PushSteering("kept")
	if got, ok := second.PopSteering(); !ok || got != "popped" {
		t.Fatalf("PopSteering = %q ok=%v, want the first message", got, ok)
	}
	want := []string{"kept"}
	if got := store.open(config.Default()).SteeringQueue(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after pop, restored queue = %v, want %v", got, want)
	}
}

// TestSteeringWithoutADatabase: every steering call works on a session with no
// database, which simply writes nothing.
func TestSteeringWithoutADatabase(t *testing.T) {
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})

	s.PushSteering("one")
	turn, err := s.BeginSteeringTurn(context.Background())
	if err != nil {
		t.Fatalf("BeginSteeringTurn = %v", err)
	}
	if _, err := s.StageSteering(turn); err != nil {
		t.Fatalf("StageSteering = %v", err)
	}
	if got := s.WaitingSteering(); !reflect.DeepEqual(got, []string{"one"}) {
		t.Fatalf("WaitingSteering = %v, want [one]", got)
	}
	s.saveSteering()
	s.MarkSteeringSubmitted(turn, nil)

	s.PushSteering("two")
	if got, ok := s.PopSteering(); !ok || got != "two" {
		t.Fatalf("PopSteering = %q ok=%v", got, ok)
	}
	s.DrainSteeringForInterrupt()
	s.ClearSteering()
}
