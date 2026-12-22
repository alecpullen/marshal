package bridge

import (
	"context"
	"sync"
	"testing"
	"time"
)

// pausedObserveEffects answers one observation for every item, and counts the
// observations it made.
type pausedObserveEffects struct {
	*loopEffects
	mu       sync.Mutex
	observes int
}

func (f *pausedObserveEffects) Observe(_ context.Context, _ FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	f.observes++
	f.mu.Unlock()
	return f.observation, f.observeErr
}

func (f *pausedObserveEffects) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observes
}

// pausedObserveItem is a stopped item whose last pull request is open.
func pausedObserveItem(t *testing.T, s *FactoryStore, name string, now time.Time) FactoryItem {
	t.Helper()
	return statusItem(t, s, "paused-"+name, func(dst *FactoryItem) error {
		dst.State = "stopped"
		dst.PRs = []FactoryPR{{Number: 7, NodeID: "node-7", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		return nil
	})
}

// pausedObserveController is a controller whose observation answers pr for one
// item, and which counts the observations it made.
func pausedObserveController(s *FactoryStore, now *time.Time, pr FactoryPR) (*FactoryController, *pausedObserveEffects) {
	fx := &pausedObserveEffects{loopEffects: &loopEffects{store: s, observation: FactoryObservation{PR: &pr}}}
	return NewFactoryController(s, fx, func() time.Time { return *now }), fx
}

// TestPausedItemClosesWhenPRClosed proves a paused item's pull request is
// followed and the ordinary closure closes the item when the forge says the PR
// closed, journaled as pr_closed (factory pause and close D2).
func TestPausedItemClosesWhenPRClosed(t *testing.T) {
	store := actionStore(t)
	at := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	paused := pausedObserveItem(t, store, "closed", at)
	pr := paused.PRs[0]
	pr.State = "closed"
	c, _ := pausedObserveController(store, &at, pr)
	c.admitAfterRecovery()
	defer c.Quiesce()

	runTick(t, c)
	saved, err := store.Get(paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "closed" {
		t.Fatalf("state = %q, want closed: the PR closed on the forge", saved.State)
	}
	if !historyHas(saved, "pr_closed") {
		t.Fatalf("the closure journaled no pr_closed: %+v", saved.History)
	}
}

// TestPausedItemClosesWhenPRMerged proves a merged paused item's PR is a
// closure and not a delivery-decision question: the run is not going, so the
// item closes with pr_closed journaled (factory pause and close D2).
func TestPausedItemClosesWhenPRMerged(t *testing.T) {
	store := actionStore(t)
	at := time.Date(2026, 12, 23, 21, 0, 0, 0, time.UTC)
	paused := pausedObserveItem(t, store, "merged", at)
	pr := paused.PRs[0]
	pr.State = "merged"
	c, _ := pausedObserveController(store, &at, pr)
	c.admitAfterRecovery()
	defer c.Quiesce()

	runTick(t, c)
	saved, err := store.Get(paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "closed" {
		t.Fatalf("state = %q, want closed: the merged run is not going", saved.State)
	}
	if saved.Decision != nil {
		t.Fatalf("a merged paused item raised a decision: %+v", saved.Decision)
	}
	if !historyHas(saved, "pr_closed") {
		t.Fatalf("the merge journaled no pr_closed: %+v", saved.History)
	}
}

// TestPausedItemObservedAtMostEveryTenMinutes proves a paused item's pull
// request is observed at most once every ten minutes, after the live items.
func TestPausedItemObservedAtMostEveryTenMinutes(t *testing.T) {
	store := actionStore(t)
	at := time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC)
	paused := pausedObserveItem(t, store, "every", at)
	pr := paused.PRs[0]
	c, fx := pausedObserveController(store, &at, pr)
	c.admitAfterRecovery()
	defer c.Quiesce()

	runTick(t, c)
	first := fx.count()
	if first == 0 {
		t.Fatal("the paused item's pull request was never observed")
	}
	at = at.Add(time.Minute)
	runTick(t, c)
	if got := fx.count(); got != first {
		t.Fatalf("the paused item was observed again inside ten minutes: %d observations, want %d", got, first)
	}
	at = at.Add(10 * time.Minute)
	runTick(t, c)
	if got := fx.count(); got == first {
		t.Fatalf("the paused item was not observed after ten minutes: %d observations", got)
	}
}

// TestPausedItemDerivesNoStep proves nothing else is derived for a paused item:
// its pull request is still open, so it stays paused with no new effect.
func TestPausedItemDerivesNoStep(t *testing.T) {
	store := actionStore(t)
	at := time.Date(2026, 12, 23, 23, 0, 0, 0, time.UTC)
	paused := pausedObserveItem(t, store, "no-step", at)
	pr := paused.PRs[0]
	c, _ := pausedObserveController(store, &at, pr)
	c.admitAfterRecovery()
	defer c.Quiesce()

	runTick(t, c)
	saved, err := store.Get(paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.State != "stopped" {
		t.Fatalf("state = %q, want stopped", saved.State)
	}
	if saved.Decision != nil || len(saved.Effects) != 0 {
		t.Fatalf("a paused item derived a step: decision %+v, effects %+v", saved.Decision, saved.Effects)
	}
}
