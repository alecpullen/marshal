package bridge

import (
	"context"
	"encoding/json"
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
	capacity := c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), normalTier(), clock.now())
	if until := capacity["alpha"].Until; until.IsZero() {
		t.Fatalf("alpha's capacity after a timed pause is %+v, want its pause until", capacity["alpha"])
	}
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback beta/model while the primary is paused", route, ok)
	}

	// Once the pause lifts the primary is eligible again.
	clock.advance(2*time.Minute + time.Second)
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), normalTier(), clock.now())
	route, _, ok = factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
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
	capacity := c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), normalTier(), clock.now())
	if !capacity["alpha"].Held {
		t.Fatalf("alpha's capacity at 98%% is %+v, want it held", capacity["alpha"])
	}
	route, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback beta/model while the primary is at its plan threshold", route, ok)
	}

	// A fresh reading above the threshold with no reset timestamp still holds.
	usage.set(contract.ProviderUsage{
		Provider: "alpha",
		Windows:  []contract.UsageWindow{{Label: "week", Used: 0.98}},
	})
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), normalTier(), clock.now())
	if !capacity["alpha"].Held {
		t.Fatalf("alpha's capacity with no reset is %+v, want it held", capacity["alpha"])
	}
	route, _, ok = factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now())
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v/%v, want the fallback while the primary has no reset", route, ok)
	}

	// When every route is held no route is selected.
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	capacity = c.factoryPoolCapacityFor(routes, nil, schedulePoolSettings(), normalTier(), clock.now())
	if _, _, ok := factorySelectPoolRoute(plannedInOrder(routes), capacity, clock.now()); ok {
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
	if got := len(factoryApprovedPoolRoutes(item, "implement")); got != 2 {
		t.Fatalf("the item's approved pool has %d routes, want 2", got)
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement", "implementer"); held {
		t.Fatalf("a pooled item with an open overflow route is held: %+v", hold)
	}

	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement", "implementer"); !held {
		t.Fatalf("a pooled item whose every route is full is not held: %+v", hold)
	}
}

// TestADescribeStepUsesTheImplementerPool pins that a describe turn draws its
// plan hold and paused wait from the implementer's pool, as an implement turn
// does: describing runs as the implementer, and a pooled approval carries no
// pinned implementer route to fall back to.
func TestADescribeStepUsesTheImplementerPool(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())

	item := FactoryItem{
		ID:    "describing",
		State: "implementing",
		Approvals: []FactoryApproval{{
			Revision:              1,
			Config:                FactoryConfig{ImplementerPool: "pilot"},
			ImplementerPoolRoutes: schedulePoolRoutes(),
		}},
		Effects: []FactoryEffect{{
			ID: "describe-1", Kind: "describe", Status: "prepared", WorkerRole: "implementer",
		}},
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "describe", "implementer"); !held {
		t.Fatal("a describe step on a pooled item is not held while every pool route is full")
	} else if hold.step != "describe" {
		t.Fatalf("describe hold step = %q, want describe", hold.step)
	}
	if wait, ok := c.providerLimitWait(item); !ok || wait.step != "describe" {
		t.Fatalf("a describe step on a pooled item is not waiting on its full pool: %+v ok=%v", wait, ok)
	}
}

// TestAPreparedParkHandsToTheDestinationRolesPinnedRoute pins that a prepared
// park's hand-off step takes the destination's worker role: a reviewer park
// handing off to the implementer's repair is held on the implementer's pinned
// route, never the reviewer's, and a bare review kind with no role resolves the
// reviewer's pinned route.
func TestAPreparedParkHandsToTheDestinationRolesPinnedRoute(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())
	route := func(model string) json.RawMessage {
		return json.RawMessage(`{"model":"` + model + `"}`)
	}
	item := FactoryItem{
		ID:    "park-handoff",
		State: "reviewing",
		Approvals: []FactoryApproval{{
			Revision: 1,
			Config: FactoryConfig{
				ImplementerRouting: route("beta/model"),
				ReviewerRouting:    route("alpha/model"),
			},
		}},
		Effects: []FactoryEffect{{
			ID: "park-review", Kind: "park", Status: "prepared",
			WorkerRole: "reviewer", ResumeTo: "implement",
		}},
	}
	if kind, role := c.factoryNextWorkerTurn(item); kind != "implement" || role != "implementer" {
		t.Fatalf("a prepared reviewer park hands the turn to %q/%q, want implement/implementer", kind, role)
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement", ""); held {
		t.Fatalf("the implementer hand-off was held on the reviewer's pinned provider: %+v", hold)
	}
	usage.set(reading("beta", "week", 0.98, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "implement", ""); !held || hold.provider != "beta" {
		t.Fatalf("the implementer hand-off was not held on its own pinned provider: %+v held=%v", hold, held)
	}

	// A review step arriving with no role resolves the reviewer's pinned route,
	// not the implementer's.
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "review", ""); !held || hold.provider != "alpha" {
		t.Fatalf("a review step with no role was not held on the reviewer's pinned provider: %+v held=%v", hold, held)
	}
}

// TestAPreparedParkHandsToTheReviewerSpawn pins that a park handing the item to
// a spawn reads the destination's role from the derivation the park recorded
// its ResumeTo from: a spawn carries no role of its own, and the parked worker's
// is not the destination's. The reviewer spawn after a failed review on a moved
// reviewer route is held on the reviewer's pool, never the implementer's.
func TestAPreparedParkHandsToTheReviewerSpawn(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())
	route := func(model string) json.RawMessage {
		return json.RawMessage(`{"model":"` + model + `"}`)
	}
	prior := FactoryItem{
		ID:    "park-reviewer-spawn",
		State: "reviewing",
		Approvals: []FactoryApproval{
			{Revision: 1, Config: FactoryConfig{ImplementerRouting: route("beta/model"), ReviewerRouting: route("alpha/model")}},
			{Revision: 2, Config: FactoryConfig{ImplementerRouting: route("beta/model"), ReviewerRouting: route("gamma/model")}},
		},
		Effects: []FactoryEffect{{
			ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer",
			ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "review-1", Error: "review failed"},
		}},
	}
	next := factoryResumeEffect(prior, clock.now())
	if next == nil || next.Kind != "spawn" || next.WorkerRole != "reviewer" {
		t.Fatalf("the journal before the park derives %+v, want the reviewer's spawn", next)
	}
	item := prior
	item.Effects = append(append([]FactoryEffect(nil), prior.Effects...), FactoryEffect{
		ID: "park-1", Kind: "park", Status: "prepared", WorkerRole: "implementer", ResumeTo: "spawn",
	})
	if kind, role := c.factoryNextWorkerTurn(item); kind != "spawn" || role != "reviewer" {
		t.Fatalf("a prepared park hands the turn to %q/%q, want spawn/reviewer", kind, role)
	}

	pooled := prior
	pooled.Effects = append(append([]FactoryEffect(nil), prior.Effects...), FactoryEffect{
		ID: "park-1", Kind: "park", Status: "prepared", WorkerRole: "implementer", ResumeTo: "spawn",
	})
	pooled.Approvals = []FactoryApproval{
		{Revision: 1, Config: FactoryConfig{ImplementerRouting: route("beta/model"), ReviewerRouting: route("alpha/model")}},
		{
			Revision: 2,
			Config: FactoryConfig{
				ImplementerPool: "pilot",
				ReviewerRouting: route("alpha/model"),
			},
			ImplementerPoolRoutes: []FactoryProviderPoolRoute{{Model: "beta/model"}},
		},
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	// The implementer's pool has beta free, while the reviewer's own provider
	// alpha is at its threshold: the reviewer spawn is held on alpha, never on
	// the implementer's beta.
	if hold, held := c.providerHeld(pooled, "spawn", "implementer"); held {
		t.Fatalf("the implementer spawn was held while its pool's route beta is free: %+v", hold)
	}
	if hold, held := c.providerHeld(pooled, "spawn", "reviewer"); !held || hold.provider != "alpha" {
		t.Fatalf("the reviewer spawn was not held on its own pinned provider: %+v held=%v", hold, held)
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

// schedulePreparedResumeItem journals a started item whose newest effect is a
// prepared resume bound to its live implementer.
func schedulePreparedResumeItem(t *testing.T, s *FactoryStore, name, model string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + name, SessionID: "session-" + name, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-2", Confirmed: true}},
			{ID: created.ID + "-3", Kind: "resume", Status: "prepared", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestFactoryProviderHoldCoversPreparedSpawnAndResume pins the hold reporting
// for every prepared step a provider is spent on: a prepared spawn or resume on
// a paused provider reports waiting on the provider in both the queue and the
// status.
func TestFactoryProviderHoldCoversPreparedSpawnAndResume(t *testing.T) {
	r := newHoldRig(t, 2)
	limit := &FactoryProviderLimitedError{Provider: "ollama-cloud", Cause: errors.New("HTTP 429")}
	r.c.pauseProvider("other", limit)

	spawn := r.spawnPrepared("prepared-spawn", "ollama-cloud/glm-4.6")
	if provider, until, ok := r.c.factoryProviderHold(r.get(spawn.ID)); !ok || provider != "ollama-cloud" || until.IsZero() {
		t.Fatalf("a prepared spawn's hold is %q until %s (%v), want ollama-cloud", provider, until, ok)
	}

	resume := schedulePreparedResumeItem(t, r.s, "prepared-resume", "ollama-cloud/glm-4.6", r.clock.at)
	r.c.pauseProvider(resume.ID, limit)
	if provider, _, ok := r.c.factoryProviderHold(r.get(resume.ID)); !ok || provider != "ollama-cloud" {
		t.Fatalf("a prepared resume's hold is %q (%v), want ollama-cloud", provider, ok)
	}

	for _, id := range []string{spawn.ID, resume.ID} {
		item := r.get(id)
		found := false
		for _, entry := range r.c.Queue().Items {
			if entry.ItemID == id && entry.Waiting == "provider" && entry.Provider == "ollama-cloud" {
				found = true
			}
		}
		if !found {
			t.Fatalf("the queue does not report %s waiting on the provider: %+v", id, r.c.Queue().Items)
		}
		on, _ := r.c.factoryWaitingOn(item, r.clock.at)
		if on != contract.FactoryWaitingProvider {
			t.Fatalf("the item %s waits on %q, want provider", id, on)
		}
	}
}

// schedulePollItem journals a checking item whose CI poll interval is seconds.
func schedulePollItem(t *testing.T, s *FactoryStore, seconds int, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "poll"
	req.Title = "poll"
	req.Config.CIPollSeconds = seconds
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "approve", created.Version, json.RawMessage(`{"approve":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestPollDelayClampsToProviderCooldownAndPause pins the scheduler's wakeup:
// pollDelay returns the earliest upcoming provider pause or capacity cooldown
// lift, even while a forge rate limit is active, with a one-second floor.
func TestPollDelayClampsToProviderCooldownAndPause(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}

	// A provider capacity cooldown lifts in 5s, earlier than the 60s CI poll.
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	schedulePollItem(t, s, 60, clock.at)
	c := NewFactoryController(s, nil, clock.now)
	c.coolProviderRoute("alpha", 5*time.Second)
	if got := c.pollDelay(); got != 5*time.Second {
		t.Fatalf("pollDelay with a 5s capacity cooldown is %s, want 5s", got)
	}

	// A timed provider pause lifting in 8s beats a 50s forge rate limit.
	c.obsMu.Lock()
	c.obs.routeCapacityUntil = nil
	c.obs.pauseUntil = clock.at.Add(50 * time.Second)
	c.obs.providers = map[string]*factoryProviderPause{"beta": {until: clock.at.Add(8 * time.Second)}}
	c.obsMu.Unlock()
	if got := c.pollDelay(); got != 8*time.Second {
		t.Fatalf("pollDelay with an 8s provider pause and a 50s forge pause is %s, want 8s", got)
	}

	// A lift 100ms away is clamped to the one-second floor.
	c.obsMu.Lock()
	c.obs.providers = map[string]*factoryProviderPause{"beta": {until: clock.at.Add(100 * time.Millisecond)}}
	c.obsMu.Unlock()
	if got := c.pollDelay(); got != time.Second {
		t.Fatalf("pollDelay with a lift 100ms away is %s, want the 1s floor", got)
	}
}
