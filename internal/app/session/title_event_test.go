package session

import (
	"context"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/pubsub"
)

// titleEvents subscribes s's broker for the length of the test and returns the
// channel the events arrive on.
func titleEvents(t *testing.T, s *State) <-chan pubsub.Event[Event] {
	t.Helper()
	broker := pubsub.NewBroker[Event]()
	s.SetEventBroker(broker)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return broker.Subscribe(ctx, pubsub.WithTerminal[Event]())
}

// drainTitleEvents collects the events published so far, failing if any of
// them is not a title change. It returns the title payloads in arrival order.
func drainTitleEvents(t *testing.T, events <-chan pubsub.Event[Event]) []string {
	t.Helper()
	var titles []string
	deadline := time.After(150 * time.Millisecond)
	for {
		select {
		case ev := <-events:
			if ev.Type != EventTitleChanged {
				t.Fatalf("published %q, want only %q", ev.Type, EventTitleChanged)
			}
			if ev.Payload.Title == nil {
				t.Fatalf("%q carried no title", ev.Type)
			}
			titles = append(titles, *ev.Payload.Title)
		case <-deadline:
			return titles
		}
	}
}

// TestAnAutomaticTitleWritePublishesItOnce pins the mid-turn push's source: a
// successful automatic write publishes exactly one EventTitleChanged carrying
// the new title, so a client already showing the session renames it.
func TestAnAutomaticTitleWritePublishesItOnce(t *testing.T) {
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
	events := titleEvents(t, s)

	if !s.SetTitleIfNotManual("Off-path titling") {
		t.Fatal("SetTitleIfNotManual refused an untitled session")
	}
	got := drainTitleEvents(t, events)
	if len(got) != 1 || got[0] != "Off-path titling" {
		t.Fatalf("published titles = %v, want exactly [Off-path titling]", got)
	}
}

// TestARefusedTitleWritePublishesNothing pins the /rename race loser: the
// write that loses to a manual title changes nothing and so announces nothing.
func TestARefusedTitleWritePublishesNothing(t *testing.T) {
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
	s.SetTitleManual("Mine")
	events := titleEvents(t, s)

	if s.SetTitleIfNotManual("Theirs") {
		t.Fatal("SetTitleIfNotManual overwrote a manual title")
	}
	if got := drainTitleEvents(t, events); len(got) != 0 {
		t.Fatalf("a refused write published %v, want nothing", got)
	}
	if got := s.Title(); got != "Mine" {
		t.Fatalf("title = %q, want the manual one", got)
	}
}

// TestAManualRenamePublishesIt pins the other direction: /rename is pushed too,
// so a client showing the old title updates either way.
func TestAManualRenamePublishesIt(t *testing.T) {
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
	events := titleEvents(t, s)

	s.SetTitleManual("Renamed by hand")
	got := drainTitleEvents(t, events)
	if len(got) != 1 || got[0] != "Renamed by hand" {
		t.Fatalf("published titles = %v, want exactly [Renamed by hand]", got)
	}
	if !s.TitleManuallySet() {
		t.Fatal("a manual rename must keep the manual flag")
	}
}

// TestThePublishedTitleIsACopy pins the payload rule: a subscriber that
// mutates the string the event carries cannot reach session state through it.
func TestThePublishedTitleIsACopy(t *testing.T) {
	s := New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
	events := titleEvents(t, s)

	if !s.SetTitleIfNotManual("Original") {
		t.Fatal("SetTitleIfNotManual refused an untitled session")
	}
	select {
	case ev := <-events:
		if ev.Payload.Title == nil {
			t.Fatal("the event carried no title")
		}
		*ev.Payload.Title = "Mutated"
	case <-time.After(2 * time.Second):
		t.Fatal("no title event was published")
	}
	if got := s.Title(); got != "Original" {
		t.Fatalf("title = %q, want Original: the payload must be a copy", got)
	}
}
