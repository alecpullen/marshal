package bridge

// A paused host reports itself three ways: a per-item hold, health saying
// paused, and a queue flag. The drain's precedence is unchanged: a live drain
// wins over the pause, and the existing drain-hold tests pass unchanged apart
// from the new second argument.

import (
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryHoldReportsPausedForAPreparedEffect: a held prepared step names
// the pause, the step and the person's words.
func TestFactoryHoldReportsPausedForAPreparedEffect(t *testing.T) {
	f := &Fleet{}
	item := FactoryItem{ID: "i1", State: "implementing", Effects: []FactoryEffect{{ID: "op1", Kind: "publish", Status: "prepared"}}}
	pause := &contract.FactoryPause{Paused: true, By: "alec", Reason: "investigating the disk"}

	held := f.factoryHold(item, pause)
	if held == nil {
		t.Fatal("a paused host did not hold a prepared step")
	}
	if held.Reason != contract.FactoryHoldPaused || held.Step != "publish" || held.DrainID != "" {
		t.Fatalf("held = %+v, want the pause holding the publish step and no drain id", held)
	}
	if want := "Paused by alec: investigating the disk"; held.Detail != want {
		t.Fatalf("detail = %q, want %q", held.Detail, want)
	}
	// An empty by and reason still says who and reads as a line.
	anonymous := f.factoryHold(item, &contract.FactoryPause{Paused: true})
	if anonymous == nil || anonymous.Detail != "Paused by operator" {
		t.Fatalf("anonymous pause detail = %+v, want \"Paused by operator\"", anonymous)
	}
}

// TestFactoryHoldReportsPausedForAContinuation: a prepared delegated turn is
// held too, and the step is named "continuation".
func TestFactoryHoldReportsPausedForAContinuation(t *testing.T) {
	f := &Fleet{}
	item := FactoryItem{ID: "i1", State: "implementing", Effects: []FactoryEffect{{
		ID: "op1", Kind: "implement", Status: "dispatched",
		Delegated: &FactoryDelegatedTurn{ContinuationID: "c1", State: factoryDelegatedPrepared},
	}}}
	held := f.factoryHold(item, &contract.FactoryPause{Paused: true, By: "alec"})
	if held == nil || held.Reason != contract.FactoryHoldPaused || held.Step != "continuation" {
		t.Fatalf("held = %+v, want the pause holding a continuation", held)
	}
}

// TestFactoryHoldIsQuietForADecisionEndedOrStopping: an item waiting on a
// person, an item that has ended and an item that is stopping are not held by
// the pause.
func TestFactoryHoldIsQuietForADecisionEndedOrStopping(t *testing.T) {
	f := &Fleet{}
	pause := &contract.FactoryPause{Paused: true, By: "alec"}
	for name, item := range map[string]FactoryItem{
		"decision": {ID: "d", State: "implementing", Decision: &FactoryDecision{ID: "d1", Kind: "question"}, Effects: []FactoryEffect{{ID: "op1", Kind: "publish", Status: "prepared"}}},
		"ended":    {ID: "e", State: "stopped", Effects: []FactoryEffect{{ID: "op1", Kind: "publish", Status: "prepared"}}},
		"stopping": {ID: "s", State: "stopping", Effects: []FactoryEffect{{ID: "op1", Kind: "publish", Status: "prepared"}}},
	} {
		if got := f.factoryHold(item, pause); got != nil {
			t.Fatalf("%s: held = %+v, want no hold", name, got)
		}
	}
	// With no pause and no drain there is no hold either.
	plain := FactoryItem{State: "implementing", Effects: []FactoryEffect{{ID: "op1", Kind: "publish", Status: "prepared"}}}
	if got := f.factoryHold(plain, nil); got != nil {
		t.Fatalf("an unpaused, undrained item is held: %+v", got)
	}
}

// TestFactoryDrainHoldWinsOverPause: a live drain names the operation and
// carries its id; the pause reports once the drain is withdrawn.
func TestFactoryDrainHoldWinsOverPause(t *testing.T) {
	x := newDrainEffectsFixture(t)
	item := x.item(t, "implementing", preparedPublish())
	pause := &contract.FactoryPause{Paused: true, By: "alec", Reason: "hold"}

	opID := x.start(t)
	held := x.f.factoryHold(item, pause)
	if held == nil || held.Reason != contract.FactoryHoldDaemonUpdate || held.DrainID != opID || held.Step != "publish" {
		t.Fatalf("held while draining = %+v, want the daemon update of %q on the publish step", held, opID)
	}

	x.withdraw(t, opID)
	held = x.f.factoryHold(item, pause)
	if held == nil || held.Reason != contract.FactoryHoldPaused || held.Step != "publish" || held.DrainID != "" {
		t.Fatalf("held after the drain = %+v, want the pause", held)
	}
}

// TestFactoryHealthReportsPausedAndThePause: a paused host says so, with who
// and why; a stopped controller keeps its more severe word.
func TestFactoryHealthReportsPausedAndThePause(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, nil, time.Now)
	if _, err := c.SetFactoryPause(true, "alec", "holding the line"); err != nil {
		t.Fatalf("pause: %v", err)
	}

	h := c.Health()
	if h.Scheduler != factorySchedulerPaused {
		t.Fatalf("scheduler = %q, want %q", h.Scheduler, factorySchedulerPaused)
	}
	if h.Pause == nil || !h.Pause.Paused || h.Pause.By != "alec" || h.Pause.Reason != "holding the line" {
		t.Fatalf("pause = %+v, want who and why", h.Pause)
	}

	// A stopped scheduler is the more severe fact and keeps its word.
	c.healthMu.Lock()
	c.health.stopped = true
	c.healthMu.Unlock()
	if got := c.Health(); got.Scheduler != factorySchedulerStopped {
		t.Fatalf("a stopped controller reports %q, want %q", got.Scheduler, factorySchedulerStopped)
	}
}

// TestFactoryQueueReportsPaused: the queue flag is set while paused, and the
// lane count is untouched.
func TestFactoryQueueReportsPaused(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, nil, time.Now)

	before := c.Queue()
	if before.Paused {
		t.Fatal("an unpaused host's queue says it is paused")
	}
	if _, err := c.SetFactoryPause(true, "alec", "hold"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	after := c.Queue()
	if !after.Paused {
		t.Fatal("a paused host's queue does not say it is paused")
	}
	if after.Lanes != before.Lanes {
		t.Fatalf("lanes = %d while paused, want the unchanged %d", after.Lanes, before.Lanes)
	}
}
