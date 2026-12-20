package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestPoolRouteSkipsTimedPausedProvider pins the pool's timed-pause rule: a
// route whose provider is paused is skipped for the next healthy route in the
// approved pool.
func TestPoolRouteSkipsTimedPausedProvider(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "alpha", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})

	routes := schedulePoolRoutes()
	capacity := c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), clock.now())
	if until := capacity["alpha"].Until; until.IsZero() {
		t.Fatalf("alpha's capacity after a timed pause is %+v, want its pause until", capacity["alpha"])
	}
	route, ok := factorySelectPoolRoute(routes, capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback beta/model while the primary is paused", route, ok)
	}

	// Once the pause lifts the primary is eligible again.
	clock.advance(2*time.Minute + time.Second)
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), clock.now())
	route, ok = factorySelectPoolRoute(routes, capacity, clock.now())
	if !ok || route.Model != "alpha/model" {
		t.Fatalf("after the pause lifted selected %+v/%v, want the primary alpha/model", route, ok)
	}
}

// TestPoolRouteSkipsPlanUsageHeldProvider pins the plan-usage rule for pools:
// a fresh reading at or above the host's threshold skips the route, whether or
// not the window names a reset, and every held route waits.
func TestPoolRouteSkipsPlanUsageHeldProvider(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())
	routes := schedulePoolRoutes()

	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	capacity := c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), clock.now())
	if !capacity["alpha"].Held {
		t.Fatalf("alpha's capacity at 98%% is %+v, want it held", capacity["alpha"])
	}
	route, ok := factorySelectPoolRoute(routes, capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback beta/model while the primary is at its plan threshold", route, ok)
	}

	// A fresh reading above the threshold with no reset timestamp still holds.
	usage.set(contract.ProviderUsage{
		Provider: "alpha",
		Windows:  []contract.UsageWindow{{Label: "week", Used: 0.98}},
	})
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), clock.now())
	if !capacity["alpha"].Held {
		t.Fatalf("alpha's capacity with no reset is %+v, want it held", capacity["alpha"])
	}
	route, ok = factorySelectPoolRoute(routes, capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback while the primary has no reset", route, ok)
	}

	// When every route is held no route is selected.
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), clock.now())
	if _, ok := factorySelectPoolRoute(routes, capacity, clock.now()); ok {
		t.Fatal("a route was selected while every route of the pool is held")
	}
}

// TestProviderHeldAllowsPoolOverflow pins the plan hold for a pooled item: an
// open overflow route lets the turn start, and only every route being full holds
// the step.
func TestProviderHeldAllowsPoolOverflow(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())

	item := FactoryItem{
		ID: "pooled",
		Approvals: []FactoryApproval{{
			Revision:              1,
			Config:                FactoryConfig{ImplementerPool: "pilot"},
			ImplementerPoolRoutes: schedulePoolRoutes(),
		}},
	}
	if got := len(factoryApprovedPoolRoutes(item)); got != 2 {
		t.Fatalf("the item's approved pool has %d routes, want 2", got)
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement"); held {
		t.Fatalf("a pooled item with an open overflow route is held: %+v", hold)
	}

	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement"); !held {
		t.Fatalf("a pooled item whose every route is full is not held: %+v", hold)
	}
}

// poolFailoverEffects is an effects double whose first implement turn is refused
// by alpha's usage limit and whose later turns succeed on the route the pool
// admitted them on.
type poolFailoverEffects struct {
	mu      sync.Mutex
	obs     FactoryObservation
	limited bool
	turns   []string
}

func (f *poolFailoverEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *poolFailoverEffects) Execute(_ context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "spawn":
		out.Worker = &FactoryWorker{AgentID: "worker-" + item.ID, SessionID: "session-" + item.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
		return out, nil
	case "implement":
		model := ""
		if e.PoolRoute != nil {
			model = e.PoolRoute.Model
		}
		f.turns = append(f.turns, model)
		if f.limited {
			f.limited = false
			return FactoryOutcome{EffectID: e.ID}, &childError{Code: -32000, Message: limitMessageFor("alpha", `{"error":"you have reached your session usage limit"}`)}
		}
		head := "head-" + item.ID
		out.HeadSHA, out.TreeSHA = head, "tree"
		out.Report = scheduleCompleteReport(e, head)
		return out, nil
	case "park":
		return out, nil
	case "resume":
		if e.Worker != nil {
			out.Worker = e.Worker
		}
		return out, nil
	}
	return out, ErrFactoryRefused
}

// limitMessageFor is the agent's rendering of a turn its provider refused
// with a rate/usage limit.
func limitMessageFor(provider, body string) string {
	return fmt.Sprintf("server error: turn failed: provider %q returned HTTP %d: %s", provider, http.StatusTooManyRequests, body)
}

// TestPooledItemFailsOverAfterPrimaryTimedLimit pins the pooled item's failover
// after a timed provider limit: it does not wait while the overflow route is
// healthy, the next admission selects the fallback, and it waits only when every
// route in the pool is paused.
func TestPooledItemFailsOverAfterPrimaryTimedLimit(t *testing.T) {
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, _, err := store.PutHostSettings(schedulePoolSettings(), ""); err != nil {
		t.Fatal(err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := &poolFailoverEffects{
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		limited: true,
	}
	c := NewFactoryController(store, fx, clock.now)
	c.admitAfterRecovery()
	defer c.Quiesce()

	item := schedulePoolItem(t, store, "pooled-failover", schedulePoolRoutes(), clock.now())
	if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		return scheduleHasHistory(getItem(t, store, item.ID), factoryEventProviderLimited)
	})
	got := getItem(t, store, item.ID)
	if provider, until, waiting := c.providerWait(got); waiting {
		t.Fatalf("a pooled item waited on %q until %s while beta is healthy", provider, until)
	}
	if got.Decision != nil {
		t.Fatalf("a provider limit raised a decision for a person: %+v", got.Decision)
	}

	// The next passes park, resume and send the implement turn on the healthy
	// overflow route without waiting five minutes for alpha's pause.
	fellOver := false
	waitFor(t, 5*time.Second, "the implement turn to run on the overflow route", func() bool {
		if err := c.tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
		cur := getItem(t, store, item.ID)
		for _, e := range cur.Effects {
			if e.Kind == "implement" && e.PoolRoute != nil && e.PoolRoute.Model == "beta/model" {
				fellOver = true
				return true
			}
		}
		return false
	})
	if !fellOver {
		t.Fatal("the pooled item did not fail over to beta/model")
	}

	// When the overflow route is paused too, the item waits until the earlier
	// pause lifts.
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 10 * time.Minute, Cause: errors.New("HTTP 429")})
	cur := getItem(t, store, item.ID)
	provider, until, waiting := c.providerWait(cur)
	if !waiting {
		t.Fatal("a pooled item with every route paused is not held")
	}
	wantUntil := clock.at.Add(5 * time.Minute)
	if provider != "alpha" || !until.Equal(wantUntil) {
		t.Fatalf("the pooled item waits on %q until %s, want alpha until %s", provider, until, wantUntil)
	}
	clock.advance(5*time.Minute + time.Second)
	if provider, until, waiting := c.providerWait(getItem(t, store, item.ID)); waiting {
		t.Fatalf("the pooled item still waits on %q until %s after the earlier pause lifted", provider, until)
	}
}
